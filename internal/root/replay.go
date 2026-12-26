package root

import (
	"fmt"

	"github.com/promptctl/lit2/internal/cli"
	"github.com/promptctl/lit2/internal/command"
	"github.com/promptctl/lit2/internal/commandname"
	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/git"
	"github.com/promptctl/lit2/internal/reason"
	"github.com/promptctl/lit2/internal/replay"
	"github.com/promptctl/lit2/internal/store"
)

// replayEnv constructs the replay environment every invocation runs with:
// the built-in event kinds, signature verification suites, and worker count.
func replayEnv(workers int) replay.Env {
	env, err := replay.NewEnv(replay.NewRegistry(replay.BuiltinKinds()...), events.NewSuites(events.Ed25519()), workers)
	if err != nil {
		// [LAW:no-silent-failure] GOMAXPROCS and the in-memory fake's count are at
		// least one; another is a build fault, refused before any step runs
		panic(fmt.Sprintf("root: %v", err))
	}
	return env
}

// opened is a run whose store opened and replayed, §5 steps 1 and 3: the
// writer and its store, the initial enrollment, and the state.
type opened struct {
	body
	writer
	enrollment replay.InitialEnrollment
	replayed   replay.Result
}

// open replays the run's store, or fails when the environment has no store
// or no initial enrollment has initialized it: only admin init reads such a store.
func (r body) open() (opened, error) {
	op, err := r.openWithEnrollment()
	if err != nil {
		return opened{}, err
	}
	if err := policyUnavailable(op.replayed.State.Policy(), op.checkout); err != nil {
		return opened{}, err
	}
	return op, nil
}

// openWithEnrollment replays the store r's place opens, seeded with the initial enrollment
// its clone pinned, or fails as an environment that has none: the one way
// a body opens a store, admin init's after its mint included, so the store
// opened is always the place's `[LAW:one-source-of-truth]`.
func (r body) openWithEnrollment() (opened, error) {
	switch o := command.OpeningAt(r.run.Place()).(type) {
	case command.Opens:
		return r.openAs(r.p.writerOf(o))
	case command.NoStore:
		return opened{}, storeFailure{err: o.Why}
	}
	panic(fmt.Sprintf("root: %T is not an Opening", command.OpeningAt(r.run.Place())))
}

// openAs replays w's store, seeded with the initial enrollment its clone pinned.
func (r body) openAs(w writer) (opened, error) {
	enrollment, err := pinned(r.p.Pin(w.checkout))
	if err != nil {
		return opened{}, err
	}
	replayed, err := runReplay(r.p.Replay, enrollment, w.store, r.run.Stored())
	if err != nil {
		return opened{}, storeFailure{err: err}
	}
	r.run.Policy().InitialEnrollment, r.run.Policy().Under = enrollment, replayed.State.Policy()
	return opened{body: r, writer: w, enrollment: enrollment, replayed: replayed}, nil
}

// stored runs do on the run's store, opened and replayed.
func (r body) stored(do func(opened) cli.Outcome) cli.Outcome {
	o, err := r.open()
	if err != nil {
		return failed(err)
	}
	return do(o)
}

// runReplay reads every head and every stream from 0, and replays what it read;
// each step's result lands on stored as it returns, so a failing step
// leaves the steps before it on the event.
func runReplay(env replay.Env, enrollment replay.InitialEnrollment, s *store.Store, stored *command.StoreFacts) (replay.Result, error) {
	heads, read, err := s.ReadAll()
	if err != nil {
		return replay.Result{}, err
	}
	stored.Heads = append(stored.Heads, heads)
	stored.Reads = append(stored.Reads, read...)
	replayed := replay.Replay(env, enrollment, read)
	stored.Replays = append(stored.Replays, replayed.Facts)
	return replayed, nil
}

// mint signs drafts as one frame of events after the replayed state,
// written under the version ref names.
func (o opened) mint(drafts []events.Draft, ref git.ObjectID) (events.Minted, error) {
	ctx := events.Context{Writer: o.id.Checkout, Agent: command.AgentOf(o.p.LitAgent), ConfigRef: ref, Policy: o.replayed.State.Cites(),
		Frontier: o.replayed.State.Frontier(), Known: o.replayed.State.Known(), Now: o.now()}
	m, err := events.Mint(ctx, events.NewDrafts(drafts[0], drafts[1:]...), o.id.Key.Signer(), o.p.Entropy)
	if err != nil {
		return events.Minted{}, command.NewInternalError(fmt.Errorf("minting: %w", err))
	}
	return m, nil
}

// append writes m's frame to the store, recorded by w. Only a frame that
// never landed fails it: one that landed and whose sync failed is written,
// which every later read sees, so the caller goes on and reports what it
// wrote, and w then ends the run notDurable.
func (o opened) append(m events.Minted) error {
	return o.writes().appended(o.store.Append(m.Batch))
}

// storeFailure is a verb that has no store to read, or whose store failed
// a step: the environment's, never lit2's.
type storeFailure struct{ err error }

func (f storeFailure) Error() string     { return "the store: " + f.err.Error() }
func (storeFailure) Class() reason.Class { return reason.ClassEnvironment }
func (storeFailure) Reason() string      { return "store" }

// unenrolled is a store whose clone names no initial enrollment: no verb reads it
// until admin init initializes or adopts one, the environment's step to take.
type unenrolled struct{}

func (unenrolled) Error() string {
	return fmt.Sprintf("this clone has no initial enrollment pinned, so no policy is active: run lit2 %s to initialize the store or join the one in %s", commandname.Init(), initialEnrollmentPath())
}
func (unenrolled) Class() reason.Class { return reason.ClassEnvironment }
func (unenrolled) Reason() string      { return "policy" }
