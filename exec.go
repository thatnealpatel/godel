package godel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

// readTask returns explicit stdin unchanged, or
// an empty string to request history fallback.
// Read before taking the program lock since stdin
// may block.
func readTask(ctx context.Context) (string, error) {
	st, err := os.Stdin.Stat()
	if err != nil {
		return "", fmt.Errorf("godel: stat stdin: %w", err)
	}
	// Character devices include terminals and /dev/null.
	if st.Mode()&os.ModeCharDevice != 0 {
		return "", nil
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	b, err := io.ReadAll(os.Stdin)
	if err != nil {
		return "", fmt.Errorf("godel: read stdin: %w", err)
	}
	if strings.TrimSpace(string(b)) == "" {
		return "", nil
	}
	return string(b), nil
}

func (p *program) run(ctx context.Context, params *Params, input, cwd string) (result *Result, retErr error) {
	lock, err := acquireProgramLock(p)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err := lock.Close(); err != nil && retErr == nil {
			retErr = fmt.Errorf("godel: close lock: %w", err)
		}
		if retErr != nil {
			result = nil
		}
	}()
	if input == "" {
		input, err = latestFinalResponse(p)
		if err != nil {
			return nil, err
		}
	}
	r, err := newRunRecord(p, input, cwd)
	if err != nil {
		return nil, err
	}
	defer func() {
		if retErr != nil && r.Status != "failed" {
			r.Status = "failed"
			r.Failure = retErr.Error()
			if err := r.save(p); err != nil {
				retErr = errors.Join(retErr, fmt.Errorf("godel: persist failure: %w", err))
			}
		}
	}()
	work, err := execute(ctx, params.Node, input)
	r.Invocations = work.Invocations
	r.Stopped = work.Stopped
	r.FinalResponse = work.Result.Text
	var runErr error
	if err != nil {
		runErr = fmt.Errorf("godel: execute: %w", err)
		r.Status = "failed"
		r.Failure = runErr.Error()
	} else if work.Stopped {
		r.Status = "stopped"
	} else {
		r.Status = "completed"
	}
	if err := r.save(p); err != nil {
		return nil, errors.Join(runErr, err)
	}
	if params.After != nil && ctx.Err() == nil {
		record, err := json.Marshal(r)
		if err != nil {
			return nil, errors.Join(runErr, err)
		}
		after, err := execute(ctx, params.After, string(record))
		r.AfterInvocations = after.Invocations
		r.AfterResponse = after.Result.Text
		if err != nil {
			r.AfterError = err.Error()
			runErr = errors.Join(runErr, fmt.Errorf("godel: after: %w", err))
			r.Status = "failed"
			r.Failure = runErr.Error()
		}
		if err := r.save(p); err != nil {
			return nil, errors.Join(runErr, err)
		}
	}
	if runErr != nil {
		return nil, runErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !params.Loop || work.Stopped {
		return &work.Result, nil
	}
	return nil, launchFresh(ctx, p.Source, work.Result.Text)
}

// execute checks nodes only as they are executed. All continuations receive
// the original input, never a preceding process's output. A Stop continuation
// preserves the current result.
func execute(ctx context.Context, root *Node, input string) (execution, error) {
	var out execution
	for n := root; ; {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		if n == nil {
			return out, errors.New("godel: nil node in execution tree")
		}
		if n.stop {
			out.Stopped = true
			return out, nil
		}
		var m metadata
		var err error
		if p := n.parallel; p != nil {
			if len(p.branches) == 0 || p.join == nil {
				return out, errors.New("godel: Parallel requires at least one branch and a join function")
			}
			out.Result, m, err = runParallel(ctx, p, input)
		} else {
			if n.Exec == "" {
				return out, errors.New("godel: ordinary node requires an executable")
			}
			out.Result, m, err = invoke(ctx, n, input)
		}
		out.Invocations = append(out.Invocations, m)
		if err := ctx.Err(); err != nil {
			return out, err
		}
		if n.Next == nil {
			return out, err
		}
		next, err := n.Next(out.Result, err)
		if err != nil {
			if m.Error == "" {
				out.Invocations[len(out.Invocations)-1].Error = err.Error()
			}
			if n.parallel != nil {
				return out, fmt.Errorf("godel: next after Parallel: %w", err)
			}
			return out, fmt.Errorf("godel: next after %q: %w", n.Exec, err)
		}
		if next == nil {
			return out, ctx.Err()
		}
		n = next
	}
}

type execution struct {
	Result      Result
	Stopped     bool
	Invocations []metadata
}

type metadata struct {
	Elapsed  time.Duration `json:"elapsed_ns"`
	Error    string        `json:"error,omitempty"`
	Branches [][]metadata  `json:"branches,omitempty"`
}

func runParallel(ctx context.Context, p *parallel, input string) (result Result, m metadata, err error) {
	start := time.Now()
	dtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	results := make([]Result, len(p.branches))
	m.Branches = make([][]metadata, len(p.branches))
	var wg sync.WaitGroup
	for i, root := range p.branches {
		wg.Go(func() {
			branch, err := execute(dtx, root, input)
			if err != nil {
				cancel(fmt.Errorf("godel: branch %d: %w", i, err))
			}
			results[i] = branch.Result
			m.Branches[i] = branch.Invocations
		})
	}
	wg.Wait()
	err = context.Cause(dtx)
	if err == nil {
		result, err = p.join(results)
	} else if ctx.Err() != nil {
		err = ctx.Err()
	}
	m.Elapsed = time.Since(start)
	if err != nil {
		m.Error = err.Error()
	}
	return result, m, err
}

// invoke executes directly without a shell, preserves stdout exactly, and tees
// stderr to diagnostics while retaining the raw bytes for errors.
func invoke(ctx context.Context, n *Node, input string) (out Result, m metadata, retErr error) {
	if n == nil {
		return out, m, errors.New("godel: cannot invoke nil node")
	}
	started := time.Now()
	defer func() {
		m.Elapsed = time.Since(started)
	}()
	cmd, err := nodeCommand(ctx, n)
	if err != nil {
		m.Error = err.Error()
		return out, m, fmt.Errorf("godel: execute %q: %w", n.Exec, err)
	}
	// A failed/cancelled harness may leave
	// descendants holding its output pipes.
	// Bound waiting for those pipes instead
	// of hanging Run forever.
	cmd.WaitDelay = 2 * time.Second
	cmd.Dir = n.Directory
	cmd.Stdin = strings.NewReader(input)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = io.MultiWriter(os.Stderr, &stderr)
	err = cmd.Run()
	if err != nil {
		m.Error = err.Error()
	}
	out = Result{Text: stdout.String()}
	if err == nil {
		return out, m, nil
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return out, m, fmt.Errorf("godel: execute %q: %w; stderr: %s", n.Exec, err, stderr.String())
}
