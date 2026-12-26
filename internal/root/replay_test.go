package root

import (
	"math/rand/v2"
	"testing"

	"github.com/promptctl/lit2/internal/cli"
	"github.com/promptctl/lit2/internal/command"
	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/files/filestest"
	"github.com/promptctl/lit2/internal/git"
	"github.com/promptctl/lit2/internal/reason"
	"github.com/promptctl/lit2/internal/replay"
	"github.com/promptctl/lit2/internal/store"
	"github.com/promptctl/lit2/internal/store/storetest"
)

// three appends three item creates, drawn from seed, to the h's store as
// its own writer, at the frontier of what the store holds.
func three(t *testing.T, h Harness, seed byte) {
	t.Helper()
	config, err := git.ParseObjectID(git.SHA1, "2e65efe2a145dda7ee51d1741299f848e5bf752e")
	if err != nil {
		t.Fatal(err)
	}
	level, err := events.ParseLevel(1)
	if err != nil {
		t.Fatal(err)
	}
	create := events.CreateItem{Payload: events.ItemCreate{Place: events.AtLevel{Level: level}}}
	enrollment, err := pinned(h.Process.Pin(git.Checkout{}))
	if err != nil {
		t.Fatal(err)
	}
	stored, err := runReplay(h.Process.Replay, enrollment, h.Store(), &command.StoreFacts{})
	if err != nil {
		t.Fatal(err)
	}
	m, err := events.Mint(events.Context{Writer: harnessID, Agent: events.Unlabeled{}, ConfigRef: config, Policy: stored.State.Cites(),
		Frontier: stored.State.Frontier(), Known: stored.State.Known(), Now: h.Process.Clock.Now()},
		events.NewDrafts(create, create, create), harnessKey().Signer(), rand.NewChaCha8([32]byte{seed}))
	if err != nil {
		t.Fatal(err)
	}
	storetest.AppendAll(t, h.Store(), m.Batch)
}

// replayed is the one replay e records.
func replayFacts(t *testing.T, e command.Event) replay.ReplayFacts {
	t.Helper()
	if len(e.Store.Replays) != 1 {
		t.Fatalf("the invocation recorded %d replays; want 1", len(e.Store.Replays))
	}
	return e.Store.Replays[0]
}

// TestEveryOpenReplaysEveryRecord: each open reads and checks every record,
// the enrollment and version one's apply among them.
func TestEveryOpenReplaysEveryRecord(t *testing.T) {
	h := NewHarness()
	three(t, h, 1)
	_, first := run(t, h, "get", "lit-abc/title")
	if f := replayFacts(t, first); f.Records != 5 || f.Checked != 5 || f.Counts.Items != 3 || f.Counts.Versions != 1 {
		t.Errorf("the first open replays %+v; want the 5 records, each checked", f)
	}
	h.Commands.Events = nil
	_, second := run(t, h, "get", "lit-abc/title")
	if g := replayFacts(t, second); g.Records != 5 || g.Checked != 5 || g.Counts.Items != 3 {
		t.Errorf("the second open replays %+v; want the same 5 records read and checked again", g)
	}
	three(t, h, 2)
	h.Commands.Events = nil
	_, third := run(t, h, "get", "lit-abc/title")
	if g := replayFacts(t, third); g.Records != 8 || g.Checked != 8 || g.Counts.Items != 6 {
		t.Errorf("the open after a write replays %+v; want all 8 records", g)
	}
}

func TestATornSpanIsSkippedAndCounted(t *testing.T) {
	logs := filestest.Memory()
	h := freshHarnessOver(logs)
	if status := Run(h.Process, []string{"admin", "init"}); status != 0 {
		t.Fatalf("admin init exited %d: %s", status, h.Err)
	}
	h.Commands.Events = nil
	three(t, h, 1)
	// a write that died part way, then one that finished after it
	filestest.Append(t, logs, store.LogName(harnessID), []byte("half a frame"))
	three(t, h, 2)
	_, e := run(t, h, "get", "lit-abc/title")
	if f := replayFacts(t, e); f.Records != 8 || f.Torn != 1 || f.Counts.Items != 6 {
		t.Errorf("an open over a torn span replays %+v; want the enrollment, version one, the 6 creates and one torn span", f)
	}
	// the body ran: only it records a verbs block
	if failed, ok := e.Outcome().(cli.Failed); ok && failed.Failure.Reason() == "store" || e.Verbs == nil {
		t.Errorf("a verb over a torn span ends %#v with verbs %v; want its body's outcome", e.Outcome(), e.Verbs)
	}
}

// Bytes after the last frame that no more bytes can make one are torn in
// the replay as in the read block; a frame's first bytes after them are in
// flight, in neither count.
func TestTornBytesAtTheTailAreCountedAndAnAppendInFlightIsNot(t *testing.T) {
	logs := filestest.Memory()
	h := freshHarnessOver(logs)
	if status := Run(h.Process, []string{"admin", "init"}); status != 0 {
		t.Fatalf("admin init exited %d: %s", status, h.Err)
	}
	h.Commands.Events = nil
	three(t, h, 1)
	filestest.Append(t, logs, store.LogName(harnessID), []byte("no frame here"))
	landing := store.Encode(must(store.NewBatch(store.Record("landing"))))
	filestest.Append(t, logs, store.LogName(harnessID), landing[:6])
	_, e := run(t, h, "get", "lit-abc/title")
	torn, inFlight := 0, uint64(0)
	for _, r := range e.Store.Reads {
		torn += len(r.Scan.Torn)
		inFlight += r.Scan.InFlight().Len()
	}
	if f := replayFacts(t, e); f.Torn != 1 || f.Records != 5 || torn != 1 || inFlight != 6 {
		t.Errorf("an open over torn bytes and an append in flight at the tail replays %d torn of %d records, reads %d torn and %d in flight; want 1 torn of 5, and 6 bytes in flight", f.Torn, f.Records, torn, inFlight)
	}
}

func TestAVerbWithNoStoreFailsAsTheEnvironments(t *testing.T) {
	_, e := run(t, outside(NewHarness()), "get", "lit-abc/title")
	failed, ok := e.Outcome().(cli.Failed)
	if !ok || failed.Failure.Reason() != "store" || failed.Failure.Class() != reason.ClassEnvironment || len(e.Store.Replays) != 0 {
		t.Errorf("a verb with no store ends %#v with replays %v; want it failed as the store's, no replay", e.Outcome(), e.Store.Replays)
	}
}

// The h's entropy is seeded, so a h mints the same ids on every run
// and a scenario that names an id it minted reads the same id each time
// (D6). Nothing in the binary mints yet; this is the reader the minting
// verbs will draw from.
func TestDeterministicIDMintingAcrossHarnesses(t *testing.T) {
	config, err := git.ParseObjectID(git.SHA1, "2e65efe2a145dda7ee51d1741299f848e5bf752e")
	if err != nil {
		t.Fatal(err)
	}
	level, err := events.ParseLevel(2)
	if err != nil {
		t.Fatal(err)
	}
	create := events.CreateItem{Payload: events.ItemCreate{Place: events.AtLevel{Level: level}}}
	minted := func() []events.ItemID {
		h := NewHarness()
		m, err := events.Mint(events.Context{Writer: harnessID, Agent: events.Unlabeled{}, ConfigRef: config, Policy: 1, Now: h.Process.Clock.Now()},
			events.NewDrafts(create, create), harnessKey().Signer(), h.Process.Entropy)
		if err != nil {
			t.Fatal(err)
		}
		var ids []events.ItemID
		for _, e := range m.Events {
			ids = append(ids, e.Header().Target().(events.NewItem).ID)
		}
		return ids
	}
	first, again := minted(), minted()
	if first[0] != again[0] || first[1] != again[1] || first[0] == first[1] {
		t.Errorf("two harnesses minted %v and %v; want the same two distinct ids", first, again)
	}
}
