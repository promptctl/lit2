// Package root is the composition root, the one place the outside world
// enters lit2.
//
// It sits beside the stack (architecture.md §6): the one place a store is
// opened and the clock, entropy, the writer identity, the principal's key
// and the agent label are read. Main reads the world into a Process once;
// Run is the dispatcher every invocation passes through, in the order of §5.
// Tests enter through NewHarness, running the same Run over a fixed clock, seeded
// entropy, a fixed writer, and in-memory fakes.
package root

import (
	"errors"
	"fmt"
	"io"
	"syscall"
	"time"

	"github.com/promptctl/lit2/internal/cli"
	"github.com/promptctl/lit2/internal/command"
	"github.com/promptctl/lit2/internal/commandname"
	"github.com/promptctl/lit2/internal/config"
	"github.com/promptctl/lit2/internal/files"
	"github.com/promptctl/lit2/internal/fold"
	"github.com/promptctl/lit2/internal/git"
	"github.com/promptctl/lit2/internal/reason"
	"github.com/promptctl/lit2/internal/store"
	"github.com/promptctl/lit2/internal/verbs"
)

// Process holds the external dependencies for an invocation, constructed once by Main
// or NewHarness with every field populated so downstream code never checks for nil.
// Checkout location and opened store are resolved per invocation:
// Run locates the checkout via Locate and IdentityFiles and opens the store
// via Stores, executing identical steps against disk or in-memory fakes.
type Process struct {
	Clock   command.Clock
	Entropy io.Reader
	// LitAgent is LIT_AGENT as the process read it, which labels the
	// events a run mints.
	LitAgent command.Variable
	// Locate is the checkout git finds where the invocation runs, none, or
	// a search that failed.
	Locate func() command.Located
	// Stores is the ports of a checkout's clone's store, every writer's.
	Stores func(git.Checkout) store.Ports
	// WorkTree is the files of a checkout's work tree's .lit directory,
	// read for workspace.toml and founding and written only by init,
	// creating them.
	WorkTree func(git.Checkout) files.Files
	// Code is a checkout's code repository, read for the blob HEAD holds
	// at a path and its history.
	Code func(git.Checkout) git.Code
	// Git is the record of each git process the invocation ran, for the
	// command's event.
	Git      func() []git.Spawn
	Fold     fold.Env
	Reader   config.ReaderVersion
	Commands command.Sink
	// IdentityFiles is a checkout's two identity directories, which admin
	// init mints into.
	IdentityFiles func(git.Checkout) (shared, private files.Files)
	// Pin is the files of a checkout's clone's founding pin, which admin
	// init writes once and every fold of the clone is seeded by.
	Pin      func(git.Checkout) files.Files
	In       io.Reader
	Out, Err io.Writer
}

// Run executes one CLI invocation for args and returns its exit code.
// For a recorded run, its error line is written to Err before writing the command
// event, returning the outcome's exit code unless both the command log write and
// the stderr warning fail. For an unrecorded run, any undelivered error output
// and panic stack are written to Err and cli.Unrecorded is returned `[LAW:nothing-unseen]`.
func Run(p Process, args []string) int {
	switch e := invoke(p, func() (cli.Summary, func(body) cli.Outcome) { return parsed(cli.Lit2, args) }).(type) {
	case command.Recorded:
		return logged(p, recorded(p.Commands, e.Event), e.Status)
	case command.Unrecorded:
		// [LAW:no-silent-failure] exception: the run is unrecorded, and its
		// exit code reports that regardless of whether stderr accepts the write.
		_ = writeStderr(p.Err, e.ErrorOutput+fmt.Sprintf("lit2: unrecorded: %v\n%s", e.Broke, e.Broke.Stack()))
		return cli.Unrecorded
	}
	panic("root: an Ended that is neither Recorded nor Unrecorded")
}

// writeStderr writes s to w, catching panics as errors so diagnostic writes
// outside Record's WriteError stage handle broken writers uniformly.
func writeStderr(w io.Writer, s string) error {
	return command.Caught(func() error {
		_, err := io.WriteString(w, s)
		return err
	}, func(broke command.Internal) error { return broke })
}

// recorded is what writing e to sink did: a sink or an encoding that
// panicked lost the event, as a write that failed did.
func recorded(sink command.Sink, e command.Event) command.Written {
	return command.Caught(func() command.Written { return sink.Write(e) }, func(broke command.Internal) command.Written { return command.Lost{Why: broke} })
}

// logged reports any command-log write or prune warnings to stderr and returns
// the final exit code: status unless the event was lost and writing that loss
// to stderr also failed, in which case cli.Unrecorded is the sole remaining
// channel. Leftover unpruned files do not alter the exit code.
func logged(p Process, w command.Written, status int) int {
	switch w := w.(type) {
	case command.Kept:
		for _, left := range w.Left {
			// [LAW:no-silent-failure] exception: the event is in the log and
			// the next write finds what this one left, so a stderr that will
			// not take it changes no status.
			_ = writeStderr(p.Err, "lit2: command log: "+left.String()+"\n")
		}
		return status
	case command.Lost:
		msg := fmt.Sprintf("lit2: command event not recorded: %v\n", w.Why)
		var broke command.Internal
		if errors.As(w.Why, &broke) {
			msg += string(broke.Stack())
		}
		// [LAW:no-silent-failure] exception: when stderr will not take the
		// loss, the exit status is the one channel left.
		if writeErr := writeStderr(p.Err, msg); writeErr != nil {
			return cli.Unrecorded
		}
		return status
	}
	panic(fmt.Sprintf("root: %T is not a Written", w))
}

// invoke runs a single invocation parsed by parseFn, shared by Main
// and Harness (including forged writes): it executes Record's stages in
// fixed order — minting trace ID and start timestamp, parsing arguments
// before I/O, locating the checkout and writer identity, running the command
// handler, checking write durability and leftover temp files, and writing
// any error line to Err.
func invoke(p Process, parseFn func() (cli.Summary, func(body) cli.Outcome)) command.Ended {
	return command.Record(p.Clock, p.Git, command.Stages[func(body) cli.Outcome]{
		Begin: func() command.Invocation {
			var trace command.TraceID
			if _, err := io.ReadFull(p.Entropy, trace[:]); err != nil {
				// [LAW:no-silent-failure] no trace id, no event: the run stops
				// here and Record returns Unrecorded.
				panic(fmt.Sprintf("minting the trace id: %v", err))
			}
			// read before the place, so the run's duration covers its reading
			return command.Invocation{Trace: trace, Version: p.Reader.String(), LitAgent: p.LitAgent, Started: p.Clock.Now()}
		},
		Parse:    parseFn,
		Locate:   p.Locate,
		Identify: func(l command.Located) command.Place { return identified(p, l) },
		Answer:   func(answer func(body) cli.Outcome, at command.Run) cli.Outcome { return answer(body{p: p, run: at}) },
		End: func(at command.Run, o cli.Outcome) cli.Outcome {
			// scan after Answer so temp files reaped during execution are excluded;
			// a scan that panics is a fact of the scan, so the outcome, and
			// the judgement of the writes, stand
			at.Stored().Temps = command.Caught(func() []command.Leftovers { return leftovers(p, at.Place()) }, func(broke command.Internal) []command.Leftovers {
				return []command.Leftovers{command.TempsScanBroke{Broke: broke}}
			})
			return durable(*at.Stored(), o)
		},
		// Record catches panics in WriteError and records ErrorWritePanicked
		// with its stack on the event
		WriteError: func(line string) error {
			_, err := io.WriteString(p.Err, line)
			return err
		},
	})
}

// parsed parses args against commands() and returns the command summary and
// answer: answer to the command, or the parse's refusal, one value
// whatever the parse did, so a run that parsed nothing runs the same
// steps as one that did. A table or a parse that panics, a lit2 bug, is
// an answer that fails with that panic, so the run still reads its place
// and ends as every run does.
func parsed(commands func() cli.Commands, args []string) (cli.Summary, func(body) cli.Outcome) {
	a := command.Caught(func() parsedCommand {
		c := commands()
		p, err := cli.Parse(c, args)
		if err != nil {
			return parsedCommand{cli.Unparsed(), func(body) cli.Outcome { return failed(err) }}
		}
		return parsedCommand{p.Summary, func(r body) cli.Outcome { return dispatch(r, c, p) }}
	}, func(broke command.Internal) parsedCommand {
		return parsedCommand{cli.Unparsed(), func(body) cli.Outcome { return cli.Failed{Failure: broke} }}
	})
	return a.summary, a.answer
}

// parsedCommand pairs a parsed CLI summary with its execution handler.
type parsedCommand struct {
	summary cli.Summary
	answer  func(body) cli.Outcome
}

// body is one invocation as its answer sees it: the process, and the run
// Record holds, tracking start time, checkout location, and execution
// facts go. Admin init's mint moves the run's place, so the place
// recorded is the place it moved to.
type body struct {
	p   Process
	run command.Run
}

// now is the clock's first reading, the run's now.
func (r body) now() time.Time { return r.run.Started() }

// writes returns the recorder for store and file writes during this run.
func (r body) writes() writes { return writes{stored: r.run.Stored()} }

// dispatch binds each command to its body. Every verb runs the steps of §5
// in order on every call: open and fold, the version in force loaded, then
// its own body. Only the unbuilt row names the command it runs, and by
// the parsed summary; user-facing messages referencing commands
// reads commandname.
func dispatch(r body, commands cli.Commands, p cli.Parsed) cli.Outcome {
	switch c := p.Command.(type) {
	case cli.Help:
		return written(io.WriteString(r.p.Out, cli.HelpText(commands, r.fields())))
	case cli.Get:
		return r.verb(func(v inForce) cli.Outcome { return v.get(c.Paths()) })
	case cli.Set:
		return r.verb(func(v inForce) cli.Outcome { return v.write(verbs.Set, pairs(c.Pairs()), c.Flags()) })
	case cli.Add:
		return r.verb(func(v inForce) cli.Outcome { return v.write(verbs.Add, pairs(c.Pairs()), c.Flags()) })
	case cli.Rm:
		return r.verb(func(v inForce) cli.Outcome { return v.write(verbs.Rm, paths(c.Paths()), c.Flags()) })
	case cli.Init:
		return r.init()
	case cli.Sync:
		return notBuilt(p.Summary.Name, "lit-converge-5eq")
	case cli.Commit:
		return r.stored(opened.commit)
	case cli.Status:
		return r.stored(opened.status)
	}
	panic(fmt.Sprintf("root: %T is not a Command", p.Command))
}

// written is the outcome of writing the answer to stdout. EPIPE is the
// reader closing early, as `lit2 ... | head` does: the requested output was produced, so it
// is Done, silent and 0, as conventional tools are. Any other failed write
// is the environment's, stdout closed or full, never a lit2 bug.
func written(_ int, err error) cli.Outcome {
	if err != nil && !errors.Is(err, syscall.EPIPE) {
		return cli.Failed{Failure: output{err: err}}
	}
	return cli.Done{}
}

// output is an answer that could not be written to stdout.
type output struct{ err error }

func (o output) Error() string     { return "writing the answer to stdout: " + o.err.Error() }
func (o output) Unwrap() error     { return o.err }
func (output) Class() reason.Class { return reason.ClassEnvironment }
func (output) Reason() string      { return "output" }

// failed is an error as an outcome: a Failure is its own class, and any
// other error is a lit2 bug, reported as one `[LAW:no-silent-failure]`.
func failed(err error) cli.Outcome {
	var f reason.Failure
	if errors.As(err, &f) {
		return cli.Failed{Failure: f}
	}
	return cli.Failed{Failure: command.Broke(err)}
}

// notBuilt ends a row whose body is not in this binary yet, naming ticket,
// the ticket that builds it (D14). Once the last body is bound it is
// unused, and the lint forces its deletion.
func notBuilt(verb commandname.Name, ticket string) cli.Outcome {
	return cli.Failed{Failure: command.Broke(fmt.Errorf("%w: lit2 %s is not built in this binary; %s builds it", errNotBuilt, verb, ticket))}
}

// errNotBuilt is a row whose body this binary does not hold.
var errNotBuilt = errors.New("an unbuilt command")
