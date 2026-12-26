package replay_test

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/replay"
	"github.com/promptctl/lit2/internal/store"
)

// history is a generated history of three writers, each minting against
// the streams as it last read them, so their frontiers run concurrently.
type history struct {
	w    *world
	r    *rand.Rand
	read map[store.CheckoutID]map[store.Ref]int
}

var writers = []writer{a, a2, b}

func generate(t *testing.T, seed uint64, ops int) *world {
	h := history{w: newWorld(t), r: rand.New(rand.NewPCG(seed, 1)), read: map[store.CheckoutID]map[store.Ref]int{}}
	for range ops {
		h.op(writers[h.r.IntN(len(writers))])
	}
	return h.w
}

// seen is what wr last read, its own stream always whole.
func (h *history) seen(wr writer) replay.State {
	upto := map[store.Ref]int{}
	for _, ref := range h.w.order {
		upto[ref] = h.read[wr.checkout][ref]
	}
	delete(upto, wr.ref())
	return h.w.view(upto)
}

func (h *history) op(wr writer) {
	if h.r.IntN(3) == 0 {
		// wr reads every stream as it stands
		h.read[wr.checkout] = map[store.Ref]int{}
		for _, ref := range h.w.order {
			h.read[wr.checkout][ref] = h.w.head(ref)
		}
	}
	seen := h.seen(wr)
	items := seen.Items()
	if len(items) == 0 {
		h.w.mint(wr, seen, create(events.AtLevel{Level: level(1 + h.r.IntN(3))}))
		return
	}
	it := items[h.r.IntN(len(items))]
	switch h.r.IntN(13) {
	case 0:
		h.w.mint(wr, seen, create(events.AtLevel{Level: level(1 + h.r.IntN(3))}))
	case 1:
		h.w.mint(wr, seen, createUnder(it.ID))
	case 2:
		h.w.mint(wr, seen, events.Action{Target: events.Item{ID: it.ID}, Payload: events.FieldSet{Field: title, Value: envelopedText(h.pick("one", "two")), Replaces: h.replaces(textStamps(it.Facts.Text(title)))}})
	case 3:
		h.w.mint(wr, seen, events.Action{Target: events.Item{ID: it.ID}, Payload: events.FieldSet{Field: priority, Value: plain(h.pick("high", "low", "medium")), Replaces: h.replaces(plainStamps(it.Facts.Plain(priority)))}})
	case 4:
		h.w.mint(wr, seen, addLabel(it.ID, name(h.pick("red", "blue"))))
	case 5:
		l := name(h.pick("red", "blue"))
		var observed []events.EventID
		for _, m := range it.Facts.Members(labels) {
			if m.Name == l {
				observed = stampIDs(m.Added)
			}
		}
		h.w.mint(wr, seen, events.Action{Target: events.Item{ID: it.ID}, Payload: events.MemberRm{Field: labels, Member: l, Observed: observed}})
	case 6:
		h.w.mint(wr, seen, comment(it.ID, h.pick("yes", "no")))
	case 7:
		h.w.mint(wr, seen, events.Action{Target: events.Item{ID: it.ID}, Payload: events.Transition{From: name("backlog"), To: name(h.pick("plan", "done")), Replaces: it.Facts.Live(replay.Status)}})
	case 8:
		h.w.mint(writer{checkout: wr.checkout, signer: forger{wr.signer}}, seen, set(it.ID, title, envelopedText("forged")))
	case 9:
		h.w.mint(wr, seen, events.Action{Target: events.Item{ID: it.ID}, Payload: unknown{}})
	case 10:
		// a record a second stream carries too
		from := h.w.order[h.r.IntN(len(h.w.order))]
		batches := h.w.streams[from].batches
		h.w.append(wr.ref(), batches[h.r.IntN(len(batches))])
	case 11:
		// two facts in one command, one a plain value on the text field
		h.w.mint(wr, seen, set(it.ID, priority, plain("high")), set(it.ID, title, plain("short")))
	case 12:
		// an apply over what wr saw active, half the time, or over nothing
		var live []events.EventID
		if in, ok := seen.Workspace().(replay.ActiveVersion); ok {
			live = in.Live
		}
		h.w.mint(wr, seen, apply(h.pick("prefix = \"one\"", "prefix = \"two\""), h.replaces(live)...))
	}
}

func (h *history) pick(ss ...string) string { return ss[h.r.IntN(len(ss))] }

// replaces returns every candidate wr saw, half the time, and none otherwise.
func (h *history) replaces(ids []events.EventID) []events.EventID {
	if h.r.IntN(2) == 0 {
		return nil
	}
	return ids
}

func textStamps(f replay.TextField) []events.EventID {
	switch f := f.(type) {
	case replay.Unset:
	case replay.Agreed:
		return stampIDs(f.By)
	case replay.Conflicted:
		var ids []events.EventID
		for _, c := range f.Candidates {
			ids = append(ids, stampIDs(c.By)...)
		}
		return ids
	}
	return nil
}

func plainStamps(f replay.PlainField) []events.EventID {
	switch f := f.(type) {
	case replay.Unset:
	case replay.Settled:
		ids := []events.EventID{f.By.Event}
		for _, c := range f.Overruled {
			ids = append(ids, stampIDs(c.By)...)
		}
		return ids
	}
	return nil
}

func stampIDs(ss []replay.Stamp) []events.EventID {
	var ids []events.EventID
	for _, s := range ss {
		ids = append(ids, s.Event)
	}
	return ids
}

func TestEveryReplayOfOneHistoryAgrees(t *testing.T) {
	// reached counts the cases the histories reach, so the property cannot
	// pass by generating only easy ones
	var reached struct{ duplicates, rejected, unapplied, conflicts, overruled, mixed int }
	for seed := range uint64(40) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			w := generate(t, seed, 30)
			want := w.replay()
			reached.duplicates += want.Facts.Duplicates
			reached.rejected += len(want.State.Integrity().Rejected)
			reached.unapplied += len(want.State.Integrity().Unapplied)
			reached.conflicts += want.Facts.Counts.TextConflicts
			reached.overruled += want.Facts.Counts.Overruled
			reached.mixed += want.Facts.Counts.MixedForms
			r := rand.New(rand.NewPCG(seed, 2))
			for range 4 {
				// every stream arrives in two pieces, split anywhere, the
				// pieces of all streams in any order
				var scans []store.Scanned
				for _, ref := range w.order {
					at := r.IntN(w.head(ref) + 1)
					scans = append(scans, w.span(ref, 0, at), w.span(ref, at, w.head(ref)))
				}
				r.Shuffle(len(scans), func(i, j int) { scans[i], scans[j] = scans[j], scans[i] })
				if got := replay.Replay(env, w.enrollment, scans).State; !got.Equal(want.State) {
					t.Errorf("a replay in another arrival order disagrees")
				}
			}
		})
	}
	if reached.duplicates == 0 || reached.rejected == 0 || reached.unapplied == 0 || reached.conflicts == 0 || reached.overruled == 0 || reached.mixed == 0 {
		t.Errorf("the histories reached %+v; every case should occur", reached)
	}
}
