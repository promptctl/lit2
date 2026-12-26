package replay_test

import (
	"testing"

	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/replay"
	"github.com/promptctl/lit2/internal/store"
)

// TestEarlierSortingEnrollmentDoesNotOverridePinnedEnrollment: a writer picks its own
// checkout id, so its enrollment sorts before the initialOwner's; the replay's
// initial enrollment, never the order, msg which initializes the store.
func TestEarlierSortingEnrollmentDoesNotOverridePinnedEnrollment(t *testing.T) {
	w := uninitialized(t)
	intruder := writer{checkout: store.CheckoutID{}, signer: keyB.Signer()}
	first := w.mint(intruder, replay.State{}, root(events.Enroll{Owner: owner, Roles: roles}))[0]
	pinned := w.initialize(initialOwner, replay.State{}, root(events.Enroll{Owner: owner, Roles: roles}))
	if events.Compare(first.Order(), pinned.Order()) >= 0 {
		t.Fatal("the intruder's enrollment sorts after the initial enrollment; the test needs it first")
	}
	s := w.state()
	wantRejected(t, s, first, replay.NotInitialEnrollment{})
	if owners := s.Policy().(replay.ActivePolicy).Policy.Owners(); len(owners) != 1 || owners[0] != keyA.Principal() {
		t.Errorf("the owners are %v, want the initialOwner A alone", owners)
	}
}

func TestReplayWithNoInitialEnrollmentActivatesNoEnrollment(t *testing.T) {
	w := uninitialized(t)
	e := w.mint(initialOwner, replay.State{}, root(events.Enroll{Owner: owner, Roles: roles}))[0]
	s := w.state()
	wantRejected(t, s, e, replay.NotInitialEnrollment{})
	if _, ok := s.Policy().(replay.Unenrolled); !ok {
		t.Errorf("the policy is %#v, want none", s.Policy())
	}
}

func TestMissingInitialEnrollmentIsReportedMissing(t *testing.T) {
	w := uninitialized(t)
	w.enrollment = replay.PinnedEnrollment{Enrollment: events.EventID{1}}
	e := w.mint(initialOwner, replay.State{}, root(events.Enroll{Owner: owner, Roles: roles}))[0]
	s := w.state()
	wantRejected(t, s, e, replay.NotInitialEnrollment{})
	if got, ok := s.Policy().(replay.InitialEnrollmentMissing); !ok || got.Enrollment != (events.EventID{1}) {
		t.Errorf("the policy is %#v, want the initial enrollment absent", s.Policy())
	}
}

// TestRejectedInitialEnrollmentRecordsReason: a forged initial enrollment is in the store,
// not absent from it.
func TestRejectedInitialEnrollmentRecordsReason(t *testing.T) {
	w := uninitialized(t)
	w.initialize(writer{checkout: initialOwner.checkout, signer: forger{keyA.Signer()}}, replay.State{}, root(events.Enroll{Owner: owner, Roles: roles}))
	if got, ok := w.state().Policy().(replay.InitialEnrollmentRejected); !ok || got.Why != (replay.BadSignature{}) {
		t.Errorf("the policy is %#v, want the initial enrollment rejected for its signature", w.state().Policy())
	}
}
