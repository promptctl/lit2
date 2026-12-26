package command

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/promptctl/lit2/internal/cli"
	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/git"
)

// Sink is where command events go: the one export edge (D13).
type Sink interface{ Write(Event) Written }

// Written is what writing an event did: Kept, the event in the log, with
// what pruning left; or Lost, the event not in the log, and why.
//
//sumtype:decl
type Written interface{ written() }

// Kept is an event in the log, and Left, what pruning left beside it,
// none or some, each recorded on its own `[LAW:nothing-unseen]`.
type Kept struct{ Left []Unpruned }

// Lost is an event that is not in the log, and why.
type Lost struct{ Why error }

func (Kept) written() {}
func (Lost) written() {}

// Unpruned is something pruning left: a listing of the log's directory
// that failed, so nothing old was found; an old day file whose removal
// failed, so the log keeps more than its retention; an entry that is not
// a day file, which pruning never removes. String reports it.
//
//sumtype:decl
type Unpruned interface {
	unpruned()
	String() string
}

// Unlisted is a log directory whose listing failed.
type Unlisted struct{ Err error }

// Unremoved is an old day file, Name, whose removal failed.
type Unremoved struct {
	Name string
	Err  error
}

// NotADayFile is an entry, Name, that is not a day file.
type NotADayFile struct{ Name string }

func (Unlisted) unpruned()    {}
func (Unremoved) unpruned()   {}
func (NotADayFile) unpruned() {}

func (u Unlisted) String() string {
	return "listing it failed, so no old day file was pruned: " + u.Err.Error()
}

func (u Unremoved) String() string {
	return fmt.Sprintf("removing %s, older than its retention, failed: %v", u.Name, u.Err)
}

func (n NotADayFile) String() string {
	return fmt.Sprintf("kept %s: not a day file, so never pruned", n.Name)
}

// retention is how long a day file of the command log is kept (D12).
const retention = 30 * 24 * time.Hour

// NewLog is the command log in lit/commands under the state directory
// XDG_STATE_HOME, stateHome, names, or home's .local/state when it names
// none: one file per UTC day, <date>.jsonl, one line per event (D12). The
// XDG spec makes a relative value invalid, to be ignored, so an empty or a
// relative value is ignored as an unset one is, and each line the log
// writes reports which it was. A home that does not read is a log every write
// loses, reporting why.
func NewLog(stateHome Variable, home func() (string, error)) Sink {
	chose := stateHomeOf(stateHome)
	state, err := stateDir(chose, home)
	if err != nil {
		return Unwritable{Err: fmt.Errorf("no directory for the command log: XDG_STATE_HOME is %s, and %w", stateHomeLineOf(chose), err)}
	}
	return commandLog{dir: filepath.Join(state, "lit", "commands"), chose: chose}
}

// stateHome is how XDG_STATE_HOME chose the log's directory: used, its
// value an absolute path; or ignored for home's, unset, empty or relative.
//
//sumtype:decl
type stateHome interface{ stateHome() }

type (
	stateHomeUsed     struct{ Dir string }
	stateHomeUnset    struct{}
	stateHomeEmpty    struct{}
	stateHomeRelative struct{ Ignored string }
)

func (stateHomeUsed) stateHome()     {}
func (stateHomeUnset) stateHome()    {}
func (stateHomeEmpty) stateHome()    {}
func (stateHomeRelative) stateHome() {}

func stateHomeOf(v Variable) stateHome {
	switch v := v.(type) {
	case Unset:
		return stateHomeUnset{}
	case Set:
		switch {
		case v.Value == "":
			return stateHomeEmpty{}
		case !filepath.IsAbs(v.Value):
			return stateHomeRelative{Ignored: v.Value}
		}
		return stateHomeUsed{Dir: v.Value}
	}
	panic(fmt.Sprintf("command: %T is not a Variable", v))
}

// stateDir is the state directory s chose: its own, or home's.
func stateDir(s stateHome, home func() (string, error)) (string, error) {
	switch s := s.(type) {
	case stateHomeUsed:
		return s.Dir, nil
	case stateHomeUnset, stateHomeEmpty, stateHomeRelative:
		h, err := home()
		return filepath.Join(h, ".local", "state"), err
	}
	panic(fmt.Sprintf("command: %T is not a stateHome", s))
}

// stateHomeLine is how the log's directory was chosen, as each line it
// writes reports it, a relative value ignored recorded alongside it.
type stateHomeLine struct {
	XDGStateHome string `json:"xdg_state_home"`
	Ignored      string `json:"ignored,omitempty"`
}

func stateHomeLineOf(s stateHome) stateHomeLine {
	switch s := s.(type) {
	case stateHomeUsed:
		return stateHomeLine{XDGStateHome: "used"}
	case stateHomeUnset:
		return stateHomeLine{XDGStateHome: "unset"}
	case stateHomeEmpty:
		return stateHomeLine{XDGStateHome: "empty"}
	case stateHomeRelative:
		return stateHomeLine{XDGStateHome: "relative", Ignored: s.Ignored}
	}
	panic(fmt.Sprintf("command: %T is not a stateHome", s))
}

func (s stateHomeLine) String() string {
	if s.Ignored != "" {
		return fmt.Sprintf("%s (%q)", s.XDGStateHome, s.Ignored)
	}
	return s.XDGStateHome
}

type commandLog struct {
	dir   string
	chose stateHome
}

// Write appends the event's line in one O_APPEND write, so concurrent
// invocations never interleave, then prunes the day files more than 30
// days older than the event's day. The record is the job, so it comes
// first: once it is in, the write is Kept, with what pruning left.
func (l commandLog) Write(e Event) Written {
	day := e.Started.UTC().Truncate(24 * time.Hour)
	if err := l.append(e, day); err != nil {
		return Lost{Why: err}
	}
	return Kept{Left: l.prune(day.Add(-retention))}
}

// append is e's line, which reports how the log was chosen, appended to the
// file of its day.
func (l commandLog) append(e Event, day time.Time) error {
	line, err := encode(e, l.chose)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(l.dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(l.dir, day.Format(time.DateOnly)+".jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(line, '\n'))
	return errors.Join(werr, f.Close())
}

// prune removes every day file dated before cutoff, a day file being a
// regular file so named, and is what it left: a listing that failed, or
// every removal that failed and every entry that is not a day file. A
// file another invocation removed first is gone, which is what pruning
// asks for.
func (l commandLog) prune(cutoff time.Time) []Unpruned {
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return []Unpruned{Unlisted{Err: err}}
	}
	var left []Unpruned
	for _, entry := range entries {
		day, err := time.Parse(time.DateOnly+".jsonl", entry.Name())
		if err != nil || !entry.Type().IsRegular() {
			left = append(left, NotADayFile{Name: entry.Name()})
			continue
		}
		if !day.Before(cutoff) {
			continue // not yet 30 days old
		}
		if err := os.Remove(filepath.Join(l.dir, entry.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			left = append(left, Unremoved{Name: entry.Name(), Err: err})
		}
	}
	return left
}

// Memory is a sink that keeps every event in order, for tests.
type Memory struct{ Events []Event }

// Write appends e.
func (m *Memory) Write(e Event) Written {
	m.Events = append(m.Events, e)
	return Kept{}
}

// Unwritable is the sink of a command log whose directory cannot be
// resolved: every write is Lost for Err, so the loss is reported on every
// invocation rather than once.
type Unwritable struct{ Err error }

// Write is Lost for Err.
func (u Unwritable) Write(Event) Written { return Lost{Why: u.Err} }

// line is the command event as one JSON object: the default field set,
// then lit2's own fields. Counts are written when zero, so a run that did
// nothing is a line with zeros and a run that never happened is no line
// `[LAW:nothing-unseen]`.
type line struct {
	Event             string        `json:"event"`
	TraceID           string        `json:"trace_id"`
	Service           string        `json:"service"`
	StartedAt         string        `json:"started_at"`
	DurationMS        float64       `json:"duration_ms"`
	Outcome           string        `json:"outcome"`
	Error             string        `json:"error,omitempty"`
	Reason            string        `json:"reason,omitempty"`
	Stack             string        `json:"stack,omitempty"`
	ExitCode          int           `json:"exit_code"`
	ErrorLineDelivery string        `json:"error_line_delivery,omitempty"`
	ErrorLineWhy      string        `json:"error_line_why,omitempty"`
	ErrorLineStack    string        `json:"error_line_stack,omitempty"`
	Version           string        `json:"version"`
	Command           commandFacts  `json:"command"`
	Counts            counts        `json:"counts"`
	Config            *configLine   `json:"config,omitempty"`
	Store             storeLine     `json:"store"`
	Replay            []replayLine  `json:"replay,omitempty"`
	Verbs             *verbsLine    `json:"verbs,omitempty"`
	Policy            *policyLine   `json:"policy,omitempty"`
	Git               []spawnLine   `json:"git"`
	Place             any           `json:"place"`
	Agent             string        `json:"agent,omitempty"`
	AgentUnlabeled    string        `json:"agent_unlabeled,omitempty"`
	CommandLog        stateHomeLine `json:"command_log"`
}

// spawnLine is one git process the invocation ran; the block is empty,
// never absent, when none ran.
// It carries its exit status, or why it never started.
type spawnLine struct {
	Args      []string `json:"args"`
	Exit      *int     `json:"exit,omitempty"`
	Unstarted string   `json:"unstarted,omitempty"`
	Stderr    string   `json:"stderr,omitempty"`
}

func gitBlock(spawns []git.Spawn) []spawnLine {
	l := make([]spawnLine, len(spawns))
	for i, s := range spawns {
		l[i] = spawnLine{Args: s.Args, Stderr: s.Stderr}
		switch e := s.Ended.(type) {
		case git.Exited:
			l[i].Exit = &e.Code
		case git.Unstarted:
			l[i].Unstarted = e.Why.Error()
		default:
			panic(fmt.Sprintf("command: %T is not how a spawn ended", e))
		}
	}
	return l
}

type commandFacts struct {
	Paths []cli.PathText `json:"paths"`
}

type counts struct {
	Paths  int `json:"paths"`
	Values int `json:"values"`
}

// configLine is the config block: the version active a run read and what
// it stored. Every count is written, zeros included, so an absent block and an
// empty version are different facts.
type configLine struct {
	Ref    string       `json:"ref"`
	Gate   string       `json:"gate"`
	Counts configCounts `json:"counts"`
}

type configCounts struct {
	Levels       int `json:"levels"`
	Columns      int `json:"columns"`
	Labels       int `json:"labels"`
	Requirements int `json:"requirements"`
	Checks       int `json:"checks"`
	Links        int `json:"links"`
	Sections     int `json:"sections"`
}

func configBlock(c *ConfigFacts) *configLine {
	if c == nil {
		return nil
	}
	n := c.Facts.Counts
	return &configLine{
		Ref:  c.Ref,
		Gate: c.Facts.Gate,
		Counts: configCounts{
			Levels: n.Levels, Columns: n.Columns, Labels: n.Labels, Requirements: n.Requirements,
			Checks: n.Checks, Links: n.Links, Sections: n.Sections,
		},
	}
}

// encode is e's line as the log chose chose writes it.
func encode(e Event, chose stateHome) ([]byte, error) {
	l := line{
		CommandLog: stateHomeLineOf(chose),
		Event:      "lit2 " + e.Command.Name.String(),
		TraceID:    e.Trace.String(),
		Service:    "lit2",
		StartedAt:  e.Started.UTC().Format(time.RFC3339Nano),
		DurationMS: float64(e.Duration) / float64(time.Millisecond),
		ExitCode:   cli.ExitCode(e.Outcome()),
		Version:    e.Version,
		Command:    commandFacts{Paths: append([]cli.PathText{}, e.Command.Paths...)},
		Counts:     counts{Paths: len(e.Command.Paths), Values: e.Command.Values},
		Config:     configBlock(e.Config),
		Store:      storeBlock(openingOf(e.Place), e.Store),
		Replay:     replayBlock(e.Store.Replays),
		Verbs:      verbsBlock(e.Verbs, e.Store.Landed()),
		Policy:     policyBlock(e.Policy),
		Git:        gitBlock(e.Git),
		Place:      placeLine(e.Place),
	}
	switch end := e.Ending.(type) {
	case Succeeded:
		l.Outcome = "ok"
	case Failed:
		l.Outcome, l.Reason, l.Error = end.Failure.Class().String(), end.Failure.Reason(), end.Failure.Error()
		l.Stack = string(stackOf(e.Outcome()))
		l.ErrorLineDelivery, l.ErrorLineWhy, l.ErrorLineStack = delivery(end.Line)
	default:
		panic(fmt.Sprintf("command: %T is not an Ending", e.Ending))
	}
	switch a := AgentOf(e.LitAgent).(type) {
	case events.Labeled:
		l.Agent = a.String()
	case events.Unlabeled:
		l.AgentUnlabeled = unlabeled(e.LitAgent)
	}
	b, err := json.Marshal(l)
	if err != nil {
		return nil, fmt.Errorf("encoding the command event: %w", err)
	}
	return b, nil
}

// placeLine is how far a run got in reading its place, as the line spells
// it: unread; a checkout found, its identity unread; or the place it read.
func placeLine(w LocationState) any {
	switch w := w.(type) {
	case LocationUnread:
		return unreadLine{}
	case AtCheckout:
		return inCheckoutLine{checkoutLineOf(w.Checkout, unreadLine{})}
	case InCheckout:
		return inCheckoutLine{checkoutLineOf(w.Checkout, identityLine(w.Identity, w.Checkout))}
	case NoCheckout:
		return noCheckoutLine{dirLine(w)}
	case Unlocatable:
		return unlocatableLine{dirErrorLine{w.Dir, w.Err.Error()}}
	}
	panic(fmt.Sprintf("command: %T is not a LocationState", w))
}

func checkoutLineOf(c git.Checkout, identity any) checkoutLine {
	return checkoutLine{WorkTree: c.WorkTree, GitDir: c.GitDir, CommonDir: c.CommonDir, ObjectFormat: c.Format.String(), Identity: identity}
}

// openingOf is what a run that got as far as w opened: what a place it
// read opens, and no store where it ended before reading one.
func openingOf(w LocationState) Opening {
	switch w := w.(type) {
	case LocationUnread:
		return NoStore{Why: errors.New("the run ended before git located the checkout")}
	case AtCheckout:
		return NoStore{Why: errors.New("the run ended before its checkout's identity was read")}
	case InCheckout:
		return OpeningAt(w)
	case NoCheckout:
		return OpeningAt(w)
	case Unlocatable:
		return OpeningAt(w)
	}
	panic(fmt.Sprintf("command: %T is not a LocationState", w))
}

// identityLine is the writer and its principal as did:key, or the paths
// missing, or the path that does not read and why; never the key's seed,
// which no Key prints.
func identityLine(id Identity, c git.Checkout) any {
	switch id := id.(type) {
	case Minted:
		return mintedLine{Checkout: id.Checkout.String(), Principal: id.Key.Principal().String()}
	case Unminted:
		return unmintedLine{id.Paths(c)}
	case Unreadable:
		return unreadableLine{pathErrorLine{PathOf(id.File, c), id.Err.Error()}}
	}
	panic(fmt.Sprintf("command: %T is not an Identity", id))
}

// The place and the identity as the line spells them: one struct per
// variant, keyed by the variant's wire name, so the shape has one typed
// source.
type (
	inCheckoutLine struct {
		Checkout checkoutLine `json:"checkout"`
	}
	noCheckoutLine struct {
		Outside dirLine `json:"outside"`
	}
	unreadLine struct {
		Unread struct{} `json:"unread"`
	}
	unlocatableLine struct {
		Unlocatable dirErrorLine `json:"unlocatable"`
	}
	mintedLine struct {
		Checkout  string `json:"checkout"`
		Principal string `json:"principal"`
	}
	unmintedLine struct {
		Unminted []string `json:"unminted"`
	}
	unreadableLine struct {
		Unreadable pathErrorLine `json:"unreadable"`
	}

	checkoutLine struct {
		WorkTree     string `json:"work_tree"`
		GitDir       string `json:"git_dir"`
		CommonDir    string `json:"common_dir"`
		ObjectFormat string `json:"object_format"`
		Identity     any    `json:"identity"`
	}
	dirLine struct {
		Dir string `json:"dir"`
	}
	dirErrorLine struct {
		Dir   string `json:"dir"`
		Error string `json:"error"`
	}
	pathErrorLine struct {
		Path  string `json:"path"`
		Error string `json:"error"`
	}
)

// delivery is what became of a failure's error line, as the line spells
// it: delivered; refused, and why; or a report that panicked, with the panic
// and its stack.
func delivery(d Delivery) (status, why, stack string) {
	switch d := d.(type) {
	case Delivered:
		return "delivered", "", ""
	case Refused:
		return "refused", d.Why.Error(), ""
	case ErrorWritePanicked:
		return "error_write_panicked", d.Cause.Error(), string(d.Cause.Stack())
	}
	panic(fmt.Sprintf("command: %T is not a Delivery", d))
}

// unlabeled is why a run LIT_AGENT, v, left unlabeled has no agent: v
// unset, or set to a value that labels nothing.
func unlabeled(v Variable) string {
	switch v := v.(type) {
	case Unset:
		return "unset"
	case Set:
		return fmt.Sprintf("set to %q", v.Value)
	}
	panic(fmt.Sprintf("command: %T is not a Variable", v))
}
