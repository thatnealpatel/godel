package godel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestAfterSeesFailedWork(t *testing.T) {
	requireSystemd(t)
	p := &program{
		Dir:    t.TempDir(),
		Source: t.TempDir(),
	}
	workErr := errors.New("rejected answer")
	afterErr := errors.New("report failed")
	work := &Node{Exec: "cat"}
	work.Next = func(_ Result, err error) (*Node, error) {
		if err != nil {
			return nil, err
		}
		return nil, workErr
	}
	after := &Node{Exec: "cat"}
	after.Next = func(r Result, err error) (*Node, error) {
		if err != nil {
			return nil, err
		}
		var record runRecord
		if err := json.Unmarshal([]byte(r.Text), &record); err != nil {
			return nil, err
		}
		if record.Status != "failed" || record.FinalResponse != "answer" || record.Failure == "" {
			t.Fatalf("After input: %s", r.Text)
		}
		if saved := storageReadFile(t, record.path(p)); strings.TrimSpace(saved) != r.Text {
			t.Fatalf("After did not receive saved work: %s", saved)
		}
		return nil, afterErr
	}
	params := &Params{
		Node:  work,
		After: after,
	}
	got, err := p.run(t.Context(), params, "answer", p.Source)
	if got != nil || !errors.Is(err, workErr) || !errors.Is(err, afterErr) {
		t.Fatalf("Run = %+v, %v; want both failures", got, err)
	}
}

func TestAfterFailure(t *testing.T) {
	requireSystemd(t)
	p := &program{
		Dir:    t.TempDir(),
		Source: t.TempDir(),
	}
	params := &Params{
		Node:  &Node{Exec: "cat"},
		After: &Node{Exec: "false"},
	}
	if got, err := p.run(t.Context(), params, "answer", p.Source); got != nil || err == nil {
		t.Fatalf("unhandled failure = %+v, %v", got, err)
	}
	params.After.Next = func(Result, error) (*Node, error) { return nil, nil }
	got, err := p.run(t.Context(), params, "answer", p.Source)
	if err != nil || got.Text != "answer" {
		t.Fatalf("handled failure = %+v, %v", got, err)
	}
}

func TestInvokeProcessContract(t *testing.T) {
	t.Setenv("GODEL_TEST_INHERITED", "parent")
	t.Setenv("GODEL_TEST_OVERRIDE", "parent")
	t.Setenv("TOOLS", "default-tools")
	n := helperNode(t, "inspect", "literal spaces", "$(not-a-shell)", "", "a'b\"c")
	n.Directory = t.TempDir()
	n.Env = append(n.Env, "GODEL_TEST_OVERRIDE=first", "GODEL_TEST_OVERRIDE=child", "GODEL_TEST_EMPTY=", "DBUS_SESSION_BUS_ADDRESS=node-bus", "XDG_RUNTIME_DIR=node-runtime", "PATH=node-path")
	input := " task\n\n\x00with trailing space \n"
	before := time.Now()
	result, m, err := invoke(context.Background(), n, input)
	after := time.Now()
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Args  []string
		Env   []string
		Cwd   string
		Input string
	}
	if err := json.Unmarshal([]byte(result.Text), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Args, []string{"literal spaces", "$(not-a-shell)", "", "a'b\"c"}) || got.Input != input || got.Cwd != n.Directory {
		t.Fatalf("process contract mismatch: %+v", got)
	}
	env := make(map[string]string)
	for _, entry := range got.Env {
		key, value, _ := strings.Cut(entry, "=")
		if _, exists := env[key]; exists {
			t.Errorf("duplicate environment key: %s", key)
		}
		env[key] = value
	}
	for key, want := range map[string]string{"GODEL_TEST_INHERITED": "parent", "GODEL_TEST_OVERRIDE": "child", "GODEL_TEST_EMPTY": "", "TOOLS": "default-tools", "DBUS_SESSION_BUS_ADDRESS": "node-bus", "XDG_RUNTIME_DIR": "node-runtime", "PATH": "node-path"} {
		if value, exists := env[key]; !exists || value != want {
			t.Errorf("env[%q] = %q (present %v), want %q", key, value, exists, want)
		}
	}
	if m.Elapsed <= 0 || m.Elapsed > after.Sub(before) {
		t.Fatalf("invalid invocation timing: %+v; interval %v to %v", m, before, after)
	}
	if m.Error != "" {
		t.Fatalf("unexpected completion observation = %+v", m)
	}
}

func helperNode(t *testing.T, mode string, args ...string) *Node {
	t.Helper()
	requireSystemd(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return &Node{
		Exec: executable,
		Args: append([]string{"-test.run=^TestNodeHelperProcess$", "--", mode}, args...),
		Env:  []string{"GODEL_TEST_HELPER=1"},
	}
}

// TestNodeHelperProcess runs only in
// subprocesses created by helperNode.
// Reading all stdin also verifies that
// invoke provides EOF, rather than an
// open pipe.
func TestNodeHelperProcess(t *testing.T) {
	if os.Getenv("GODEL_TEST_HELPER") != "1" {
		return
	}
	args := os.Args
	for len(args) > 0 && args[0] != "--" {
		args = args[1:]
	}
	if len(args) < 2 {
		os.Exit(90)
	}
	args = args[1:]
	input, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(91)
	}
	switch args[0] {
	case "inspect":
		cwd, err := os.Getwd()
		if err != nil {
			os.Exit(92)
		}
		_ = json.NewEncoder(os.Stdout).Encode(struct {
			Args  []string
			Env   []string
			Cwd   string
			Input string
		}{
			args[1:],
			os.Environ(),
			cwd,
			string(input),
		})
	case "echo":
		fmt.Fprint(os.Stdout, string(input))
		fmt.Fprintln(os.Stderr, "leaf diagnostic")
	case "respond":
		if string(input) != os.Getenv("GODEL_TEST_INPUT") {
			fmt.Fprintln(os.Stderr, "altered or duplicated original input")
			os.Exit(93)
		}
		if len(args) != 3 {
			fmt.Fprintln(os.Stderr, "altered response arguments")
			os.Exit(94)
		}
		fmt.Fprint(os.Stdout, args[1])
		fmt.Fprintln(os.Stderr, args[2])
	case "output":
		fmt.Fprint(os.Stdout, args[1])
		fmt.Fprint(os.Stderr, args[2])
	case "fail":
		fmt.Fprint(os.Stdout, "partial output\n")
		fmt.Fprintln(os.Stderr, "diagnostic detail\nyah-session: failed-session")
		os.Exit(23)
	case "wait":
		time.Sleep(30 * time.Second)
	default:
		os.Exit(99)
	}
	os.Exit(0)
}

func TestInvokeInheritsDirectory(t *testing.T) {
	n := helperNode(t, "inspect")
	result, _, err := invoke(context.Background(), n, "")
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ Cwd string }
	if err := json.Unmarshal([]byte(result.Text), &got); err != nil {
		t.Fatal(err)
	}
	want, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if got.Cwd != want {
		t.Fatalf("cwd = %q, want %q", got.Cwd, want)
	}
}

func TestInvokePreservesOutputAndDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name, stderr string
	}{
		{"multiline", "diagnostic\nyah-session: opaque-id\nother\n"},
		{"unterminated", "diagnostic without a newline"},
		{"crlf", "diagnostic\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := " \nexact output \n\n"
			capture, err := os.CreateTemp(t.TempDir(), "stderr")
			if err != nil {
				t.Fatal(err)
			}
			defer capture.Close()
			previous := os.Stderr
			os.Stderr = capture
			defer func() { os.Stderr = previous }()
			result, _, err := invoke(context.Background(), helperNode(t, "output", text, tc.stderr), "")
			if err != nil {
				t.Fatal(err)
			}
			if result.Text != text {
				t.Fatalf("result = %+v, want text %q", result, text)
			}
			tee, err := os.ReadFile(capture.Name())
			if err != nil {
				t.Fatal(err)
			}
			if string(tee) != tc.stderr {
				t.Fatalf("stderr tee = %q, want %q", tee, tc.stderr)
			}
		})
	}
}

func TestExecuteTreeLeaf(t *testing.T) {
	text := " unchanged leaf output \n\n"
	got, err := execute(context.Background(), helperNode(t, "output", text, ""), "task")
	if err != nil {
		t.Fatal(err)
	}
	want := execution{Result: Result{Text: text}}
	if !sameExecutionOutcome(got, want) {
		t.Fatalf("execution = %+v, want %+v", got, want)
	}
}

func TestExecuteTreeNestedOriginalInput(t *testing.T) {
	input := "  original task\nwith quotes \" and trailing spaces  \n"
	leaf := helperNode(t, "echo")
	inner := helperNode(t, "respond", "not JSON: continue", "inner")
	inner.Env = append(inner.Env, "GODEL_TEST_INPUT="+input)
	inner.Next = func(result Result, err error) (*Node, error) {
		if err != nil {
			return nil, err
		}
		if result != (Result{Text: "not JSON: continue"}) {
			t.Fatalf("inner callback result = %+v", result)
		}
		return leaf, nil
	}
	root := helperNode(t, "respond", "arbitrary output\n", "outer")
	root.Env = append(root.Env, "GODEL_TEST_INPUT="+input)
	root.Next = func(result Result, err error) (*Node, error) {
		if err != nil {
			return nil, err
		}
		if result != (Result{Text: "arbitrary output\n"}) {
			t.Fatalf("root callback result = %+v", result)
		}
		return inner, nil
	}
	got, err := execute(t.Context(), root, input)
	if err != nil {
		t.Fatal(err)
	}
	want := execution{Result: Result{Text: input}}
	if !sameExecutionOutcome(got, want) || len(got.Invocations) != 3 {
		t.Fatalf("execution = %+v, want %+v and three invocations", got, want)
	}
}

// sameExecutionOutcome compares tree outcomes without
// the private trace.
func sameExecutionOutcome(got, want execution) bool {
	got.Invocations = nil
	return reflect.DeepEqual(got, want)
}

func TestExecuteTreeStopAndNilLeaf(t *testing.T) {
	root := helperNode(t, "output", " unchanged response \n", "")
	root.Next = func(Result, error) (*Node, error) { return nil, nil }
	got, err := execute(t.Context(), root, "task")
	want := execution{Result: Result{Text: " unchanged response \n"}}
	if err != nil || !sameExecutionOutcome(got, want) || len(got.Invocations) != 1 {
		t.Fatalf("nil leaf = %+v, %v; want %+v and one invocation", got, err, want)
	}
	root.Next = func(Result, error) (*Node, error) { return Stop(), nil }
	got, err = execute(t.Context(), root, "task")
	want.Stopped = true
	if err != nil || !sameExecutionOutcome(got, want) || len(got.Invocations) != 1 {
		t.Fatalf("returned Stop = %+v, %v; want %+v and one invocation", got, err, want)
	}
}

func TestExecuteTreeStopRoot(t *testing.T) {
	root := Stop()
	root.Exec = "/not/executed"
	root.Next = func(Result, error) (*Node, error) {
		t.Fatal("Stop root invoked Next")
		return nil, nil
	}
	got, err := execute(t.Context(), root, "ignored")
	if err != nil || !reflect.DeepEqual(got, execution{Stopped: true}) {
		t.Fatalf("direct Stop = %+v, %v", got, err)
	}
}

func TestExecuteTreeCallbackError(t *testing.T) {
	failure := errors.New("caller could not interpret response")
	root := helperNode(t, "output", "uninterpreted output\n", "")
	root.Next = func(result Result, err error) (*Node, error) {
		// Result is supplied by value; changes
		// cannot rewrite history.
		result.Text = "not the result"
		return Stop(), failure
	}
	got, err := execute(t.Context(), root, "task")
	if !errors.Is(err, failure) {
		t.Fatalf("callback error = %v, want %v", err, failure)
	}
	want := execution{Result: Result{Text: "uninterpreted output\n"}}
	if !sameExecutionOutcome(got, want) || len(got.Invocations) != 1 || got.Invocations[0].Error != failure.Error() {
		t.Fatalf("callback failure lost result or observation: %+v", got)
	}
}

func TestExecuteTreeInvalidExecutedNode(t *testing.T) {
	got, err := execute(t.Context(), nil, "task")
	if err == nil || !strings.Contains(err.Error(), "nil node in execution tree") || !reflect.DeepEqual(got, execution{}) {
		t.Fatalf("nil root = %+v, %v", got, err)
	}
	got, err = execute(t.Context(), &Node{}, "task")
	if err == nil || !strings.Contains(err.Error(), "ordinary node requires an executable") || !reflect.DeepEqual(got, execution{}) {
		t.Fatalf("invalid root = %+v, %v", got, err)
	}
	root := helperNode(t, "output", "selected", "")
	root.Next = func(Result, error) (*Node, error) { return &Node{}, nil }
	got, err = execute(t.Context(), root, "task")
	if err == nil || !strings.Contains(err.Error(), "ordinary node requires an executable") {
		t.Fatalf("invalid continuation error = %v", err)
	}
	if got.Result.Text != "selected" || len(got.Invocations) != 1 {
		t.Fatalf("invalid continuation lost prior invocation: %+v", got)
	}
}

func TestExecuteTreeSelectedCycleCancellation(t *testing.T) {
	root := helperNode(t, "output", "reply", "")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	root.Next = func(Result, error) (*Node, error) {
		calls++
		if calls == 2 {
			cancel()
		}
		return root, nil
	}
	got, err := execute(ctx, root, "task")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("selected cycle error = %v, want cancellation", err)
	}
	if len(got.Invocations) != 2 || calls != 2 {
		t.Fatalf("cycle made %d calls to Next and recorded %d invocations, want two of each", calls, len(got.Invocations))
	}
}

func TestExecuteTreeFailure(t *testing.T) {
	root := helperNode(t, "fail")
	got, err := execute(t.Context(), root, "task")
	if err == nil {
		t.Fatal("expected failure")
	}
	if want := "exit status 23; stderr: diagnostic detail\nyah-session: failed-session\n"; !strings.HasSuffix(err.Error(), want) {
		t.Errorf("error = %q, want suffix %q", err, want)
	}
	want := execution{Result: Result{Text: "partial output\n"}}
	if !sameExecutionOutcome(got, want) || len(got.Invocations) != 1 || got.Invocations[0].Error != "exit status 23" {
		t.Fatalf("failed execution = %+v, want %+v and failure observation", got, want)
	}
}

func TestInvokeStartFailure(t *testing.T) {
	n := &Node{Exec: filepath.Join(t.TempDir(), "missing")}
	got, err := execute(t.Context(), n, "task")
	if !errors.Is(err, os.ErrNotExist) || len(got.Invocations) != 1 {
		t.Fatalf("missing executable: %+v, %v", got, err)
	}
	m := got.Invocations[0]
	if !strings.Contains(m.Error, "no such file") {
		t.Fatalf("lookup failure observation: %+v", m)
	}
	if _, _, err := invoke(context.Background(), nil, ""); err == nil {
		t.Fatal("nil invocation succeeded")
	}
}

func TestInvokeCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, m, err := invoke(ctx, helperNode(t, "wait"), "task")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled invocation: %v", err)
	}
	if m.Error != context.Canceled.Error() {
		t.Fatalf("pre-start cancellation observation: %+v", m)
	}
	ctx, cancel = context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if _, err := execute(ctx, helperNode(t, "wait"), "task"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline invocation: %v", err)
	}
}

func TestParallel(t *testing.T) {
	requireSystemd(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	const input = " original task\n"
	secondDone := make(chan struct{})
	first := &Node{Exec: "true", Next: func(Result, error) (*Node, error) {
		select {
		case <-secondDone:
			return &Node{Exec: "tr", Args: []string{"a-z", "A-Z"}}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}}
	second := Parallel([]*Node{{Exec: "cat"}, Stop()}, func(r []Result) (Result, error) {
		if r[1] != (Result{}) {
			t.Errorf("Stop returned %+v", r[1])
		}
		return r[0], nil
	})
	second.Next = func(Result, error) (*Node, error) {
		close(secondDone)
		return Stop(), nil
	}
	root := Parallel([]*Node{first, second}, func(r []Result) (Result, error) {
		return Result{Text: r[0].Text + ":" + r[1].Text}, nil
	})
	root.Next = func(r Result, err error) (*Node, error) {
		if err != nil {
			return nil, err
		}
		if r.Text != strings.ToUpper(input)+":"+input {
			t.Errorf("joined result = %q", r.Text)
		}
		return &Node{Exec: "cat"}, nil
	}
	got, err := execute(ctx, root, input)
	if err != nil || got.Stopped || got.Result.Text != input || len(got.Invocations) != 2 {
		t.Fatalf("execution = %+v, %v", got, err)
	}
	b := got.Invocations[0].Branches
	if len(b) != 2 || len(b[0]) != 2 || len(b[1]) != 1 || len(b[1][0].Branches) != 2 {
		t.Fatalf("branch history = %+v", b)
	}
}

func TestParallelCancelsSibling(t *testing.T) {
	requireSystemd(t)
	dir := t.TempDir()
	wait := &Node{Directory: dir, Exec: "sh", Args: []string{"-c", "echo ready > ready; exec sleep 30"}}
	fail := &Node{Directory: dir, Exec: "sh", Args: []string{"-c", "until test -s ready; do sleep .01; done; exit 23"}}
	root := Parallel([]*Node{wait, fail}, func([]Result) (Result, error) {
		t.Fatal("join called after failure")
		return Result{}, nil
	})
	wait.Next = func(Result, error) (*Node, error) {
		t.Error("canceled sibling called Next")
		return nil, nil
	}
	root.Next = func(_ Result, err error) (*Node, error) {
		if err == nil || !strings.Contains(err.Error(), "exit status 23") {
			t.Fatalf("branch failure = %v", err)
		}
		return Stop(), nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	got, err := execute(ctx, root, "task")
	if err != nil || !got.Stopped || ctx.Err() != nil {
		t.Fatalf("parallel failure = %v, context = %v", err, ctx.Err())
	}
	b := got.Invocations[0].Branches
	if b[0][0].Error == "" || b[1][0].Error != "exit status 23" {
		t.Fatalf("lost cancellation or failure: %+v", b)
	}
}

func TestParallelErrors(t *testing.T) {
	failure := errors.New("cannot reconcile")
	join := func([]Result) (Result, error) { return Result{}, failure }
	for _, root := range []*Node{Parallel(nil, join), Parallel([]*Node{Stop()}, nil), Parallel([]*Node{nil}, join)} {
		if _, err := execute(t.Context(), root, ""); err == nil || errors.Is(err, failure) {
			t.Errorf("invalid Parallel: %v", err)
		}
	}
	root := Parallel([]*Node{Stop()}, join)
	root.Next = func(_ Result, err error) (*Node, error) {
		return nil, err
	}
	got, err := execute(t.Context(), root, "")
	if !errors.Is(err, failure) || got.Invocations[0].Error != failure.Error() {
		t.Fatalf("join failure = %+v, %v", got, err)
	}
}

func TestParallelParentCancellation(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	requireSystemd(t)
	branch := &Node{Exec: "true", Next: func(Result, error) (*Node, error) {
		cancel(errors.New("shutdown"))
		return nil, nil
	}}
	root := Parallel([]*Node{branch}, func([]Result) (Result, error) {
		t.Fatal("join called after cancellation")
		return Result{}, nil
	})
	root.Next = func(Result, error) (*Node, error) {
		t.Fatal("Next called after cancellation")
		return nil, nil
	}
	_, err := execute(ctx, root, "")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("parent cancellation = %v", err)
	}
}

func TestParallelBranchRecovery(t *testing.T) {
	branch := helperNode(t, "fail")
	branch.Next = func(r Result, err error) (*Node, error) {
		if r.Text != "partial output\n" || err == nil || !strings.Contains(err.Error(), "exit status 23") {
			return nil, fmt.Errorf("unexpected branch result: %+v, %v", r, err)
		}
		return &Node{Exec: "cat"}, nil
	}
	root := Parallel([]*Node{branch, {Exec: "cat"}}, func(r []Result) (Result, error) {
		return Result{Text: r[0].Text + r[1].Text}, nil
	})
	got, err := execute(t.Context(), root, "task")
	if err != nil || got.Result.Text != "tasktask" || got.Invocations[0].Branches[0][0].Error != "exit status 23" {
		t.Fatalf("recovery = %+v, %v", got, err)
	}
}
