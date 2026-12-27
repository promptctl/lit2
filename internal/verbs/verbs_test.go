package verbs_test

import (
	"bytes"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/promptctl/lit2/internal/address"
	"github.com/promptctl/lit2/internal/config"
	"github.com/promptctl/lit2/internal/evaluate"
	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/git"
	"github.com/promptctl/lit2/internal/replay"
	"github.com/promptctl/lit2/internal/replay/replaytest"
	"github.com/promptctl/lit2/internal/store"
	"github.com/promptctl/lit2/internal/verbs"
)

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

var (
	registry = replay.NewRegistry(replay.BuiltinKinds()...)
	env      = must(replay.NewEnv(registry, events.NewSuites(events.Ed25519()), 1))
	key      = must(events.NewKey(bytes.NewReader(bytes.Repeat([]byte{1}, 32))))
	// baseState is a store key baseState, the state every test writes onto
	baseState = replaytest.ActivePolicy(env, key.Signer())
	running   = must(config.ReadReaderVersion("v0.4.0"))
	ref       = must(git.ParseObjectID(git.SHA1, "2e65efe2a145dda7ee51d1741299f848e5bf752e"))

	// one and two are two checkouts writing one store
	one, two = store.CheckoutID{1}, store.CheckoutID{2}
)

// profile is a configuration of two levels, a story and a feature homed
// in unfiled, one label, and three columns, with more TOML after it.
func profile(more string) string {
	return `prefix = "lit"
claim_ttl = "6h"
labels = ["ready"]

[levels.1]
name = "story"

[levels.2]
name = "feature"
default_parent = "unfiled"

[columns.backlog]
initial = true
next = ["plan"]

[columns.plan]
next = ["done"]

[columns.done]
terminal = true
` + more
}

// book is one store's state under one schema, which tests write to as
// either checkout, having read any state they kept.
type book struct {
	t       *testing.T
	schema  config.Schema
	st      replay.State
	entropy *rand.ChaCha8
	created events.ItemID // the last item a command created
}

func newBook(t *testing.T, toml string) *book {
	t.Helper()
	s, err := config.Parse([]byte(toml), "fixture", running)
	if err != nil {
		t.Fatal(err)
	}
	return &book{t: t, schema: s, st: baseState, entropy: rand.NewChaCha8([32]byte{'v'})}
}

func (b *book) world(st replay.State) verbs.Context {
	return verbs.Context{View: evaluate.Of(st, b.schema, time.Date(2026, time.November, 17, 9, 0, 0, 0, time.UTC)), Me: key.Principal()}
}

// mint mints ds as w, having read seen, and replays them onto the book.
func (b *book) mint(w store.CheckoutID, seen replay.State, ds []events.Draft) []events.Event {
	b.t.Helper()
	m, err := events.Mint(events.Context{Writer: w, Agent: events.Unlabeled{}, ConfigRef: ref, Policy: seen.Cites(),
		Frontier: seen.Frontier(), Known: seen.Known(), Now: time.Date(2026, time.November, 17, 9, 0, 0, 0, time.UTC)},
		events.NewDrafts(ds[0], ds[1:]...), key.Signer(), b.entropy)
	if err != nil {
		b.t.Fatal(err)
	}
	b.st = replay.Extend(env, b.st, m.Events).State
	for _, e := range m.Events {
		if n, ok := e.Header().Target().(events.NewItem); ok {
			b.created = n.ID
		}
	}
	return m.Events
}

// as runs verb on ops as w, having read seen: it compiles against seen,
// mints onto the book, is evaluated by the gate on the state it replays onto,
// and is the echo.
func (b *book) as(w store.CheckoutID, seen replay.State, verb verbs.Verb, ops ...verbs.Operand) string {
	b.t.Helper()
	c, minted, no, refused := b.run(w, seen, verb, ops)
	if refused {
		b.t.Fatalf("%s %+v refused: %s: %v", verb, ops, no.Reason, no.Err())
	}
	if minted == nil {
		return ""
	}
	return verbs.Echo(b.world(b.st), c, minted)
}

// run is a command as root runs it: compiled, minted and gated. A refused
// command leaves the book as it was and is its refusal.
func (b *book) run(w store.CheckoutID, seen replay.State, verb verbs.Verb, ops []verbs.Operand) (verbs.Compiled, []events.Event, verbs.Refused, bool) {
	b.t.Helper()
	c := verbs.Compile(b.world(seen), verb, ops, func() (string, error) { return "", nil })
	if no, refused := c.Refusal(); refused {
		return c, nil, no, true
	}
	if len(c.Drafts) == 0 {
		return c, nil, verbs.Refused{}, false
	}
	before := b.st
	minted := b.mint(w, seen, c.Drafts)
	// evaluated on the writer's state its own events replay onto, as the root evaluates
	_, c, _ = verbs.ValidateEvents(env, b.world(seen), c, minted)
	if no, refused := c.Refusal(); refused {
		b.st = before
		if len(c.Drafts) != 0 {
			b.t.Errorf("%s %+v was refused and drafted %d", verb, ops, len(c.Drafts))
		}
		return c, nil, no, true
	}
	return c, minted, verbs.Refused{}, false
}

// do runs verb on ops as one, having read everything.
func (b *book) do(verb verbs.Verb, ops ...verbs.Operand) string {
	b.t.Helper()
	return b.as(one, b.st, verb, ops...)
}

// refused is the reason verb on ops is refused, failing t when it is not.
func (b *book) refused(verb verbs.Verb, ops ...verbs.Operand) string {
	b.t.Helper()
	return b.refusal(verb, ops...).Reason
}

// refusal is the refusal verb on ops is refused with, failing t when it is
// not.
func (b *book) refusal(verb verbs.Verb, ops ...verbs.Operand) verbs.Refused {
	b.t.Helper()
	_, _, no, refused := b.run(one, b.st, verb, ops)
	if !refused {
		b.t.Fatalf("%s %+v was not refused", verb, ops)
	}
	return no
}

// refusedAs is the message of the refusal verb on ops is refused with,
// failing t unless it is refused for reason.
func (b *book) refusedAs(reason string, verb verbs.Verb, ops ...verbs.Operand) string {
	b.t.Helper()
	no := b.refusal(verb, ops...)
	if no.Reason != reason {
		b.t.Fatalf("%s %+v is refused as %s: %v; want %s", verb, ops, no.Reason, no.Err(), reason)
	}
	return no.Err().Error()
}

func (b *book) get(path string) string {
	b.t.Helper()
	g := verbs.Get(b.world(b.st), []string{path})
	if no, refused := g.Refusal(); refused {
		b.t.Fatalf("get %s refused: %s: %v", path, no.Reason, no.Err())
	}
	return g.Out
}

// under is a story minted below parent with no gate, as another writer
// under another version could have filed it, by its path.
func under(b *book, parent string) string {
	b.t.Helper()
	a, r := address.Parse(b.world(b.st).View, parent)
	if r != nil {
		b.t.Fatal(r)
	}
	b.mint(one, b.st, []events.Draft{events.CreateItem{Payload: events.ItemCreate{Place: events.BelowParent{Parent: a.Node.(address.Item).ID}}}})
	return events.Render(b.schema.Prefix(), b.created, b.st.Path(b.created))
}

func op(path, value string) verbs.Operand { return verbs.Operand{Path: path, Value: value} }

// filed is the id an echo's first line creates.
func filed(t *testing.T, echo string) string {
	t.Helper()
	first, _, _ := strings.Cut(echo, "\n")
	id, ok := strings.CutPrefix(first, "+ ")
	if !ok {
		t.Fatalf("the echo %q creates nothing first", echo)
	}
	return id
}

// TestReplacesRetiresOnlyObservedWrites: two concurrent titles conflict; a
// write that read one of them replaces that one and still conflicts with
// the other; a write that read both settles it.
func TestReplacesRetiresOnlyObservedWrites(t *testing.T) {
	b := newBook(t, profile(""))
	id := filed(t, b.do(verbs.Add, op("unfiled/children", "{title: a}")))
	s0 := b.st
	b.as(one, s0, verbs.Set, op(id+"/title", "b"))
	s1 := b.st
	b.as(two, s0, verbs.Set, op(id+"/title", "c"))
	both := func(x, y string) bool {
		got := b.get(id + "/title")
		return got == id+"/title\t"+x+"\n"+id+"/title\t"+y+"\n" || got == id+"/title\t"+y+"\n"+id+"/title\t"+x+"\n"
	}
	if !both("b", "c") {
		t.Fatalf("two concurrent titles read %q; want both", b.get(id+"/title"))
	}
	echo := b.as(one, s1, verbs.Set, op(id+"/title", "d"))
	if echo != id+"/title \"b\" → \"d\"\n" {
		t.Errorf("a write over b alone echoes %q", echo)
	}
	if !both("c", "d") {
		t.Errorf("a write that read only b reads %q; want c still beside d", b.get(id+"/title"))
	}
	if echo := b.do(verbs.Set, op(id+"/title", "e")); !strings.Contains(echo, " | ") {
		t.Errorf("a write over a conflict echoes %q; want both values before it", echo)
	}
	if got := b.get(id + "/title"); got != "e\n" {
		t.Errorf("a write that read both reads %q; want e alone", got)
	}
}

// TestTwoEqualLiveWritesAreBothRetired: the same title written
// concurrently is two live writes, so writing it again is not a no-op,
// and after it one write is live.
func TestTwoEqualLiveWritesAreBothRetired(t *testing.T) {
	b := newBook(t, profile(""))
	id := filed(t, b.do(verbs.Add, op("unfiled/children", "{title: a}")))
	s0 := b.st
	b.as(one, s0, verbs.Set, op(id+"/title", "x"))
	b.as(two, s0, verbs.Set, op(id+"/title", "x"))
	if b.do(verbs.Set, op(id+"/title", "x")) == "" {
		t.Fatal("rewriting a value two writes hold drafted nothing")
	}
	if b.do(verbs.Set, op(id+"/title", "x")) != "" {
		t.Error("after one write over both, the same value drafts again")
	}
}

// TestAStatusUnderAnAliasReadsByItsColumn: a status recorded under a name
// the column now carries as an alias reads by the column's name, and a
// write may name the alias.
func TestAStatusUnderAnAliasReadsByItsColumn(t *testing.T) {
	b := newBook(t, strings.Replace(profile(""), "[columns.plan]\nnext = [\"done\"]", "[columns.plan]\nnext = [\"done\"]\naliases = [\"doing\"]", 1))
	feature := filed(t, b.do(verbs.Add, op("unfiled/children", "{title: f}")))
	story := filed(t, b.do(verbs.Add, op(feature+"/children", "{title: s}")))
	b.mint(one, b.st, []events.Draft{events.Action{Target: events.Item{ID: b.created},
		Payload: events.Transition{From: events.MustName("backlog"), To: events.MustName("doing")}}})
	if got := b.get(story + "/status"); got != "plan\n" {
		t.Errorf("a status recorded as doing reads %q; want plan", got)
	}
	if echo := b.do(verbs.Set, op(story+"/status", "done")); echo != story+"/status plan → done\n" {
		t.Errorf("set status echoes %q", echo)
	}
	other := filed(t, b.do(verbs.Add, op(feature+"/children", "{title: o}")))
	if echo := b.do(verbs.Set, op(other+"/status", "doing")); echo != other+"/status backlog → plan\n" {
		t.Errorf("set status by its alias echoes %q", echo)
	}
}

// TestATemplateTheCompileRefusesIsTheTemplates: a template's column that
// the graph does not hold refuses the create, as the template's; a key
// given in the value is written in its place.
func TestATemplateTheCompileRefusesIsTheTemplates(t *testing.T) {
	b := newBook(t, profile("\n[levels.1.template]\nstatus = \"nope\"\n"))
	feature := filed(t, b.do(verbs.Add, op("unfiled/children", "{title: f}")))
	if r := b.refused(verbs.Add, op(feature+"/children", "{title: s}")); r != "template" {
		t.Errorf("a template status no column holds is refused as %s; want template", r)
	}
	if echo := b.do(verbs.Add, op(feature+"/children", "{title: s, status: plan}")); !strings.Contains(echo, "/status = plan\n") || strings.Contains(echo, "(template)") {
		t.Errorf("a key given over the template echoes %q", echo)
	}
}

// TestAGraphTheAncestryBreaksIsTheConfigurations: a section that adds a
// second initial column refuses, as configuration, a leaf filed under it,
// which has no one column to arrive in, and a status write there.
func TestAGraphTheAncestryBreaksIsTheConfigurations(t *testing.T) {
	b := newBook(t, profile("\n[nodes.unfiled.columns.intake]\ninitial = true\nnext = [\"done\"]\n"))
	feature := filed(t, b.do(verbs.Add, op("unfiled/children", "{title: f}")))
	if r := b.refused(verbs.Add, op(feature+"/children", "{title: s}")); r != "configuration" {
		t.Errorf("a leaf filed under a broken graph is refused as %s; want configuration", r)
	}
	story := under(b, feature)
	if r := b.refused(verbs.Set, op(story+"/status", "plan")); r != "configuration" {
		t.Errorf("a status under a broken graph is refused as %s; want configuration", r)
	}
}

// TestExistingUndeclaredMemberIsRemovable: a label stored but no longer
// declared is removed by name; a name neither stored nor declared is
// refused as a value; a declared one not stored is a no-op.
func TestExistingUndeclaredMemberIsRemovable(t *testing.T) {
	b := newBook(t, profile(""))
	id := filed(t, b.do(verbs.Add, op("unfiled/children", "{title: f}")))
	b.mint(one, b.st, []events.Draft{events.Action{Target: events.Item{ID: b.created},
		Payload: events.MemberAdd{Field: events.MustName("labels"), Member: events.MustName("legacy")}}})
	if got := b.get(id + "/labels"); got != "legacy\n" {
		t.Fatalf("the stored label reads %q", got)
	}
	if echo := b.do(verbs.Rm, op(id+"/labels/legacy", "")); echo != "- "+id+"/labels/legacy\n" {
		t.Errorf("rm of a stored undeclared label echoes %q; want %q", echo, "- "+id+"/labels/legacy\n")
	}
	if r := b.refused(verbs.Rm, op(id+"/labels/legasy", "")); r != "value" {
		t.Errorf("rm of a typo is refused as %s; want value", r)
	}
	if b.do(verbs.Rm, op(id+"/labels/ready", "")) != "" {
		t.Error("rm of a declared label not stored drafted")
	}
}

// twoLabels is the profile with two labels declared.
func twoLabels() string {
	return strings.Replace(profile(""), `labels = ["ready"]`, `labels = ["ready", "external"]`, 1)
}

// TestSetMakesASetHoldExactlyItsValue: set on a set adds each member it
// names and removes each it does not, and an empty list empties it.
func TestSetMakesASetHoldExactlyItsValue(t *testing.T) {
	b := newBook(t, twoLabels())
	id := filed(t, b.do(verbs.Add, op("unfiled/children", "{title: f}")))
	b.do(verbs.Add, op(id+"/labels", "ready"))
	if echo := b.do(verbs.Set, op(id+"/labels", "external")); echo != "+ "+id+"/labels/external\n- "+id+"/labels/ready\n" {
		t.Errorf("set labels echoes %q", echo)
	}
	if got := b.get(id + "/labels"); got != "external\n" {
		t.Errorf("after set the labels read %q; want external alone", got)
	}
	if b.do(verbs.Set, op(id+"/labels", "[external]")) != "" {
		t.Error("setting the members a set holds drafted")
	}
	b.do(verbs.Set, op(id+"/labels", "[]"))
	if got := b.get(id + "/labels"); got != "" {
		t.Errorf("after set to [] the labels read %q; want none", got)
	}
}

// TestStandardInputIsOneMemberPerLineForASet: `-` on a set reads a member
// from each line.
func TestStandardInputIsOneMemberPerLineForASet(t *testing.T) {
	b := newBook(t, twoLabels())
	id := filed(t, b.do(verbs.Add, op("unfiled/children", "{title: f}")))
	c := verbs.Compile(b.world(b.st), verbs.Add, []verbs.Operand{op(id+"/labels", verbs.Stdin)}, func() (string, error) { return "ready\nexternal\n", nil })
	if no, refused := c.Refusal(); refused {
		t.Fatalf("labels from standard input refused: %v", no.Err())
	}
	b.mint(one, b.st, c.Drafts)
	if got := b.get(id + "/labels"); got != id+"/labels\tready\n"+id+"/labels\texternal\n" && got != id+"/labels\texternal\n"+id+"/labels\tready\n" {
		t.Errorf("labels from standard input read %q; want both", got)
	}
}

// TestASetWrittenWholeMeetsItsMembers: a set replaced and a member of it
// written in one command is the set written twice.
func TestASetWrittenWholeMeetsItsMembers(t *testing.T) {
	b := newBook(t, twoLabels())
	id := filed(t, b.do(verbs.Add, op("unfiled/children", "{title: f}")))
	if r := b.refused(verbs.Set, op(id+"/labels", "[]"), op(id+"/labels", "ready")); r != "twice" {
		t.Errorf("set twice on a set is refused as %s; want twice", r)
	}
}

// TestAnEmptyTemplateSetFillsNothing: a template that gives a set no
// members files the item with none.
func TestAnEmptyTemplateSetFillsNothing(t *testing.T) {
	b := newBook(t, twoLabels()+"\n[levels.2.template]\nlabels = []\n")
	id := filed(t, b.do(verbs.Add, op("unfiled/children", "{title: f}")))
	if got := b.get(id + "/labels"); got != "" {
		t.Errorf("an empty template set reads %q", got)
	}
}

// TestStatusWithInvalidConfigurationIsRefusedOnRead: get of a status
// under a broken graph is refused as configuration, as a write is.
func TestStatusWithInvalidConfigurationIsRefusedOnRead(t *testing.T) {
	b := newBook(t, profile("\n[nodes.unfiled.columns.intake]\ninitial = true\nnext = [\"done\"]\n"))
	feature := filed(t, b.do(verbs.Add, op("unfiled/children", "{title: f}")))
	story := under(b, feature)
	for _, path := range []string{story + "/status", story} {
		g := verbs.Get(b.world(b.st), []string{path})
		if no, refused := g.Refusal(); !refused || no.Reason != "configuration" {
			t.Errorf("get %s under a broken graph: %+v; want refused as configuration", path, g.Operands)
		}
	}
}

// TestTwiceIsTheRepeatersOwn: an operand refused for itself claims
// nothing, so the next operand's result is its own; two that both read
// standard input refuse the second as twice.
func TestTwiceIsTheRepeatersOwn(t *testing.T) {
	b := newBook(t, profile(""))
	a := filed(t, b.do(verbs.Add, op("unfiled/children", "{title: a}")))
	c := filed(t, b.do(verbs.Add, op("unfiled/children", "{title: c}")))
	in := func() (string, error) { return "new", nil }
	got := verbs.Compile(b.world(b.st), verbs.Set, []verbs.Operand{op(a+"/nope", verbs.Stdin), op(c+"/title", verbs.Stdin)}, in)
	if _, ok := got.Operands[1].(verbs.Accepted); !ok {
		t.Errorf("after a refused operand, the next is %+v; want accepted", got.Operands[1])
	}
	got = verbs.Compile(b.world(b.st), verbs.Set, []verbs.Operand{op(a+"/title", verbs.Stdin), op(c+"/title", verbs.Stdin)}, in)
	if r, ok := got.Operands[1].(verbs.Refused); !ok || r.Reason != "twice" {
		t.Errorf("a second read of standard input is %+v; want twice", got.Operands[1])
	}
	if len(got.Drafts) != 0 {
		t.Errorf("a refused command drafted %d", len(got.Drafts))
	}
}

// TestARemovedCommentMeetsNoTest: a requirement whose test reads comments
// holds while a comment stands and is unmet once rm removes it, though get
// still lists it marked deleted.
func TestARemovedCommentMeetsNoTest(t *testing.T) {
	b := newBook(t, strings.Replace(profile(""), "[columns.done]\nterminal = true\n", "[columns.done]\nterminal = true\nentry = [{ test = \"comments\", severity = \"error\" }]\n", 1))
	feature := filed(t, b.do(verbs.Add, op("unfiled/children", "{title: f}")))
	id := filed(t, b.do(verbs.Add, op(feature+"/children", "{title: s}")))
	b.do(verbs.Set, op(id+"/status", "plan"))
	note := strings.TrimPrefix(strings.TrimSuffix(b.do(verbs.Add, op(id+"/comments", "seen")), "\n"), "+ ")
	b.do(verbs.Rm, op(note, ""))
	if got := b.refusedAs("gate", verbs.Set, op(id+"/status", "done")); !strings.Contains(got, "comments  found (none)") {
		t.Errorf("gate over a removed comment = %q; want comments unmet", got)
	}
	if got := b.get(id + "/comments"); !strings.HasPrefix(got, "(deleted) ") {
		t.Errorf("the removed comment lists as %q; want it listed, marked", got)
	}
}
