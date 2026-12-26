// Package command records one structured local command-log event per CLI
// invocation.
//
// Record executes an invocation's stages in order and emits a local wide
// event (never synced) `[LAW:nothing-unseen]`. Each invocation finishes either
// as Recorded (capturing every fact gathered before termination) or Unrecorded
// (when an initial or final required read failed).
package command

import (
	"encoding/hex"
	"errors"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/promptctl/lit2/internal/cli"
	"github.com/promptctl/lit2/internal/config"
	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/git"
	"github.com/promptctl/lit2/internal/reason"
)

// Clock is the one source of time; the root reads it, never the core
// `[LAW:effects-at-boundaries]`.
type Clock interface{ Now() time.Time }

// FixedClock is a clock that reads At until a test moves it.
type FixedClock struct{ At time.Time }

// Now is At.
func (c *FixedClock) Now() time.Time { return c.At }

// TraceID correlates everything one invocation did; it is minted from
// entropy, one per invocation.
type TraceID [16]byte

func (t TraceID) String() string { return hex.EncodeToString(t[:]) }

// Invocation is what is known of an invocation before anything else is
// read: its trace, its release, LIT_AGENT as it read it, and Started, the
// clock's first reading, so the duration covers every stage of it.
type Invocation struct {
	Trace    TraceID
	Version  string
	LitAgent Variable
	Started  time.Time
}

// Variable is an environment variable as the process read it: Unset, or
// Set to its value, an empty one included, which is a different fact.
//
//sumtype:decl
type Variable interface{ variable() }

// Unset is a variable the environment does not hold.
type Unset struct{}

// Set is a variable the environment holds, and its value.
type Set struct{ Value string }

func (Unset) variable() {}
func (Set) variable()   {}

// AgentOf is the agent LIT_AGENT, v, labels a run with: none when it is
// unset, and what D7 reads from its value when it is set.
func AgentOf(v Variable) events.Agent {
	switch v := v.(type) {
	case Unset:
		return events.Unlabeled{}
	case Set:
		return events.AgentFrom(v.Value)
	}
	panic(fmt.Sprintf("command: %T is not a Variable", v))
}

// Ended is how an invocation ended: Recorded, its event made, or
// Unrecorded, with no event to make.
//
//sumtype:decl
type Ended interface{ ended() }

// Recorded is a run whose event was made: the event, and the exit status
// of its outcome, computed inside the recovery block that built it.
type Recorded struct {
	Event  Event
	Status int
}

// Unrecorded is a run that recorded no command event because a required read
// at the start or end failed (Cause). ErrorOutput holds any undelivered
// outcome report when no event could be recorded: its error line, when WriteError
// did not deliver it, and the stack of any panic that ended it; empty when it
// broke before it had an outcome.
type Unrecorded struct {
	ErrorOutput string
	Cause       Internal
}

func (Recorded) ended()   {}
func (Unrecorded) ended() {}

// Ending records how a run terminated in its event: Succeeded, or Failed,
// with its failure and the delivery status of its error line, which
// only a failure has.
//
//sumtype:decl
type Ending interface{ ending() }

// Succeeded is a run that completed without error.
type Succeeded struct{}

// Failed is a run that ended in Failure, and what WriteError did with its line.
type Failed struct {
	Failure reason.Failure
	Line    Delivery
}

func (Succeeded) ending() {}
func (Failed) ending()    {}

// Delivery records what WriteError did with a failure's error line: wrote it; failed
// it, and why; or panicked, with the panic and its stack.
//
//sumtype:decl
type Delivery interface{ delivery() }

// Delivered indicates WriteError wrote the error line.
type Delivered struct{}

// Refused indicates WriteError returned an error, and why.
type Refused struct{ Why error }

// ErrorWritePanicked indicates WriteError panicked.
type ErrorWritePanicked struct{ Cause Internal }

func (Delivered) delivery()          {}
func (Refused) delivery()            {}
func (ErrorWritePanicked) delivery() {}

// ConfigFacts is the version active a run read from its store's replay:
// its config-ref and what it stored. How many versions the log holds, and
// how many contend, are the replay's counts.
type ConfigFacts struct {
	Facts config.Facts
	// Ref is the config-ref in hex.
	Ref string
}

// Event is the command event: the invocation, the parsed command summary, how
// far it got in locating its checkout and, once read, the place it ended in,
// which records the store it opened, how long it took, what its store steps
// did, the version it ran under, every git process it ran, and how it
// ended. Config is nil when the run read no version, which the event
// records as an absent config block; Git is empty when no git ran.
type Event struct {
	Invocation
	Command  cli.Summary
	Place    LocationState
	Duration time.Duration
	Store    StoreFacts
	Config   *ConfigFacts
	Verbs    *VerbsFacts
	Policy   PolicyFacts
	Git      []git.Spawn
	Ending   Ending
}

// Outcome is the outcome the run's ending is.
func (e Event) Outcome() cli.Outcome {
	switch end := e.Ending.(type) {
	case Succeeded:
		return cli.Done{}
	case Failed:
		return cli.Failed{Failure: end.Failure}
	}
	panic(fmt.Sprintf("command: %T is not an Ending", e.Ending))
}

// Stages is one invocation as Record runs it, in this order, each stage
// handed what the one before it gave `[LAW:no-ambient-temporal-coupling]`:
// Begin, the initial reads an event requires; Parse, the parsed command summary
// and handler A; Locate, the checkout git finds; Identify, the checkout's place
// and identity; Answer, executing the handler at that
// place; End, the finalizer run on the handler's outcome;
// and WriteError, writing the outcome's error line to stderr
// it, before the event is written, so a slow or hung log cannot hold the
// line back.
type Stages[A any] struct {
	Begin      func() Invocation
	Parse      func() (cli.Summary, A)
	Locate     func() Located
	Identify   func(Located) Place
	Answer     func(A, Run) cli.Outcome
	End        func(Run, cli.Outcome) cli.Outcome
	WriteError func(line string) error
}

// Run is an invocation at its place, as Record hands it to Answer and End:
// when it started, where it is, and where it records what its steps did, each
// fact as soon as it is known, so a panic keeps the facts given before it.
// Only Record makes a Run that holds a run; its zero value holds none.
type Run struct{ r *run }

// run holds the state of an invocation across stages: the parsed command
// summary, how far it progressed in locating its checkout, and the facts its steps
// gave.
type run struct {
	started time.Time
	summary cli.Summary
	where   func() LocationState
	at      Place
	stored  StoreFacts
	policy  PolicyFacts
	config  *ConfigFacts
	did     *VerbsFacts
}

// Started is the clock's first reading, the run's now.
func (r Run) Started() time.Time { return r.r.started }

// Place is where the run is now.
func (r Run) Place() Place { return r.r.at }

// Move is the run moved to p: admin init's mint moves it, so the event
// records the place the run ended in.
func (r Run) Move(p Place) { r.r.at = p }

// Stored is the run's store steps, which each step fills in place.
func (r Run) Stored() *StoreFacts { return &r.r.stored }

// Policy is the run's policy facts, which each step fills in place.
func (r Run) Policy() *PolicyFacts { return &r.r.policy }

// Configured is the version active, once the replay has read it.
func (r Run) Configured(c ConfigFacts) { r.r.config = &c }

// RecordVerbs records the verb execution facts; the latest call wins.
func (r Run) RecordVerbs(v VerbsFacts) { r.r.did = &v }

// LocationState records how far a run progressed in locating its checkout:
// LocationUnread; a Located, the checkout found but its identity unread; or
// the Place it read. A run's stages after Identify see only a Place, and
// only an event holds a LocationState `[LAW:types-are-the-program]`.
//
//sumtype:decl
type LocationState interface{ isLocationState() }

// LocationUnread indicates a run that panicked before git located the checkout
// is.
type LocationUnread struct{}

// Place is where an invocation ran.
//
//sumtype:decl
type Place interface {
	LocationState
	place()
}

// InCheckout is an invocation inside a git checkout, with its identity.
type InCheckout struct {
	Checkout git.Checkout
	Identity Identity
}

// NoCheckout is an invocation whose walk reached / with no .git.
type NoCheckout struct{ Dir string }

// Unlocatable is an invocation whose walk itself failed, which is not the
// same fact as finding no checkout.
type Unlocatable struct {
	Dir string
	Err error
}

func (InCheckout) place()  {}
func (NoCheckout) place()  {}
func (Unlocatable) place() {}

// Located is what git found where an invocation runs, before its identity
// is read: a checkout, none, or a search that failed.
//
//sumtype:decl
type Located interface {
	LocationState
	located()
}

// AtCheckout is a checkout git found.
type AtCheckout struct{ Checkout git.Checkout }

func (AtCheckout) located()  {}
func (NoCheckout) located()  {}
func (Unlocatable) located() {}

func (LocationUnread) isLocationState() {}
func (InCheckout) isLocationState()     {}
func (AtCheckout) isLocationState()     {}
func (NoCheckout) isLocationState()     {}
func (Unlocatable) isLocationState()    {}

// Internal represents an internal lit2 failure: an unclassified error, a panic,
// or an unimplemented command row. Outside this package it is constructed via
// NewInternalError.
type Internal struct {
	err   error
	stack []byte
}

// NewInternalError wraps err as an internal lit2 failure.
func NewInternalError(err error) Internal { return Internal{err: err} }

// Panicked is lit2 failing with a panic's value, recovered where stack was
// taken. A value that is an error stays in the chain, so errors.As finds
// it.
func Panicked(value any, stack []byte) Internal {
	if err, isErr := value.(error); isErr {
		return Internal{err: fmt.Errorf("panic: %w", err), stack: stack}
	}
	return Internal{err: fmt.Errorf("panic: %v", value), stack: stack}
}

func (i Internal) Error() string { return i.err.Error() }

func (i Internal) Unwrap() error { return i.err }

// Stack is the panic's stack, empty otherwise.
func (i Internal) Stack() []byte { return i.stack }

// Class is internal.
func (Internal) Class() reason.Class { return reason.ClassInternal }

// Reason is internal.
func (Internal) Reason() string { return "internal" }

// Record runs one invocation's stages, in order, and returns how it ended,
// on every path it takes. Each stage is caught, by Caught, and its panic
// means what its place in the run makes it `[LAW:nothing-unseen]`:
//   - a panic in Answer is its outcome, an Internal, which End runs over
//     as for any other outcome, so a run that crashed still records the durability of
//     what it wrote and the temps it left;
//   - a panic from Parse through Identify, or in End, or while formatting the
//     outcome's error line and status, is the run's outcome, an Internal,
//     recorded with the facts given before it;
//   - a panic in WriteError is recorded as an undelivered error line on the event;
//   - a panic in Begin, or in the end's reads, the clock again for the
//     duration and the git processes the run spawned, leaves no event to
//     make: the run is Unrecorded, carrying whatever WriteError did not deliver, the line it
//     did not deliver and the stack of a panic that ended the outcome.
func Record[A any](c Clock, spawns func() []git.Spawn, s Stages[A]) Ended {
	return Caught(func() Ended {
		inv := s.Begin()
		r := &run{started: inv.Started, summary: cli.Unparsed(), where: func() LocationState { return LocationUnread{} }}
		end := Caught(func() reportedOutcome { return formatOutcome(through(r, s)) }, func(broke Internal) reportedOutcome { return formatOutcome(failedFor(broke)) })
		// write error output before reading the end timestamp so duration includes it
		ended := ending(end, s.WriteError)
		return Caught(func() Ended {
			e := Event{Invocation: inv, Command: r.summary, Place: r.where(), Duration: c.Now().Sub(inv.Started), Store: r.stored, Config: r.config, Verbs: r.did, Policy: r.policy, Git: spawns(), Ending: ended}
			return Recorded{Event: e, Status: end.status}
		}, func(broke Internal) Ended {
			return Unrecorded{ErrorOutput: undeliveredError(end, ended) + string(stackOf(end.outcome)), Cause: broke}
		})
	}, func(broke Internal) Ended { return Unrecorded{Cause: broke} })
}

// through executes s's stages from Parse onward, recording each into r: the
// command summary; what git found; then the place stored for the event
// it, so a place Answer moves is the place recorded; then End, over the
// answer's outcome, whatever it was.
func through[A any](r *run, s Stages[A]) cli.Outcome {
	summary, answer := s.Parse()
	r.summary = summary
	l := s.Locate()
	r.where = func() LocationState { return l }
	r.at = s.Identify(l)
	r.where = func() LocationState { return r.at }
	at := Run{r: r}
	return s.End(at, Caught(func() cli.Outcome { return s.Answer(answer, at) }, failedFor))
}

// ending builds the Ending for end, passing any failure line to
// writeError and recording its delivery result.
func ending(end reportedOutcome, writeError func(string) error) Ending {
	switch o := end.outcome.(type) {
	case cli.Done:
		return Succeeded{}
	case cli.Failed:
		return Failed{Failure: o.Failure, Line: Caught(func() Delivery {
			if err := writeError(end.line); err != nil {
				return Refused{Why: err}
			}
			return Delivered{}
		}, func(broke Internal) Delivery { return ErrorWritePanicked{Cause: broke} })}
	}
	panic(fmt.Sprintf("command: %T is not an Outcome", end.outcome))
}

// undeliveredError returns end's error line when WriteError failed to deliver it.
func undeliveredError(end reportedOutcome, ended Ending) string {
	switch e := ended.(type) {
	case Succeeded:
		return ""
	case Failed:
		switch e.Line.(type) {
		case Delivered:
			return ""
		case Refused, ErrorWritePanicked:
			return end.line
		}
		panic(fmt.Sprintf("command: %T is not a Delivery", e.Line))
	}
	panic(fmt.Sprintf("command: %T is not an Ending", ended))
}

// failedFor is the outcome of a run that broke.
func failedFor(broke Internal) cli.Outcome { return cli.Failed{Failure: broke} }

// reportedOutcome pairs an outcome with its formatted error line and exit status.
type reportedOutcome struct {
	outcome cli.Outcome
	line    string
	status  int
}

// formatOutcome computes o's error line and exit status. An Internal's fields are total: its
// class, reason and message are fixed when it is made, the panic's value
// formatted by fmt, which catches a panicking Error or String.
func formatOutcome(o cli.Outcome) reportedOutcome {
	return reportedOutcome{outcome: o, line: cli.Report(o), status: cli.ExitCode(o)}
}

// stackOf is the stack of the panic that ended o, when one did: an
// Internal joined with another failure keeps its stack.
func stackOf(o cli.Outcome) []byte {
	var in Internal
	if f, failed := o.(cli.Failed); failed && errors.As(f.Failure, &in) {
		return in.Stack()
	}
	return nil
}

// Caught is f's value, or, when f panics, broke's of the Internal of that
// panic, with its value and stack: the one place lit2 catches a panic, the
// caller mapping the panic into its domain value `[LAW:single-enforcer]`.
func Caught[T any](f func() T, broke func(Internal) T) (v T) {
	defer func() {
		if r := recover(); r != nil {
			v = broke(Panicked(r, debug.Stack()))
		}
	}()
	return f()
}
