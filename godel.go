package godel

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
)

// Run executes params.Node, saves its [Result], and runs the
// params.After.
//
// Run claims input over stdin or the latest, saved, nonblank
// work output.
//
// Run panics on a second call in the same process or contention
// for the program lock.
func Run(ctx context.Context, params *Params) (*Result, error) {
	claimRun()
	if params == nil || params.Node == nil {
		return nil, errors.New("godel: params and node are required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	input, err := readTask(ctx)
	if err != nil {
		return nil, err
	}
	p, err := registerProgram(cwd)
	if err != nil {
		return nil, fmt.Errorf("godel: register source: %w", err)
	}
	return p.run(ctx, params, input, cwd)
}

// Parallel returns a [Node] that runs one or more branches concurrently
// on the same input.
//
// If all branches succeed, join receives their [Result] values in
// declaration order. A [Stop] ends only its branch.
//
// An unhandled branch error cancels the other branches. Parallel waits
// for them and skips join.
//
// [Node.Next] receives the result and any branch or join error. Parallel
// ignores the returned node's process fields.
//
// Branch callbacks must synchronize access to shared state.
func Parallel(nodes []*Node, join func([]Result) (Result, error)) *Node {
	return &Node{parallel: &parallel{
		branches: slices.Clone(nodes),
		join:     join,
	}}
}

// Stop returns a [Node] that ends the current
// tree without changing its [Result].
func Stop() *Node { return &Node{stop: true} }

// Params describes one run. Node is the required work tree.
type Params struct {
	Node *Node

	// After runs on the saved work record
	// as JSON, even after a work error or
	// Stop, unless canceled. It cannot
	// replace the work result. An unhandled
	// error in either tree fails Run and
	// prevents looping.
	After *Node

	// Loop launches the live source again
	// with the work result on stdin unless
	// the work tree returned Stop.
	Loop bool
}

// Node describes a computation and its
// optional continuation.
type Node struct {
	Directory string
	Exec      string
	Args      []string
	Env       []string

	// Next receives the result and error of the
	// process or parallel step. Returning a nil
	// error handles any failure. A nil node ends
	// the tree with the current result; another
	// node receives the same original input.
	// Without Next, the result and error stand.
	// Cancellation bypasses Next.
	Next     func(Result, error) (*Node, error)
	stop     bool
	parallel *parallel
}

// Result carries process stdout or the
// joined output of a [Node] that was
// constructed using [Parallel].
type Result struct {
	Text string
}

type parallel struct {
	branches []*Node
	join     func([]Result) (Result, error)
}
