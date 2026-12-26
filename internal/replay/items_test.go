package replay_test

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/replay"
)

func TestParentlessLeafIsPlacedInLevelOneDefaultParent(t *testing.T) {
	w := newWorld(t)
	leaf := idOf(w.mint(a, w.base, create(events.AtLevel{Level: level(1)}))[0])
	s := w.state()
	it := found(t, s, leaf)
	created, ok := it.Origin.(replay.Created)
	if !ok || created.In != (replay.DefaultParent{Holds: level(1)}) || it.Level != (replay.Leveled{Level: level(1)}) {
		t.Errorf("a parentless leaf is %#v; want created in DefaultParent{1}, Leveled{1}, live", it)
	}
	if kids := s.Children(replay.DefaultParent{Holds: level(1)}); len(kids) != 1 || kids[0] != leaf {
		t.Errorf("DefaultParent{1} holds %v; want the leaf", kids)
	}
	if len(s.Items()) != 1 || len(s.Advisories()) != 0 {
		t.Errorf("one leaf replays to %d items and advisories %v", len(s.Items()), s.Advisories())
	}
}

func TestAChildIsOneLevelBelowItsParentAndUnderIt(t *testing.T) {
	w := newWorld(t)
	epic := idOf(w.mint(a, w.base, create(events.AtLevel{Level: level(3)}))[0])
	child := idOf(w.mint(a, w.state(), createUnder(epic))[0])
	second := idOf(w.mint(b, w.state(), createUnder(epic))[0])
	s := w.state()
	it := found(t, s, child)
	if it.Level != (replay.Leveled{Level: level(2)}) || it.Origin.(replay.Created).In != (replay.Under{Parent: epic}) {
		t.Errorf("a child of a level-3 item is %#v; want Leveled{2} under it", it)
	}
	if kids := s.Children(replay.Under{Parent: epic}); len(kids) != 2 || kids[0] != child || kids[1] != second {
		t.Errorf("the epic's children are %v; want %s then %s, in creation order", kids, child, second)
	}
}

func TestEachPlacedLeafIsALaneInTheOrderOfItsCreate(t *testing.T) {
	w := newWorld(t)
	epic := idOf(w.mint(a, w.base, create(events.AtLevel{Level: level(2)}))[0])
	first := idOf(w.mint(a, w.state(), createUnder(epic))[0])
	second := idOf(w.mint(b, w.state(), create(events.AtLevel{Level: level(1)}))[0])
	idOf(w.mint(a, w.state(), createUnder(second))[0]) // under a leaf: placed nowhere
	var got [][]events.ItemID
	for _, l := range w.state().Lanes() {
		got = append(got, l.Members)
	}
	if want := [][]events.ItemID{{first}, {second}}; !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("the lanes are %v; want %v: one per placed leaf, a later create ranked last, the node and the leaf's child in none", got, want)
	}
}

func TestAChildOfALeafIsUnderLeaf(t *testing.T) {
	w := newWorld(t)
	leaf := idOf(w.mint(a, w.base, create(events.AtLevel{Level: level(1)}))[0])
	child := idOf(w.mint(a, w.state(), createUnder(leaf))[0])
	grandchild := idOf(w.mint(a, w.state(), createUnder(child))[0])
	s := w.state()
	for _, id := range []events.ItemID{child, grandchild} {
		if got := found(t, s, id).Level; got != (replay.UnderLeaf{Leaf: leaf}) {
			t.Errorf("%s under a leaf is %#v; want UnderLeaf{%s}", id, got, leaf)
		}
		if !advised(s, replay.OnItem{ID: id}, replay.UnderLeaf{Leaf: leaf}) {
			t.Errorf("%s under a leaf raises no advisory: %v", id, s.Advisories())
		}
	}
}

func TestAChildOfANeverCreatedIDIsOrphaned(t *testing.T) {
	w := newWorld(t)
	ghost := ghost("z")
	child := idOf(w.mint(a, w.base, createUnder(ghost))[0])
	s := w.state()
	if got := found(t, s, child).Level; got != (replay.Orphaned{Missing: ghost}) {
		t.Errorf("a child of a never-created id is %#v; want Orphaned{%s}", got, ghost)
	}
	if !advised(s, replay.OnItem{ID: child}, replay.Orphaned{Missing: ghost}) {
		t.Errorf("the orphan raises no advisory: %v", s.Advisories())
	}
	if _, ok := s.Item(ghost).(replay.NotFound); !ok {
		t.Errorf("the missing parent is %#v; want NotFound", s.Item(ghost))
	}
	if !s.Known().Holds(ghost) {
		t.Errorf("the orphan's missing parent %s is not Known", ghost)
	}
}

func TestACreateIsAboutWhatItCreatesAndNothingElse(t *testing.T) {
	w := newWorld(t)
	epic := w.mint(a, w.base, create(events.AtLevel{Level: level(3)}))[0]
	recreated := w.mint(a, w.state(), events.Action{Target: events.Item{ID: idOf(epic)}, Payload: events.ItemCreate{Place: events.AtLevel{Level: level(1)}}})[0]
	written := w.mint(a, w.state(), events.Action{Target: events.NewItem{ID: ghost("w"), Width: 3}, Payload: events.FieldSet{Field: title, Value: envelopedText("t")}})[0]
	s := w.state()
	un := s.Integrity().Unapplied
	if len(un) != 2 {
		t.Fatalf("unapplied %#v; want the create about an item and the write about a create", un)
	}
	for i, e := range []events.Event{recreated, written} {
		if _, ok := un[i].Why.(replay.Misaddressed); !ok || un[i].Stamp.Event != e.ID() || un[i].Target != e.Header().Target() {
			t.Errorf("unapplied %d is %#v; want %s Misaddressed", i, un[i], e.ID())
		}
	}
	if _, ok := found(t, s, idOf(epic)).Origin.(replay.Created); !ok {
		t.Errorf("a create about an existing item collided with it")
	}
}

func TestACreateReplayedIntoAnotherLogKeepsItsIDAndSegment(t *testing.T) {
	src := newWorld(t)
	original := src.mint(a, src.base, create(events.AtLevel{Level: level(2)}))[0]
	made := original.Header().Target().(events.NewItem)
	// another store, another writer, a later position: the create replayed
	dst := newWorld(t)
	dst.entropy = rand.NewChaCha8([32]byte{'d', 's', 't'})
	dst.mint(b, dst.base, create(events.AtLevel{Level: level(1)}), create(events.AtLevel{Level: level(1)}))
	replayed := dst.mint(b, dst.state(), events.Action{Target: made, Payload: original.Body().(events.Readable).Payload})[0]
	if replayed.ID() == original.ID() || replayed.Header().Position() == original.Header().Position() {
		t.Fatal("the replay is the original event; the test replays nothing")
	}
	created, ok := found(t, dst.state(), made.ID).Origin.(replay.Created)
	if !ok || created.Segment != made.Segment() || created.In != (replay.DefaultParent{Holds: level(2)}) {
		t.Errorf("the replayed create replays to %#v; want id %s, segment %s, at level 2", created, made.ID, made.Segment())
	}
}

func TestAnItemRendersUnderItsParentsSegments(t *testing.T) {
	w := newWorld(t)
	epic := w.mint(a, w.base, create(events.AtLevel{Level: level(3)}))[0]
	child := w.mint(a, w.state(), createUnder(idOf(epic)))[0]
	orphan := w.mint(a, w.state(), createUnder(ghost("z")))[0]
	s := w.state()
	seg := func(e events.Event) events.Segment { return e.Header().Target().(events.NewItem).Segment() }
	for _, c := range []struct {
		name string
		id   events.ItemID
		want []events.Segment
	}{
		{"a top-level item", idOf(epic), []events.Segment{seg(epic)}},
		{"a child", idOf(child), []events.Segment{seg(epic), seg(child)}},
		{"an orphan", idOf(orphan), []events.Segment{seg(orphan)}},
		{"an id nothing created", ghost("z"), nil},
	} {
		if got := s.Path(c.id); !slices.Equal(got, c.want) {
			t.Errorf("%s renders by %v; want %v", c.name, got, c.want)
		}
	}
}

func TestAParentCreatedAfterItsChildIsNoLinkAndTheWalkEnds(t *testing.T) {
	w := newWorld(t)
	p := ghost("p")
	child := w.mint(a, w.base, createUnder(p))[0]
	// a forged create of p, under its own child, sorting after the child's
	w.mint(a, w.state(), events.Action{Target: events.NewItem{ID: p, Width: 3}, Payload: events.ItemCreate{Place: events.BelowParent{Parent: idOf(child)}}})
	s := w.state()
	for _, id := range []events.ItemID{idOf(child), p} {
		if got := found(t, s, id).Level; got != (replay.Orphaned{Missing: p}) {
			t.Errorf("%s in a forged cycle is %#v; want Orphaned{%s}", id, got, p)
		}
		if got := s.Path(id); len(got) == 0 {
			t.Errorf("%s in a forged cycle renders by no segments", id)
		}
	}
	// p is under child, whose create sorts first, as p's path renders it;
	// child's link to p sorts after, so the walk down from child ends at p
	if got := s.Children(replay.Under{Parent: idOf(child)}); !slices.Equal(got, []events.ItemID{p}) {
		t.Errorf("child's children are %v; want p", got)
	}
	if got := s.Children(replay.Under{Parent: p}); len(got) != 0 {
		t.Errorf("p's children are %v; want none, the forged back-link unfollowed", got)
	}
	// Container reads a link as Children does, so a walk up from either
	// ends: child's link to p is no link, and p is under child
	if got := s.Container(idOf(child)); got != nil {
		t.Errorf("child's container is %#v; want none, its link to p forged", got)
	}
	if got := s.Container(p); got != (replay.Under{Parent: idOf(child)}) {
		t.Errorf("p's container is %#v; want under child", got)
	}
	if got := s.Container(ghost("z")); got != nil {
		t.Errorf("an id nothing created is in %#v; want none", got)
	}
}

func TestTwoCreatesOfOneIDCollideAndTheFirstPlacesIt(t *testing.T) {
	w := newWorld(t)
	first := w.mint(a, w.base, create(events.AtLevel{Level: level(2)}))[0]
	id := idOf(first)
	// B never replayed A's create, and names the same id at its own level
	again := w.mint(b, w.base, events.Action{Target: events.NewItem{ID: id, Width: 3}, Payload: events.ItemCreate{Place: events.AtLevel{Level: level(1)}}})[0]
	s := w.state()
	it := found(t, s, id)
	c, ok := it.Origin.(replay.Collided)
	firstInOrder, other := first, again
	if later(first, again).ID() == first.ID() {
		firstInOrder, other = again, first
	}
	if !ok || c.First.Stamp.Event != firstInOrder.ID() || !stamped(c.Others, other) {
		t.Fatalf("two creates of %s are %#v; want Collided, the first in total order its creator", id, it.Origin)
	}
	want := replay.DefaultParent{Holds: level(2)}
	if firstInOrder.ID() == again.ID() {
		want = replay.DefaultParent{Holds: level(1)}
	}
	if c.First.In != want || it.Level != (replay.Leveled{Level: want.Holds}) {
		t.Errorf("the collided item is in %#v at %#v; want the first create's %#v", c.First.In, it.Level, want)
	}
	if !advised(s, replay.OnItem{ID: id}, c) || s.Children(want)[0] != id {
		t.Errorf("the collision is not on /integrity or the item is not in its default_parent: %v", s.Advisories())
	}
}

// Only a transition writes status: it settles the register to its column,
// and a field.set of status is left unapplied, so the register never holds
// a value that is no column's name.
func TestOnlyATransitionWritesStatus(t *testing.T) {
	w := newWorld(t)
	id := idOf(w.mint(a, w.base, create(events.AtLevel{Level: level(1)}))[0])
	w.mint(a, w.state(), events.Action{Target: events.Item{ID: id}, Payload: events.Transition{From: name("backlog"), To: name("plan")}})
	forged := w.mint(b, w.state(), set(id, replay.Status, plain("Not A Name")))[0]
	s := w.state()
	if got, ok := found(t, s, id).Facts.Plain(replay.Status).(replay.Settled); !ok || got.Value != "plan" || len(got.Overruled) != 0 {
		t.Errorf("status after a move and a field.set of it is %#v; want plan alone", found(t, s, id).Facts.Plain(replay.Status))
	}
	un := s.Integrity().Unapplied
	if len(un) != 1 || un[0].Stamp.Event != forged.ID() {
		t.Fatalf("unapplied %#v; want the field.set of status", un)
	}
	if _, ok := un[0].Why.(replay.Misaddressed); !ok {
		t.Errorf("a field.set of status is unapplied as %#v; want Misaddressed", un[0].Why)
	}
}

// Live lists every live write, two of one value included, which the
// settled value shows as one: a write over Live retires both.
func TestLiveTracksActiveWritesUntilReplaced(t *testing.T) {
	w := newWorld(t)
	id := idOf(w.mint(a, w.base, create(events.AtLevel{Level: level(1)}))[0])
	seen := w.state()
	w.mint(a, seen, set(id, priority, plain("high")))
	w.mint(b, seen, set(id, priority, plain("high")))
	live := found(t, w.state(), id).Facts.Live(priority)
	if len(live) != 2 {
		t.Fatalf("two offline writes of one value leave %d live; want 2", len(live))
	}
	resolving := w.mint(a, w.state(), events.Action{Target: events.Item{ID: id}, Payload: events.FieldSet{Field: priority, Value: plain("low"), Replaces: live}})[0]
	if got := found(t, w.state(), id).Facts.Live(priority); len(got) != 1 || got[0] != resolving.ID() {
		t.Errorf("after a write over both, live is %v; want that write alone", got)
	}
}
