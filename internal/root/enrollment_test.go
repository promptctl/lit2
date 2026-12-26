package root

import (
	"errors"
	"strings"
	"testing"

	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/files"
	"github.com/promptctl/lit2/internal/files/filestest"
	"github.com/promptctl/lit2/internal/git"
	"github.com/promptctl/lit2/internal/replay"
)

// initial enrollment is what the session's clone pins and what its work tree's
// InitialEnrollmentFile names.
func (s session) initialEnrollment() (pin, named replay.InitialEnrollment) {
	s.t.Helper()
	return must(pinned(s.h.Process.Pin(git.Checkout{}))), must(initialEnrollmentFileIn(s.h.Process.WorkTree(git.Checkout{})))
}

func TestInitInitializesStoreAndWritesInitialEnrollmentFile(t *testing.T) {
	s := freshSession(t)
	r := s.lit("admin", "init")
	pin, named := s.initialEnrollment()
	f, hasPin := pin.(replay.PinnedEnrollment)
	if r.status != 0 || !hasPin || named != pin {
		t.Fatalf("admin init: status %d, stderr %q, pin %#v, %s %#v", r.status, r.err, pin, InitialEnrollmentFile(), named)
	}
	if want := "initial enrollment " + f.Enrollment.String() + " written to .lit/initial-enrollment: commit it"; !strings.Contains(r.out, want) {
		t.Errorf("admin init printed %q; want output %q", r.out, want)
	}
	if r.event.Policy.Outcomes[0].Event != f.Enrollment || r.event.Policy.InitialEnrollment != pin {
		t.Errorf("the pin names %s; the init wrote %s and its event recorded initial enrollment %#v", f.Enrollment, r.event.Policy.Outcomes[0].Event, r.event.Policy.InitialEnrollment)
	}
	if again := s.ok("admin", "init"); strings.Contains(again, "initial enrollment") {
		t.Errorf("a second init printed %q; want the store it initialized kept", again)
	}
}

// TestInitInitializesStoreWhenNoInitialEnrollmentFileExists: a store holding another
// writer's enrollment is not adopted for being there first; a clone adopts
// only the initial enrollment its committed file names.
func TestInitInitializesStoreWhenNoInitialEnrollmentFileExists(t *testing.T) {
	owner := NewFreshHarness()
	intruder := NewPeerHarness(owner)
	session{t: t, h: &intruder}.ok("admin", "init")
	s := session{t: t, h: &owner}
	if out := s.ok("admin", "init"); !strings.Contains(out, "enrolled: policy v1, owner "+harnessKey().Principal().String()) {
		t.Fatalf("the owner's init printed %q; want it to found the store", out)
	}
	if got := s.ok("get", "/members"); strings.Contains(got, peerKey().Principal().String()) {
		t.Errorf("the members are\n%s\nwant the intruder's enrollment initial enrollment nothing", got)
	}
}

func TestInitRefusesInitialEnrollmentFileWithMismatchedID(t *testing.T) {
	s := newSession(t)
	tree := filestest.Memory()
	filestest.Create(t, tree, InitialEnrollmentFile(), events.EventID{1}.FileText())
	s.h.Process.WorkTree = func(git.Checkout) files.Files { return tree }
	r := s.lit("admin", "init")
	var contradicted initialEnrollmentMismatch
	if r.status == 0 || !errors.As(failure(t, r.event), &contradicted) || !strings.Contains(r.err, "the pin takes precedence") || !strings.Contains(r.err, pinPath(harnessCheckout)) {
		t.Errorf("init over a file naming another initial enrollment: status %d, stderr %q", r.status, r.err)
	}
	if pin, _ := s.initialEnrollment(); pin == replay.InitialEnrollment(replay.PinnedEnrollment{Enrollment: events.EventID{1}}) {
		t.Error("the file moved the pin")
	}
}
