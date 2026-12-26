package root

import (
	"errors"
	"fmt"

	"github.com/promptctl/lit2/internal/commandname"
	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/files"
	"github.com/promptctl/lit2/internal/git"
	"github.com/promptctl/lit2/internal/reason"
	"github.com/promptctl/lit2/internal/replay"
	"github.com/promptctl/lit2/internal/verbs"
)

// A store's initial enrollment is named by the clone, never by the events, which any
// writer can mint to sort first (§3.17): the pin, in the clone's shared
// dir, seeds every replay of its store, and is written once, by the init
// that initializes the store or adopts the committed InitialEnrollmentFile. No command
// moves it: a clone joins another store only when a person removes the
// pin.
var (
	pinFile               = files.MustName("initial-enrollment")
	initialEnrollmentFile = files.MustName("initial-enrollment")
)

// InitialEnrollmentFile is the initial-enrollment file's name in the work tree's .lit.
func InitialEnrollmentFile() files.Name { return initialEnrollmentFile }

// initialEnrollmentPath is InitialEnrollmentFile's path from the work tree's root, as a
// message names it.
func initialEnrollmentPath() string { return verbs.LitPath(initialEnrollmentFile) }

// pinDir is the directory of c's pin: the clone's shared dir, which every
// worktree of the clone reads, so one pin seeds every replay of its store.
// It is the pin's own, whatever directory the principal's key is in.
func pinDir(c git.Checkout) files.Dir { return c.Shared() }

// pinFiles is the files of c's pin on disk, a port of its own, its syncs
// kept by u, which the identity's ports over the same directory share.
func pinFiles(u *files.Durability) func(git.Checkout) files.Files {
	return func(c git.Checkout) files.Files { return files.At(pinDir(c), u) }
}

// pinPath is the pin's path in c, as a failure names it.
func pinPath(c git.Checkout) string { return pinDir(c).PathOf(pinFile) }

// pinned is the initial enrollment the clone's pin, in pins, names, NoInitialEnrollment
// before init writes one.
func pinned(pins files.Files) (replay.InitialEnrollment, error) {
	id, err := read(pins, pinFile, events.ReadEventIDFile)
	var none files.NotFound
	switch {
	case errors.As(err, &none):
		return replay.NoInitialEnrollment{}, nil
	case err != nil:
		return nil, storeFailure{err: fmt.Errorf("reading the initial-enrollment pin: %w", err)}
	}
	return replay.PinnedEnrollment{Enrollment: id}, nil
}

// pin names e the clone's initial enrollment unless a pin exists, and reads it
// back, so a race to pin seeds every replay with the winner's.
func pin(w writes, pins onceFile, e events.EventID) (replay.PinnedEnrollment, error) {
	// a pin whose sync failed is written: the run reads it back and goes
	// on, and w ends it notDurable
	if err := w.create(pins, e.FileText()); err != nil {
		return replay.PinnedEnrollment{}, storeFailure{err: fmt.Errorf("writing the initial-enrollment pin: %w", err)}
	}
	f, err := pinned(pins.files)
	if err != nil {
		return replay.PinnedEnrollment{}, err
	}
	won, ok := f.(replay.PinnedEnrollment)
	if !ok {
		return replay.PinnedEnrollment{}, storeFailure{err: errors.New("the written initial-enrollment pin is missing")}
	}
	return won, nil
}

// adopt pins the initial enrollment InitialEnrollmentFile in tree names, when the clone pins
// none: a clone adopts the committed initial enrollment once.
func adopt(w writes, pins onceFile, tree files.Files) error {
	f, err := pinned(pins.files)
	if err != nil {
		return err
	}
	if _, none := f.(replay.NoInitialEnrollment); !none {
		return nil
	}
	named, err := initialEnrollmentFileIn(tree)
	if err != nil {
		return err
	}
	if n, names := named.(replay.PinnedEnrollment); names {
		_, err = pin(w, pins, n.Enrollment)
	}
	return err
}

// initialEnrollmentFileIn is the initial enrollment InitialEnrollmentFile names in tree, NoInitialEnrollment
// when there is none.
func initialEnrollmentFileIn(tree files.Files) (replay.InitialEnrollment, error) {
	id, err := read(tree, initialEnrollmentFile, events.ReadEventIDFile)
	var none files.NotFound
	switch {
	case errors.As(err, &none):
		return replay.NoInitialEnrollment{}, nil
	case err != nil:
		return nil, workspaceFailure{err: fmt.Errorf("reading %s: %w", initialEnrollmentPath(), err)}
	}
	return replay.PinnedEnrollment{Enrollment: id}, nil
}

// writeInitialEnrollmentFile writes InitialEnrollmentFile, at file, naming f, the initial enrollment
// pinned at pin, unless the file exists, and refuses a file that names
// another initial enrollment: the pin stands, and the file is what the next clone
// adopts.
func writeInitialEnrollmentFile(w writes, file onceFile, f replay.PinnedEnrollment, pin string) error {
	if err := w.create(file, f.Enrollment.FileText()); err != nil {
		return workspaceFailure{err: fmt.Errorf("writing %s: %w", initialEnrollmentPath(), err)}
	}
	got, err := initialEnrollmentFileIn(file.files)
	if err != nil {
		return err
	}
	switch got := got.(type) {
	case replay.NoInitialEnrollment:
		return workspaceFailure{err: fmt.Errorf("%s written is not there", initialEnrollmentPath())}
	case replay.PinnedEnrollment:
		if got != f {
			return initialEnrollmentMismatch{pinned: f, file: got, pin: pin}
		}
	}
	return nil
}

// policy-unavailable is why no verb evaluates by p, the policy of c's store, or nil
// when a version is active.
func policyUnavailable(p replay.PolicyState, c git.Checkout) error {
	switch p := p.(type) {
	case replay.Unenrolled:
		return unenrolled{}
	case replay.InitialEnrollmentMissing:
		return initialEnrollmentMissing{InitialEnrollmentMissing: p, pin: pinPath(c)}
	case replay.InitialEnrollmentUnreadable:
		return initialEnrollmentUnreadable(p)
	case replay.InitialEnrollmentRejected:
		return initialEnrollmentRejected{InitialEnrollmentRejected: p, pin: pinPath(c)}
	case replay.ActivePolicy:
		return nil
	}
	panic(fmt.Sprintf("root: %T is not a PolicyState", p))
}

// initialEnrollmentMissing is a store initialized by an enrollment it does not hold:
// no event of it is evaluated until the initial enrollment arrives, or a person removes
// a pin naming one that never will.
type initialEnrollmentMissing struct {
	replay.InitialEnrollmentMissing
	pin string
}

func (f initialEnrollmentMissing) Error() string {
	return fmt.Sprintf("this store uses initial enrollment %s, which is not present locally yet: it will arrive on sync. If %s is not the store this clone should join, remove the pin at %s: %s",
		f.Enrollment, f.Enrollment, f.pin, afterUnpin())
}
func (initialEnrollmentMissing) Class() reason.Class { return reason.ClassEnvironment }
func (initialEnrollmentMissing) Reason() string      { return "policy" }

// initialEnrollmentUnreadable is a store initialized by an enrollment this release cannot
// read: only a release that reads it can evaluate any event of the store.
type initialEnrollmentUnreadable replay.InitialEnrollmentUnreadable

func (f initialEnrollmentUnreadable) Error() string {
	return fmt.Sprintf("this store uses initial enrollment %s, which this version of lit2 cannot read: upgrade lit2", f.Enrollment)
}
func (initialEnrollmentUnreadable) Class() reason.Class { return reason.ClassEnvironment }
func (initialEnrollmentUnreadable) Reason() string      { return "policy" }

// initialEnrollmentRejected is a store whose initial enrollment the replay rejected: a release
// that knows its suite evaluates it, and no release evaluates a forged or
// mistaken one.
type initialEnrollmentRejected struct {
	replay.InitialEnrollmentRejected
	pin string
}

func (f initialEnrollmentRejected) Error() string {
	return fmt.Sprintf("this store's initial enrollment %s was rejected (%s), so no policy is active: if its suite is unknown, upgrade lit2; if the pin at %s names the wrong event, remove it: %s",
		f.Enrollment, replay.ReasonName(f.Why), f.pin, afterUnpin())
}
func (initialEnrollmentRejected) Class() reason.Class { return reason.ClassEnvironment }
func (initialEnrollmentRejected) Reason() string      { return "policy" }

// afterUnpin is what admin init does in a clone whose pin a person removed.
func afterUnpin() string {
	return fmt.Sprintf("lit2 %s then joins the initial enrollment in %s, or initializes a new store when no file exists", commandname.Init(), initialEnrollmentPath())
}

// unwritten is an initial-enrollment frame whose append failed after its enrollment
// was pinned: the store does not hold the initial enrollment the pin names.
type unwritten struct {
	err error
	pin string
}

func (u unwritten) Error() string {
	return fmt.Sprintf("%v; the pin at %s names an initial enrollment this run failed to write: remove it, and %s", u.err, u.pin, afterUnpin())
}
func (unwritten) Class() reason.Class { return reason.ClassEnvironment }
func (unwritten) Reason() string      { return "store" }

// initialEnrollmentRaced is an initial enrollment another checkout of the clone
// pinned first: its store is the clone's, which init joins when run again.
type initialEnrollmentRaced struct{ won replay.PinnedEnrollment }

func (f initialEnrollmentRaced) Error() string {
	return fmt.Sprintf("another checkout of this clone initialized the store first with enrollment %s: run lit2 %s again to join it", f.won.Enrollment, commandname.Init())
}
func (initialEnrollmentRaced) Class() reason.Class { return reason.ClassEnvironment }
func (initialEnrollmentRaced) Reason() string      { return "initial_enrollment" }

// initialEnrollmentMismatch is a InitialEnrollmentFile naming another initial enrollment than the
// clone's pin: the pin stands, and only a person decides the clone joins
// the store the file names.
type initialEnrollmentMismatch struct {
	pinned, file replay.PinnedEnrollment
	pin          string
}

func (c initialEnrollmentMismatch) Error() string {
	return fmt.Sprintf("this clone's store is pinned to initial enrollment %s at %s, while %s names %s: the pin takes precedence. To switch to %s, remove the pin and run lit2 %s again",
		c.pinned.Enrollment, c.pin, initialEnrollmentPath(), c.file.Enrollment, c.file.Enrollment, commandname.Init())
}
func (initialEnrollmentMismatch) Class() reason.Class { return reason.ClassEnvironment }
func (initialEnrollmentMismatch) Reason() string      { return "initial_enrollment" }
