package root

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/promptctl/lit2/internal/cli"
	"github.com/promptctl/lit2/internal/command"
	"github.com/promptctl/lit2/internal/commandname"
	"github.com/promptctl/lit2/internal/files"
	"github.com/promptctl/lit2/internal/git"
	"github.com/promptctl/lit2/internal/reason"
	"github.com/promptctl/lit2/internal/verbs"
)

// parseWith is what Run asks of lit2's command line built by commands.
func parseWith(commands func() cli.Commands, args ...string) func() (cli.Summary, func(body) cli.Outcome) {
	return func() (cli.Summary, func(body) cli.Outcome) { return parsed(commands, args) }
}

// recordedOf is the end of a run that made its event.
func recordedOf(t *testing.T, e command.Ended) command.Recorded {
	t.Helper()
	r, ok := e.(command.Recorded)
	if !ok {
		t.Fatalf("the run ended %#v; want it recorded", e)
	}
	return r
}

// A panic in any stage between the run's start and its event is recorded
// as lit2's failure, its value and stack kept, with what was known before
// it: what was parsedCmd, once parseWith ended, and how far the run got in
// reading its place.
func TestAPanicInAnyStageIsRecorded(t *testing.T) {
	found := command.AtCheckout{Checkout: harnessCheckout}
	for _, tc := range []struct {
		stage     string
		h         func(Harness) Harness
		parseFn   func() (cli.Summary, func(body) cli.Outcome)
		parsedCmd commandname.Name
		where     func(command.LocationState) bool
	}{
		{"building the command table", func(t Harness) Harness { return t }, parseWith(func() cli.Commands { panic("the table broke") }, "get", "x"), commandname.Unparsed(), func(w command.LocationState) bool { _, read := w.(command.Place); return read }},
		{"locating the checkout", func(t Harness) Harness {
			t.Process.Locate = func() command.Located { panic("the walk broke") }
			return t
		}, parseWith(cli.Lit2, "get", "x"), commandname.Get(), is(command.LocationUnread{})},
		{"reading its identity", func(t Harness) Harness {
			t.Process.IdentityFiles = func(git.Checkout) (files.Files, files.Files) { panic("the identity broke") }
			return t
		}, parseWith(cli.Lit2, "get", "x"), commandname.Get(), is(found)},
		{"running the command", func(t Harness) Harness {
			t.Process.Out = panicking{}
			return t
		}, parseWith(cli.Lit2, "--help"), commandname.Help(), func(w command.LocationState) bool { _, read := w.(command.Place); return read }},
	} {
		ended := recordedOf(t, invoke(tc.h(NewHarness()).Process, tc.parseFn))
		e := ended.Event
		var in command.Internal
		if !errors.As(failure(t, e), &in) || !strings.Contains(in.Error(), "broke") || len(in.Stack()) == 0 || ended.Status != 70 {
			t.Errorf("%s: ended %#v; want Internal with its value and stack, exit 70", tc.stage, e.Outcome())
		}
		if e.Command.Name != tc.parsedCmd || !tc.where(e.Place) {
			t.Errorf("%s: recorded %s at %#v; want %s", tc.stage, e.Command.Name, e.Place, tc.parsedCmd)
		}
	}
}

// A command that panics still ends with its end steps: the temps beside
// its checkout's files are scanned and errOut.
func TestACommandThatPanicsStillScansItsTemps(t *testing.T) {
	for name, tc := range map[string]struct {
		h       func(Harness) Harness
		parseFn func() (cli.Summary, func(body) cli.Outcome)
	}{
		"its answer": {func(t Harness) Harness { t.Process.Out = panicking{}; return t }, parseWith(cli.Lit2, "--help")},
		"its parse":  {func(t Harness) Harness { return t }, parseWith(func() cli.Commands { panic("the table broke") }, "--help")},
	} {
		e := recordedOf(t, invoke(tc.h(NewHarness()).Process, tc.parseFn)).Event
		if _, failed := e.Outcome().(cli.Failed); !failed || len(e.Store.Temps) == 0 {
			t.Errorf("a run whose %s panicked ended %#v with temps %#v; want it failed, every directory scanned", name, e.Outcome(), e.Store.Temps)
		}
		for _, l := range e.Store.Temps {
			if _, scanned := l.(command.TempsScanned); !scanned {
				t.Errorf("a run whose %s panicked left %#v; want each directory scanned", name, l)
			}
		}
	}
}

// is is whether a Where is want.
func is(want command.LocationState) func(command.LocationState) bool {
	return func(w command.LocationState) bool { return w == want }
}

// panicking is a stdout whose writes panic.
type panicking struct{}

func (panicking) Write([]byte) (int, error) { panic("stdout broke") }

// A panic after admin init's mint is recorded in the minted place: the
// place the body moved is the place the event reads.
func TestAPanicAfterTheMintIsRecordedMinted(t *testing.T) {
	h := withIDFile(t, NewFreshHarness(), nil)
	pins := h.Process.Pin
	calls := 0
	h.Process.Pin = func(c git.Checkout) files.Files {
		// the first read is init's, of its once files, before the mint
		if calls++; calls > 1 {
			panic("the pin broke after the mint")
		}
		return pins(c)
	}
	status, e := run(t, h, commandname.Init().Words()...)
	in, _ := readPlace(t, e).(command.InCheckout)
	if _, minted := in.Identity.(command.Minted); status != 70 || !minted {
		t.Errorf("init panicking after its mint exited %d at %#v; want 70, at the minted checkout", status, e.Place)
	}
}

// A run whose event cannot be made, its start or its end panicking, msg
// the outcome's line when it has one, then that it went unrecorded, with
// the panic's stack, and ends unrecorded.
func TestUnrecordedRunExitsWithUnrecordedCode(t *testing.T) {
	for _, tc := range []struct {
		name  string
		broke func(Harness) Harness
		line  string
	}{
		{"the trace id", func(t Harness) Harness {
			t.Process.Entropy = refusingReader{}
			return t
		}, ""},
		{"the clock at the start", func(t Harness) Harness {
			t.Process.Clock = &brokenClock{after: 0}
			return t
		}, ""},
		{"the clock at the end", func(t Harness) Harness {
			t.Process.Clock = &brokenClock{after: 1}
			return t
		}, "error (reason=unknown_verb): "},
	} {
		h := tc.broke(NewHarness())
		status := Run(h.Process, []string{"frobnicate"})
		errOut := h.Err.String()
		if status != cli.Unrecorded || len(h.Commands.Events) != 0 || !strings.HasPrefix(errOut, tc.line) || !strings.Contains(errOut, "lit2: unrecorded: ") || !strings.Contains(errOut, "goroutine") {
			t.Errorf("%s failing: status %d, %d events, stderr %q; want %d, none, %q then the unrecorded line and its stack", tc.name, status, len(h.Commands.Events), errOut, cli.Unrecorded, tc.line)
		}
	}
}

type refusingReader struct{}

func (refusingReader) Read([]byte) (int, error) { return 0, errors.New("no entropy") }

// What a forge did stands when its run then goes unrecorded: its refusal
// is errOut beside the end's panic.
func TestAForgeThatGoesUnrecordedKeepsWhatItForged(t *testing.T) {
	h := NewHarness()
	refused := h.Forge(verbs.Set, verbs.Operand{Path: "no/such/path", Value: "x"})
	if refused == nil {
		t.Fatal("control: a forged set of no such path was not refused")
	}
	h.Process.Clock = &brokenClock{after: 1}
	err := h.Forge(verbs.Set, verbs.Operand{Path: "no/such/path", Value: "x"})
	if err == nil || !strings.Contains(err.Error(), "the clock broke") || !strings.Contains(err.Error(), refused.Error()) {
		t.Errorf("a refused forge whose end broke = %v; want the end's panic and %v", err, refused)
	}
}

// brokenClock is a clock that reads its first after times and then breaks.
type brokenClock struct{ after int }

func (c *brokenClock) Now() time.Time {
	if c.after == 0 {
		panic("the clock broke")
	}
	c.after--
	return time.Date(2026, time.November, 11, 12, 0, 0, 0, time.UTC)
}

// unsayable is a failure whose message panics.
type unsayable struct{}

func (unsayable) Error() string       { panic("no words for it") }
func (unsayable) Class() reason.Class { return reason.ClassRefused }
func (unsayable) Reason() string      { return "unsayable" }

// A sink that fails or panics loses the event, errOut on stderr, with the
// panic's stack; when stderr refuses that too, the status msg the run
// unrecorded.
func TestALostEventNeverLooksClean(t *testing.T) {
	for _, tc := range []struct {
		name   string
		sink   command.Sink
		status int
		errOut []string
	}{
		{"a failed write", command.Unwritable{Err: errors.New("disk gone")}, 0, []string{"lit2: command event not recorded: disk gone\n"}},
		{"a panicking write", panickingSink{}, 0, []string{"lit2: command event not recorded: panic: the sink broke\n", "goroutine"}},
	} {
		h := NewHarness()
		h.Process.Commands = tc.sink
		status := Run(h.Process, []string{"--help"})
		for _, s := range tc.errOut {
			if status != tc.status || !strings.Contains(h.Err.String(), s) {
				t.Errorf("%s: status %d, stderr %q; want %d with stderr %q", tc.name, status, h.Err, tc.status, s)
			}
		}
		deaf := NewHarness()
		deaf.Process.Commands = tc.sink
		deaf.Process.Err = refusing{errors.New("stderr gone")}
		if status := Run(deaf.Process, []string{"--help"}); status != cli.Unrecorded {
			t.Errorf("%s, stderr refusing: status %d; want %d, the one channel left", tc.name, status, cli.Unrecorded)
		}
	}
}

type panickingSink struct{}

func (panickingSink) Write(command.Event) command.Written { panic("the sink broke") }

// The duration covers reading the place: an identity read that takes a
// second shows in it.
func TestTheDurationCoversReadingTheIdentity(t *testing.T) {
	h := NewHarness()
	clock := h.Process.Clock.(*command.FixedClock)
	identity := h.Process.IdentityFiles
	h.Process.IdentityFiles = func(c git.Checkout) (files.Files, files.Files) {
		clock.At = clock.At.Add(time.Second)
		return identity(c)
	}
	if _, e := run(t, h, "--help"); e.Duration < time.Second {
		t.Errorf("a run whose identity read took a second lasted %v", e.Duration)
	}
}

// run runs one invocation on a fresh h and returns its status and the
// one event it left, whose exit code must be that status.
func run(t *testing.T, h Harness, args ...string) (int, command.Event) {
	t.Helper()
	status := Run(h.Process, args)
	if len(h.Commands.Events) != 1 {
		t.Fatalf("lit2 %q left %d events; want 1", args, len(h.Commands.Events))
	}
	e := h.Commands.Events[0]
	if got := cli.ExitCode(e.Outcome()); got != status {
		t.Errorf("lit2 %q exited %d but its event records %d", args, status, got)
	}
	return status, e
}

// failure is the failure e records, failing t when e records none.
func failure(t *testing.T, e command.Event) reason.Failure {
	t.Helper()
	failed, ok := e.Outcome().(cli.Failed)
	if !ok {
		t.Fatalf("the run ended %#v; want it failed", e.Outcome())
	}
	return failed.Failure
}

func reasonOf(e command.Event) string {
	failed, ok := e.Outcome().(cli.Failed)
	if !ok {
		return ""
	}
	return failed.Failure.Reason()
}

func TestHelpPrintsTheVerbsAndExitsZero(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"get", "--help"}} {
		h := NewHarness()
		status, e := run(t, h, args...)
		for _, r := range cli.Lit2().Rows() {
			if !strings.Contains(h.Out.String(), r.Name.String()) {
				t.Errorf("lit2 %q does not name %s on stdout", args, r.Name)
			}
		}
		if status != 0 || h.Err.Len() != 0 || e.Command.Name != commandname.Help() {
			t.Errorf("lit2 %q: status %d, stderr %q, command %q; want 0, nothing, help", args, status, h.Err, e.Command.Name)
		}
	}
}

func TestAnUnknownVerbIsUsage(t *testing.T) {
	h := NewHarness()
	status, e := run(t, h, "frobnicate")
	if status != 64 || !strings.HasPrefix(h.Err.String(), "error (reason=unknown_verb): ") || reasonOf(e) != "unknown_verb" || e.Command.Name != commandname.Unparsed() {
		t.Errorf("lit2 frobnicate: status %d, stderr %q, event %#v", status, h.Err, e)
	}
	if h.Out.Len() != 0 {
		t.Errorf("lit2 frobnicate printed %q on stdout", h.Out)
	}
}

func TestARowWithNoBodyIsInternal(t *testing.T) {
	h := NewHarness()
	status, e := run(t, h, "admin", "sync")
	if status != 70 || !errors.Is(failure(t, e), errNotBuilt) || !strings.Contains(h.Err.String(), "lit2 admin sync is not built in this binary; lit-converge-5eq builds it") {
		t.Errorf("lit2 admin sync: status %d, stderr %q", status, h.Err)
	}
	if e.Command.Name != commandname.Sync() {
		t.Errorf("lit2 admin sync recorded %#v", e.Command)
	}
}

// A row moved to another group is parsedCmd, logged and named by its body
// under its new name, with no edit beside the row's.
func TestARegroupedRowIsNamedByItsNewPlace(t *testing.T) {
	c := cli.Lit2()
	moved := commandname.InGroup("config", "sync")
	rows := c.Rows()
	for i, r := range rows {
		if r.Name == commandname.Sync() {
			rows[i].Name = moved
		}
	}
	regrouped, err := cli.NewCommands(rows, c.Bare())
	if err != nil {
		t.Fatal(err)
	}
	h := NewHarness()
	e := recordedOf(t, invoke(h.Process, parseWith(func() cli.Commands { return regrouped }, "config", "sync"))).Event
	if e.Command.Name != moved || !errors.Is(failure(t, e), errNotBuilt) || !strings.Contains(failure(t, e).Error(), "lit2 config sync is not built") {
		t.Errorf("config sync recorded %#v ending %#v; want it summarized as config sync, its failure naming config sync", e.Command, e.Outcome())
	}
}

type refusing struct{ err error }

func (r refusing) Write([]byte) (int, error) { return 0, r.err }

func TestAnAnswerStdoutRefusesIsTheEnvironments(t *testing.T) {
	h := NewHarness()
	h.Process.Out = refusing{fmt.Errorf("write /dev/stdout: %w", syscall.ENOSPC)}
	status, e := run(t, h, "--help")
	var out output
	if status != 78 || !errors.As(failure(t, e), &out) || !errors.Is(out, syscall.ENOSPC) || !strings.Contains(h.Err.String(), "no space left") {
		t.Errorf("--help into a full stdout: status %d, stderr %q", status, h.Err)
	}
}

func TestAReaderLeavingIsDone(t *testing.T) {
	h := NewHarness()
	h.Process.Out = refusing{fmt.Errorf("write /dev/stdout: %w", syscall.EPIPE)}
	if status, e := run(t, h, "--help"); status != 0 || e.Outcome() != (cli.Done{}) || h.Err.Len() != 0 {
		t.Errorf("--help into a pipe whose reader left: status %d, outcome %#v, stderr %q", status, e.Outcome(), h.Err)
	}
}

// peek is a command log that keeps what stderr stored when the event came.
type peek struct {
	stderr *bytes.Buffer
	saw    string
}

func (p *peek) Write(command.Event) command.Written {
	p.saw = p.stderr.String()
	return command.Kept{}
}

func TestErrorLineIsWrittenBeforeCommandEvent(t *testing.T) {
	h := NewHarness()
	log := &peek{stderr: h.Err}
	h.Process.Commands = log
	Run(h.Process, []string{"frobnicate"})
	if !strings.HasPrefix(log.saw, "error (reason=unknown_verb): ") {
		t.Errorf("stderr stored %q when the event was written; want the outcome's line", log.saw)
	}
}

// A stderr that refuses the outcome's line is a fact of the event, beside
// the same run whose stderr took it; the status is the outcome's either way.
func TestAnErrorLineStderrRefusedIsRecorded(t *testing.T) {
	took := NewHarness()
	tookStatus, delivered := run(t, took, "frobnicate")
	refused := NewHarness()
	refused.Process.Err = refusing{fmt.Errorf("write /dev/stderr: %w", syscall.EPIPE)}
	refusedStatus, undelivered := run(t, refused, "frobnicate")
	tookLine, _ := delivered.Ending.(command.Failed)
	refusedLine, _ := undelivered.Ending.(command.Failed)
	u, ok := refusedLine.Line.(command.Refused)
	if tookLine.Line != (command.Delivered{}) || !ok || !errors.Is(u.Why, syscall.EPIPE) || tookStatus != refusedStatus || tookStatus == 0 {
		t.Errorf("stderr taking the line records %#v, status %d; refusing it records %#v, status %d; want delivered and undelivered with EPIPE, one failing status", delivered.Ending, tookStatus, undelivered.Ending, refusedStatus)
	}
}

func TestAnErrorThatIsNotAFailureIsInternal(t *testing.T) {
	o := failed(errors.New("an unclassified error"))
	if f, ok := o.(cli.Failed); !ok || cli.ExitCode(o) != 70 || f.Failure.Reason() != "internal" {
		t.Errorf("an unclassified error is %#v; want internal, exit 70", o)
	}
}

func TestCommandEventRecordsCheckoutAndWriter(t *testing.T) {
	h := NewHarness()
	_, e := run(t, h, "--help")
	want := command.InCheckout{Checkout: harnessCheckout, Identity: command.Minted{Checkout: harnessID, Key: harnessKey()}}
	if e.Place != command.LocationState(want) {
		t.Errorf("the event's place is %#v; want %#v", e.Place, want)
	}
}

func TestEachInvocationHasItsOwnTrace(t *testing.T) {
	h := NewHarness()
	Run(h.Process, []string{"--help"})
	Run(h.Process, []string{"--help"})
	if events := h.Commands.Events; len(events) != 2 || events[0].Trace == events[1].Trace {
		t.Errorf("two invocations share a trace id: %#v", events)
	}
}
