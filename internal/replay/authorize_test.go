package replay_test

import (
	"testing"

	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/replay"
)

// evaluated is the outcome of replaying e over s.
func stepOutcome(s replay.State, e events.Event) replay.Outcome {
	return replay.Extend(env, s, []events.Event{e}).Outcomes[0]
}

func TestAContributorIsGrantedByTheCapabilityThatMatches(t *testing.T) {
	w := soloWorld(t)
	theirs := idOf(w.mint(a, w.base, create(events.AtLevel{Level: level(1)}))[0])
	for _, c := range []struct {
		name  string
		draft events.Draft
		by    string
	}{
		{"a create at a level's default_parent", create(events.AtLevel{Level: level(1)}), "add */children"},
		{"a child under another's item", createUnder(theirs), "add */children"},
		{"a move of another's item", events.Action{Target: events.Item{ID: theirs}, Payload: events.Transition{From: name("backlog"), To: name("done")}}, "set */status"},
		{"a comment on another's item", comment(theirs, "c"), "add */comments"},
	} {
		t.Run(c.name, func(t *testing.T) {
			seen := w.state()
			e := w.mint(b, seen, c.draft)[0]
			ap, ok := stepOutcome(seen, e).(replay.Applied)
			if !ok {
				t.Fatalf("it is %#v, want applied", stepOutcome(seen, e))
			}
			if g, ok := ap.Grant.(replay.ByCapability); !ok || g.Capability.String() != c.by {
				t.Errorf("it is granted by %#v, want %s", ap.Grant, c.by)
			}
		})
	}
}

func TestAContributorsRefusalNamesEveryCapabilityOfTheVerbAndWhatItMissed(t *testing.T) {
	w := soloWorld(t)
	theirs := idOf(w.mint(a, w.base, create(events.AtLevel{Level: level(1)}))[0])
	epic := idOf(w.mint(b, w.state(), create(events.AtLevel{Level: level(2)}))[0])
	rmOwn := events.MustCapability("rm own/* (level=1)")
	rmComment := events.MustCapability("rm own/*/*")
	for _, c := range []struct {
		name   string
		draft  events.Draft
		misses []replay.Miss
	}{
		{"an rm of another's ticket", set(theirs, replay.Deleted, plain("true")), []replay.Miss{
			{Capability: rmComment, Failed: []replay.Failure{replay.PathOutside{}, replay.BindingUnmet{}}},
			{Capability: rmOwn, Failed: []replay.Failure{replay.BindingUnmet{}}}}},
		{"an rm of its own epic", set(epic, replay.Deleted, plain("true")), []replay.Miss{
			{Capability: rmComment, Failed: []replay.Failure{replay.PathOutside{}}},
			{Capability: rmOwn, Failed: []replay.Failure{replay.ConditionUnmet{Condition: events.LevelIs{Op: events.Eq, Level: level(1)}}}}}},
		{"a title on another's ticket", set(theirs, title, envelopedText("t")), []replay.Miss{
			{Capability: events.MustCapability("set own/*"), Failed: []replay.Failure{replay.BindingUnmet{}}},
			{Capability: events.MustCapability("set */status"), Failed: []replay.Failure{replay.PathOutside{}}}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			seen := w.state()
			e := w.mint(b, seen, c.draft)[0]
			cf, ok := stepOutcome(seen, e).(replay.RejectedFor)
			if !ok {
				t.Fatalf("it is %#v, want rejected", stepOutcome(seen, e))
			}
			u, ok := cf.Why.(replay.Unauthorized)
			want := replay.Refused{As: replay.AsRole{Role: contributor}, Misses: c.misses}
			if !ok || !replay.ReasonEqual(u, replay.Unauthorized{Intent: u.Intent, Refused: want}) {
				t.Errorf("it is rejected for %#v, want %#v", cf.Why, want)
			}
		})
	}
}

func TestAnAssigneeBindingMatchesNoItem(t *testing.T) {
	w := uninitialized(t)
	helper := name("helper")
	w.initialize(initialOwner, replay.State{}, root(events.Enroll{Owner: owner, Roles: map[events.Name][]events.Capability{helper: capabilities("set assignee/*", "set own-or-assignee/*")}}))
	prop := propose(w.state(), map[events.PrincipalID]events.Name{keyA.Principal(): owner, keyB.Principal(): helper}, events.Majority{})
	w.mint(initialOwner, w.state(), root(prop), root(events.Approve{Proposal: prop.Digest()}))
	theirs := idOf(w.mint(a, w.state(), create(events.AtLevel{Level: level(1)}))[0])
	seen := w.state()
	e := w.mint(b, seen, set(theirs, title, envelopedText("t")))[0]
	cf, ok := stepOutcome(seen, e).(replay.RejectedFor)
	if !ok {
		t.Fatalf("a helper's title is %#v, want rejected", stepOutcome(seen, e))
	}
	if u, ok := cf.Why.(replay.Unauthorized); !ok || len(u.Refused.Misses) != 2 {
		t.Errorf("a helper's title is rejected for %#v, want both bindings unmet", cf.Why)
	}
}
