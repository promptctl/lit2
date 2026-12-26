package verbs_test

import (
	"bytes"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/replay"
	"github.com/promptctl/lit2/internal/replay/replaytest"
	"github.com/promptctl/lit2/internal/verbs"
)

var joiner = must(events.NewKey(bytes.NewReader(bytes.Repeat([]byte{2}, 32))))

// TestBootstrapSelectsInitStepFromReplayedPolicy: a store with no enrollment is
// baseState; in a baseState store, a member is Listed, a non-member gets RequestMembership,
// and a non-member with a pending request gets MembershipRequested.
func TestBootstrapSelectsInitStepFromReplayedPolicy(t *testing.T) {
	if _, ok := verbs.Bootstrap(replay.State{}, key.Principal()).(verbs.InitializeStore); !ok {
		t.Errorf("over no enrollment: want InitializeStore")
	}
	if l, ok := verbs.Bootstrap(baseState, key.Principal()).(verbs.Listed); !ok || l.Role != verbs.Owner {
		t.Errorf("the initial owner: %+v; want Listed as owner", l)
	}
	if _, ok := verbs.Bootstrap(baseState, joiner.Principal()).(verbs.RequestMembership); !ok {
		t.Errorf("a stranger: want RequestMembership")
	}
	m := must(events.Mint(events.Context{Writer: two, Agent: events.Unlabeled{}, ConfigRef: ref, Policy: baseState.Cites(),
		Frontier: baseState.Frontier(), Known: baseState.Known(), Now: time.Date(2026, time.November, 17, 9, 0, 0, 0, time.UTC)},
		events.NewDrafts(events.Action{Target: events.Root{}, Payload: events.Request{}}), joiner.Signer(), rand.NewChaCha8([32]byte{'j'})))
	requested := replay.Extend(env, baseState, m.Events).State
	if _, ok := verbs.Bootstrap(requested, joiner.Principal()).(verbs.MembershipRequested); !ok {
		t.Errorf("a stranger that requested: want MembershipRequested")
	}
}

// TestASoloOwnersAddDraftsTheProposalAndItsApproval: the owner's approval
// counts toward every change, so both an add of a contributor and of an
// owner draft it beside the proposal; the incoming owner's own approval is
// theirs to give.
func TestASoloOwnersAddDraftsTheProposalAndItsApproval(t *testing.T) {
	for role, want := range map[string][]events.Kind{
		"contributor": {events.Propose{}.Kind(), events.Approve{}.Kind()},
		"owner":       {events.Propose{}.Kind(), events.Approve{}.Kind()},
	} {
		b := newBook(t, profile(""))
		b.st = replaytest.Initialized(env, key.Signer(), events.Enroll{Owner: verbs.Owner, Roles: verbs.DefaultRoles()})
		c := verbs.Compile(b.world(b.st), verbs.Add, []verbs.Operand{{Path: "/members", Value: `{principal: "` + joiner.Principal().String() + `", role: ` + role + `}`}},
			func() (string, error) { return "", nil })
		if no, refused := c.Refusal(); refused {
			t.Fatalf("add a %s: refused %s: %v", role, no.Reason, no.Err())
		}
		var got []events.Kind
		for _, d := range c.Drafts {
			got = append(got, d.(events.Action).Payload.Kind())
		}
		if len(got) != len(want) || got[0] != want[0] || len(got) > 1 && got[1] != want[1] {
			t.Errorf("add a %s drafts %v; want %v", role, got, want)
		}
	}
}
