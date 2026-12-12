// Package godel runs trees of commands, agents, and other `godel` programs.
// A program can run branches in parallel or choose one path. It can also
// revise its live source and start a fresh run with those changes.
// Self-improvement and looping are optional.
//
// A process reads a task on stdin and writes its result on stdout. [Node.Next]
// can inspect both the output and the error to choose a continuation. Use
// [Parallel] to run several trees on the same task and combine their results.
// An optional [Params.After] tree receives a JSON record of the work.
//
// Set [Node.Exec] to the executable and Args to its arguments. For an agent
// harness such as "claude", "pi", or "codex", supply instructions in Args
// and choose a noninteractive output mode your program can interpret.
//
// Start with one useful command. Add transitions for specialized tasks, or invoke
// another `godel` program to work on a smaller goal. You choose the goal, what
// work to try, and when the program should stop. The examples below develop a
// textually grounded analysis of Wittgenstein's private-language argument,
// consider objections, and revise the interpretation.
//
// Running nodes requires Linux, systemd-run, systemctl, and a working user
// systemd manager.
//
// # A first program
//
// This program asks Claude Code to analyze Wittgenstein's private-language
// argument. [Node] describes the command, and [Run] executes it and returns
// its output.
//
// Put the program in main.go in its own module. Create the module with
// go mod init example.com/wittgenstein, then add the dependency with
// go get patel.codes/godel@latest. Run it from that module's live-source directory
// with Go and an authenticated claude on PATH.
//
//	package main
//
//	import (
//		"context"
//		"fmt"
//		"log"
//		"os"
//		"os/signal"
//		"syscall"
//
//		"patel.codes/godel"
//	)
//
//	func main() {
//		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
//		defer stop()
//		result, err := godel.Run(ctx, &godel.Params{
//			Node: &godel.Node{
//				Exec: "claude",
//				Args: []string{
//					"--print", "--output-format", "text",
//					"--append-system-prompt", `Analyze the question about Wittgenstein's
//	private-language argument. Cite relevant sections of Philosophical Investigations,
//	distinguish textual evidence from interpretation, and consider a serious
//	objection. Acknowledge uncertainty rather than inventing quotations.`,
//				},
//			},
//		})
//		if err != nil {
//			log.Fatal(err)
//		}
//		fmt.Print(result.Text)
//	}
//
// From the example's module root, run:
//
//	printf '%s\n' "Does Wittgenstein rule out a private language, or only private criteria of correctness?" | go run .
//
// # Answer, reconsider, continue
//
// A decision tree lets the program choose whether to do more work or return
// an answer. This program uses Pi to assess the Wittgenstein analysis: Does it
// need better textual support or more work on objections? The caller interprets
// its response in [Node.Next] and chooses revision or [Stop].
//
// Loop passes the work output to a fresh invocation so the program can examine
// its answer again. In this example, After reviews the saved work record
// and can revise the live source before the next launch.
// You can use either option without the other.
//
// Use a separate module as above, with authenticated pi and codex on PATH.
// Pi assesses and answers; Codex handles self-improvement. The improvement
// process can edit the live source and retained learning materials.
//
// The prompts ask the program to preserve the original question and give a
// defensible interpretation. They do not enforce scholarly accuracy or eventual
// termination. Stop is the program's judgment that the analysis addresses the
// question. It does not settle the philosophical dispute.
//
// Within a run, the assessment and its continuation get the same original
// input. For revision, Next also saves the assessment to assessment.json in
// the example module, replacing the previous critique. The reviser reads it
// alongside the task on stdin. Across loop launches, the handoff keeps the
// original question alongside the candidate. Adapt
// that output format to carry the context your program needs. The final result
// is the complete decision JSON, including the question and answer, unchanged.
//
//	package main
//
//	import (
//		"context"
//		"encoding/json"
//		"fmt"
//		"log"
//		"os"
//		"os/signal"
//		"strings"
//		"syscall"
//
//		"patel.codes/godel"
//	)
//
//	func decide(data []byte, revise *godel.Node) (*godel.Node, error) {
//		var decision struct {
//			Action   string `json:"action"`
//			Question string `json:"question"`
//			Answer   string `json:"answer"`
//			Critique string `json:"critique"`
//		}
//		if err := json.Unmarshal(data, &decision); err != nil {
//			return nil, fmt.Errorf("invalid Wittgenstein decision: %w", err)
//		}
//		if strings.TrimSpace(decision.Question) == "" {
//			return nil, fmt.Errorf("decision must preserve the original question")
//		}
//		switch decision.Action {
//		case "revise":
//			if strings.TrimSpace(decision.Critique) == "" {
//				return nil, fmt.Errorf("revise decision requires a critique")
//			}
//			if err := os.WriteFile("assessment.json", data, 0600); err != nil {
//				return nil, err
//			}
//			return revise, nil
//		case "done":
//			if strings.TrimSpace(decision.Answer) == "" {
//				return nil, fmt.Errorf("done decision requires an answer")
//			}
//			return godel.Stop(), nil
//		default:
//			return nil, fmt.Errorf("unknown decision action %q", decision.Action)
//		}
//	}
//
//	func main() {
//		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
//		defer stop()
//
//		revise := &godel.Node{
//			Exec: "pi",
//			Args: []string{
//				"--print", "--mode", "text",
//				"--append-system-prompt", `Analyze the original question about Wittgenstein's
//	private-language argument, or revise the supplied candidate. Cite relevant
//	sections of Philosophical Investigations, distinguish textual evidence from
//	interpretation, consider a serious objection, and acknowledge uncertainty.
//	Do not invent quotations.
//	Read assessment.json in the current directory and address its critique.
//	Return only a JSON handoff with "question" (the ORIGINAL QUESTION
//	verbatim, preserving all qualifications and constraints) and "answer" (the
//	CANDIDATE ANSWER).`,
//			},
//		}
//		node := &godel.Node{
//			Exec: "pi",
//			Args: []string{
//				"--print", "--mode", "text",
//				"--append-system-prompt", `Input is either an original question or a JSON
//	handoff containing "question" and "answer" about Wittgenstein's private-language
//	argument. Assess the analysis. Choose "revise" if it is absent, lacks relevant
//	section references to Philosophical Investigations, conflates textual evidence
//	with interpretation, or neglects a serious objection. Choose "done" when it
//	addresses the question with a supported interpretation, considers the objection,
//	and acknowledges remaining uncertainty. For revision, explain the gap the next
//	reader should address.
//	Return only one JSON object, with no Markdown fences or other text:
//	{"action":"revise","question":"the original question verbatim","critique":"what needs revision"}
//	or {"action":"done","question":"the original question verbatim","answer":"the final analysis"}.
//	Preserve all original qualifications and constraints.`,
//			},
//			Next: func(result godel.Result, err error) (*godel.Node, error) {
//				if err != nil {
//					return nil, err
//				}
//				return decide([]byte(result.Text), revise)
//			},
//		}
//		result, err := godel.Run(ctx, &godel.Params{
//			Node: node,
//			After: &godel.Node{
//				Exec: "codex",
//				Args: []string{
//					"exec", "--skip-git-repo-check",
//					"--dangerously-bypass-approvals-and-sandbox",
//					`Review the JSON work record on stdin. The goal is a textually
//	grounded analysis of Wittgenstein's private-language argument. Compare
//	input, final_response, and failure. If the program could better distinguish
//	textual evidence from interpretation, edit its Go source in the current
//	directory and check that it builds. Otherwise leave it alone.`,
//				},
//			},
//			Loop: true,
//		})
//		if err != nil {
//			log.Fatal(err)
//		}
//		fmt.Print(result.Text)
//	}
//
// From this example's module root, run:
//
//	printf '%s\n' "Does Wittgenstein rule out a private language, or only private criteria of correctness?" | go run .
//
// # Making a decision node
//
// A [Node] can set Next to choose a continuation from its [Result] and error.
// The consuming Go program owns the harness prompt and output interpretation.
// The library owns process execution, traversal, and history. It does not parse
// decision output or add response instructions to the process's arguments.
//
// A useful decision has a concrete question and continuations that act on it.
// The example above asks Pi for JSON in text mode and uses encoding/json
// to check the reply in Next. Pi's --mode json emits a stream of session
// events, not a single decision matching a schema.
//
// To choose directly from the task, use a root such as
// &godel.Node{Exec: "cat", Next: choose}. Then choose receives the resolved
// task in Result.Text, even when the input came from history.
//
// # Structured decisions
//
// If your harness supports structured output, give it a schema for the
// decision and decode the response in [Node.Next]. Check that the chosen
// action has what it needs. Here, decide requires a critique for revision
// and an answer for a finished analysis.
//
// For example, with Claude Code, pass the schema as one argument to
// --json-schema. With --output-format json, the decision is in the
// structured_output field of the response, not the result string.
// Replace the node declaration in the Pi example with the following:
//
//	const schema = `{
//	  "type": "object",
//	  "properties": {
//	    "action": {"type": "string", "enum": ["revise", "done"]},
//	    "question": {"type": "string"},
//	    "critique": {"type": "string"},
//	    "answer": {"type": "string"}
//	  },
//	  "required": ["action", "question"],
//	  "additionalProperties": false
//	}`
//	node := &godel.Node{
//		Exec: "claude",
//		Args: []string{
//			"--print", "--output-format", "json", "--json-schema", schema,
//			"--append-system-prompt", `Assess the supplied answer, not your own.
//	For a question alone, choose revise and explain what an answer must cover.
//	For a question and answer, choose revise and give a critique if the answer
//	lacks textual support, confuses interpretation with evidence, or neglects
//	a serious objection. Otherwise choose done and copy the full answer.
//	Always copy the original question verbatim.`,
//		},
//		Next: func(r godel.Result, err error) (*godel.Node, error) {
//			if err != nil {
//				return nil, err
//			}
//			var reply struct {
//				Subtype  string          `json:"subtype"`
//				IsError  bool            `json:"is_error"`
//				Decision json.RawMessage `json:"structured_output"`
//			}
//			if err := json.Unmarshal([]byte(r.Text), &reply); err != nil {
//				return nil, err
//			}
//			if reply.IsError || reply.Subtype != "success" || len(reply.Decision) == 0 {
//				return nil, fmt.Errorf("no structured decision (subtype %q)", reply.Subtype)
//			}
//			return decide(reply.Decision, revise)
//		},
//	}
//
// The reviser reads just the decision from assessment.json. At [Stop],
// the program returns the entire response, including the outer object.
// Next chooses a continuation; it does not rewrite the result.
//
// # Composing specialists and tools
//
// Transitions can give the Wittgenstein program several ways to approach the
// question. You might give close reading of Philosophical Investigations,
// research into competing interpretations, and criticism of the draft their
// own continuations. Or use a conventional tool to look up section references.
// A continuation can itself be a decision tree.
//
// Use [Parallel] to run all three reviews concurrently. Each reviewer can
// be a whole tree. The join receives three results in declaration order,
// regardless of which finishes first. It chooses the combined format.
//
// If each reviewer prints one JSON value, this join produces JSON Lines
// (JSONL). Use encoding/json's Compact to validate each value and remove
// formatting newlines before adding one newline per review:
//
//	reviewers := []*godel.Node{reading, research, criticism}
//	review := godel.Parallel(reviewers, func(results []godel.Result) (godel.Result, error) {
//		var out bytes.Buffer
//		for i, r := range results {
//			if err := json.Compact(&out, []byte(r.Text)); err != nil {
//				return godel.Result{}, fmt.Errorf("review %d: %w", i, err)
//			}
//			out.WriteByte('\n')
//		}
//		return godel.Result{Text: out.String()}, nil
//	})
//
// Each line contains the full JSON value from one branch. For just the
// decisions in the preceding example, extract structured_output from each
// response before compacting it.
//
// Set review.Next to act on the combined text. As with process nodes,
// the next command still receives the original task on stdin. History
// records the parallel step with each branch's invocations nested under it.
// Separate working directories if reviewers write conflicting files.
//
// Process nodes invoke executables. Existing tools and custom harnesses can sit
// alongside agents without sharing an implementation language. A [Node] can
// also invoke another `godel` program. Here childSource is the child's absolute
// live-source module directory:
//
//	child := &godel.Node{
//		Directory: childSource,
//		Exec:      "go",
//		Args:      []string{"run", "."},
//	}
//
// Use child as a work node or continuation. It runs in a separate
// process with its own call to Run, history, and loop policy.
// For example, a child with an After tree and Loop disabled can examine
// an objection to the private-language argument, improve itself, and return
// its analysis to the parent. A looping child keeps control until it returns
// or is stopped. Compose programs through subprocess nodes, not repeated
// Run calls in one process.
//
// A child can do work concurrently. For example, its harness can ask two
// subagents to review the same draft in parallel and return one assessment
// on stdout. The parent need not know how the review was divided. If it needs
// each reviewer's findings, it can ask for them in the child's output. The
// parent records one invocation for that node, not one per reviewer.
// Context cancellation targets the node's systemd scope. A second Run for
// the same canonical source directory panics if the program lock is held.
//
// The parent receives the child's stdout. Put incidental diagnostics on stderr.
// Use stdout for the result and any context the parent needs. Across loop
// launches, that might include the research question, section references,
// competing readings, or unresolved objections. `godel` passes the output on
// unchanged. It does not merge it with the original task.
//
// # Evolving the program
//
// Self-improvement is not limited to prompt edits. The consuming program's
// live source includes its tree, strategy, dependencies, and custom harness
// code. For the Wittgenstein program, you might separate textual research from
// argument criticism, add a section-reference lookup tool, or change the handoff
// to retain objections that earlier drafts overlooked. These are things to try,
// not a required design or sequence.
//
// Self-improvement is one use of After. The program supplies the goal and
// instructions in Args. Nothing in [Run] tells a node to change the source.
// The same mechanism can run a verifier or publish a report instead.
// Changes to live source affect later launches, not the completed work.
//
// Each registered program keeps run records under $HOME/.godel. They describe
// the work, not the source that produced it. To compare or undo edits, preserve
// the source before the run using your own version control or backup workflow.
//
// Nodes can include findings, checks, resource reports, or artifact references
// in their output when useful to later work or improvement. Choose a form that
// fits the program. There is no required evidence schema or evaluation gate.
// These reports come from the nodes. `godel` itself records invocation timing
// and errors. History keeps the final work response, not
// every intermediate stdout. To make an intermediate result available for
// later improvement, save it durably and name its path in the improver's
// arguments or in the final work output.
//
// A source change is an experiment, not proof of improvement. Use results and
// retained experience to decide what to keep, revise, or try next.
//
// # Reference: runs and input
//
// Construction does not execute work. Call [Run] exactly once per process
// lifetime. A second call panics, even if the first call failed.
//
// Launch from the consuming program's live-source directory. Its canonical path
// identifies the registered program. A node can use another operating directory
// without changing that source identity.
//
// To supply a task, pipe nonwhitespace input or redirect a task file to stdin.
// Close stdin to signal EOF. Explicit nonblank input from nonterminal stdin
// wins and is passed through unchanged. Terminals and other character devices,
// including /dev/null, are not read.
//
// For these devices, empty stdin, or whitespace-only stdin, `godel` uses the
// registered program's most recent saved nonblank final_response, unchanged.
// It scans history in descending UUIDv7 .json filename order as a practical
// recency convention. It skips blank responses regardless of run status.
// If no usable output is found, Run returns an error. An unreadable or
// malformed record encountered during the scan is also an error.
//
// A saved handoff, partial output from failed work, or an already-final answer
// can all become input to a fresh run. Each invocation gets a new run ID and
// history record, even when its input came from history. A fresh loop launch
// uses the same fallback rule if the preceding work output was blank.
//
// # Reference: processes and transitions
//
// Nodes execute directly, without a shell. Exec names the executable, Args
// holds its arguments, and Directory selects its operating directory. Env
// overrides inherited environment entries. Executable lookup uses the runner's
// PATH before applying node environment overrides.
//
// Each process receives finite stdin and EOF. Its stdout is preserved exactly.
// Its stderr is sent to the runner's stderr as diagnostics, not interpreted
// as session metadata. A harness that needs a transcript link can save it
// itself or include it in its output.
//
// Each continuation receives the original input of its tree on stdin, not
// the preceding process's output. Next sees both the result, including any
// partial stdout, and the error. Without Next, an error fails the tree.
// With Next, the returned error decides whether the failure propagates.
// For example, to try a different process on the same input:
//
//	primary.Next = func(r godel.Result, err error) (*godel.Node, error) {
//		if err != nil {
//			return fallback, nil
//		}
//		return nil, nil
//	}
//
// Returning nil, nil accepts the current result, even partial output from
// a failed process. Returning nil, err propagates the error. An unhandled
// branch failure cancels its siblings and skips the join. Once the branches
// finish, Next on the parallel node can handle the failure. Cancellation
// of the enclosing context bypasses Next. Errors in storage, locking, and
// relaunch go directly to the caller of Run.
//
// Returning [Stop] ends the tree normally with the current Result unchanged.
// Inside [Parallel], Stop ends only its branch. In the outer work tree,
// unlike an ordinary leaf, Stop also prevents a loop launch.
// A Stop root invokes no process and yields an empty Result. Nodes are validated
// only when reached; cycles continue until canceled or stopped. There is no
// fixed run limit if the program keeps choosing more work.
//
// # Reference: After and loops
//
// Run saves the work record before executing [Params.After]. If set, After
// runs even when work failed or stopped, unless the context was canceled.
// It is an ordinary tree. Its input is the saved record as one JSON object,
// without any prompt. Fields include source (the live source directory),
// input, final_response (possibly partial), status, stopped, failure, and
// invocations. The record is updated with the After outcome separately.
//
// An error in After cannot erase a work error. Run returns unhandled errors
// from either tree, joined if both failed, with a nil result and no relaunch.
// For a best-effort report, handle the error explicitly:
//
//	report.Next = func(_ godel.Result, err error) (*godel.Node, error) {
//		if err != nil {
//			log.Printf("report: %v", err)
//		}
//		return nil, nil
//	}
//
// Stop in After ends only that tree. Neither its result nor its Stop replaces
// the work tree's result or controls Loop.
//
// Restart policy belongs to the caller or an external supervisor. Starting
// again without explicit input creates a fresh run from the most recent
// saved nonblank response, possibly partial output from failed work. It does
// not resume a stopped process or automatically retry the failed task.
//
// If Loop is false or the work tree stopped, Run returns the work result.
// Otherwise, it replaces the runner with a fresh go run . in the live-source
// directory. The previous work output becomes stdin, not the After
// response. Only live source is built.
//
// Main and setup run again. Contexts and other in-memory state do not survive.
// The launch preserves stdout, stderr, environment, and command-line arguments.
// The runner is replaced, not kept as a waiting parent. However, the Go tool
// waits for the program it starts. Each loop leaves a waiting Go-tool wrapper
// until the final invocation exits.
//
// # Reference: locking and cancellation
//
// A program holds godel.lock while Run executes. Contention on this lock
// panics. On a loop launch, exec closes the lock and the next invocation takes
// a fresh nonblocking exclusive lock in Run. Another invocation can acquire
// the lock in that gap. The next invocation panics if the competitor still
// holds it. No lock descriptor is inherited.
//
// Each process runs in its own transient user systemd scope.
// Context cancellation sends SIGKILL to the scope, including descendants that
// change process groups. There is no process-group fallback if the user manager
// is unavailable. Waiting for inherited output pipes is bounded.
//
// Callers should cancel the context on interrupt and termination signals,
// as the examples do. Killing the runner with SIGKILL cannot trigger
// cancellation and is not guaranteed to clean up its scopes.
//
// # Running Unix programs
//
// [Node.Exec] can name any executable. One node can run an entire
// inference graph, a deterministic search, or both.
//
// Suppose you integrate a polynomial on [0, 1] by the trapezoidal rule.
// Does doubling the number of intervals always cut the absolute error
// at least in half? You could write three programs that read the same
// polynomial on stdin and run them with [Parallel]:
//
//	explore := &godel.Node{Exec: "./explore"}
//	ring := &godel.Node{Exec: "./ring"}
//	search := &godel.Node{Exec: "./search", Args: []string{"-levels", "12"}}
//
// Explore asks a model to devise eight approaches to the problem.
// It runs each in parallel, has critics challenge the proposals in
// pairs, and combines the revisions after an independent audit.
//
// Ring encodes a specific proof strategy. Four specialists study local
// error, cancellation, boundary terms, and possible counterexamples.
// Arrange their claims in a ring and assign a reviewer to each adjacent
// pair. Each specialist revises its claim using both reviews. A final call
// identifies the bound they establish or the first gap in the proof.
//
// Search checks the first twelve levels with exact arithmetic. A single
// counterexample can settle the question. Twelve successes cannot.
//
// Each program writes its conclusion and evidence to stdout. The join
// sees three [Result] values, regardless of how many model calls or
// calculations went into them.
//
// # Security
//
// This package provides absolutely no security properties: Callers are
// expected to bring their own solution for running untrusted agents using
// trusted harnesses.
package godel
