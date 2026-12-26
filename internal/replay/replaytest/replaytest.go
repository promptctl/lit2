// Package replaytest provides a pre-initialized store state for tests above
// the replay package so the policy rule allows minted test events.
package replaytest

import (
	"bytes"
	"fmt"
	"time"

	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/git"
	"github.com/promptctl/lit2/internal/replay"
	"github.com/promptctl/lit2/internal/store"
)

// InitialCheckout is the checkout that enrolls an ActivePolicy store: no checkout a
// test writes as, so the enrollment is the initial owner's stream alone.
var InitialCheckout = store.CheckoutID{0xf0}

// Owner is the role an ActivePolicy store's initial owner holds.
var Owner = events.MustName("owner")

// ActivePolicy is the state of a store signer initialized and nothing else:
// version 1 active, signer's principal its one owner, so every path
// write it signs is granted under env's rules.
func ActivePolicy(env replay.Env, signer events.Signer) replay.State {
	return Initialized(env, signer, events.Enroll{Owner: Owner})
}

// Initialized returns the state of a store initialized by signer with enrollment e.
func Initialized(env replay.Env, signer events.Signer, e events.Enroll) replay.State {
	ref, err := git.ParseObjectID(git.SHA1, "2e65efe2a145dda7ee51d1741299f848e5bf752e")
	if err != nil {
		panic(err)
	}
	m, err := events.Mint(events.Context{Writer: InitialCheckout, Agent: events.Unlabeled{}, ConfigRef: ref, Policy: 1,
		Now: time.Date(2026, time.November, 17, 8, 0, 0, 0, time.UTC)},
		events.NewDrafts(events.Action{Target: events.Root{}, Payload: e}), signer, bytes.NewReader(make([]byte, 64)))
	if err != nil {
		panic(err)
	}
	out := replay.Extend(env, replay.Seed(replay.PinnedEnrollment{Enrollment: m.Events[0].ID()}), m.Events)
	if _, ok := out.Outcomes[0].(replay.Applied); !ok {
		panic(fmt.Sprintf("replaytest: the enrollment is %#v; want it applied", out.Outcomes[0]))
	}
	return out.State
}
