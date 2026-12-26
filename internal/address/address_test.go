package address_test

import (
	"bytes"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/promptctl/lit2/internal/address"
	"github.com/promptctl/lit2/internal/assets"
	"github.com/promptctl/lit2/internal/config"
	"github.com/promptctl/lit2/internal/evaluate"
	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/field"
	"github.com/promptctl/lit2/internal/replay"
)

var schema = must(config.Load(assets.DefaultWorkspace.Bytes(), running))

// parse is text parsed against s under sc, as a verb's view reads it.
func parse(s replay.State, sc config.Schema, text string) (address.Address, address.Refusal) {
	return address.Parse(evaluate.Of(s, sc, time.Time{}), text)
}

func comment(of events.ItemID) events.Draft {
	return events.CreateElement{Of: of, Payload: events.CommentAdd{Body: events.SealPlain("note")}}
}

func made2(e events.Event) events.NewElement { return e.Header().Target().(events.NewElement) }

// TestEveryPathFormNamesItsNode: the root, a default_parent container, an item by its full id
// or its segments, a field, a slashed field, a member and a comment each
// parse to what they name, rendered canonically.
func TestEveryPathFormNamesItsNode(t *testing.T) {
	s := baseState
	s, ev := mint(t, s, s, 0xa, top(2), [16]byte{0x10})
	feature := made(ev)
	s, ec := mint(t, s, s, 0xa, comment(feature.ID), [16]byte{0x30})
	note := made2(ec)
	two := must(events.ParseLevel(2))
	seg := feature.Segment().String()
	for _, c := range []struct {
		text, canon string
		place       field.Place
	}{
		{"/", "/", field.Root{}},
		{"/children", "/children", field.Root{}},
		{"unfiled", "unfiled", field.DefaultParent{Level: two}},
		{"unfiled/children", "unfiled/children", field.DefaultParent{Level: two}},
		{"lit-" + seg, "lit-" + seg, field.Node{Level: two}},
		{feature.ID.String() + "/title", "lit-" + seg + "/title", field.Node{Level: two}},
		{"/policy/threshold", "/policy/threshold", field.Root{}},
		{seg + "/blockers", "lit-" + seg + "/blockers", field.Node{Level: two}},
		{seg + "/labels/ready", "lit-" + seg + "/labels/ready", field.Node{Level: two}},
		{seg + "/comments", "lit-" + seg + "/comments", field.Node{Level: two}},
		{seg + "/comments/" + note.Segment().String(), "lit-" + seg + "/comments/" + note.Segment().String(), field.Comment{}},
		{seg + "/comments/" + note.ID.String(), "lit-" + seg + "/comments/" + note.Segment().String(), field.Comment{}},
		{seg + "/comments/" + note.Segment().String() + "/body", "lit-" + seg + "/comments/" + note.Segment().String() + "/body", field.Comment{}},
		{seg + "/comments/" + note.ID.String() + "/deleted", "lit-" + seg + "/comments/" + note.Segment().String() + "/deleted", field.Comment{}},
		{seg + "/ready", "lit-" + seg + "/ready", field.Node{Level: two}},
	} {
		a, r := parse(s, schema, c.text)
		if r != nil {
			t.Errorf("%s: %v", c.text, r)
			continue
		}
		if a.String() != c.canon || a.Place != c.place {
			t.Errorf("%s = %s at %#v; want %s at %#v", c.text, a, a.Place, c.canon, c.place)
		}
	}
	if a, r := parse(s, schema, seg+"/comments/"+note.Segment().String()); r != nil || a.Node != (address.Element{Of: feature.ID, ID: note.ID, Rendered: "lit-" + seg + "/comments/" + note.Segment().String()}) {
		t.Errorf("a comment's path names %#v, %v; want the comment, a node", a.Node, r)
	}
	if a, r := parse(s, schema, seg+"/ready"); r != nil || !isCheck(a) {
		t.Errorf("%s/ready = %#v, %v; want the check row", seg, a.Target, r)
	}
}

func isCheck(a address.Address) bool {
	f, ok := a.Target.(address.Field)
	if !ok {
		return false
	}
	_, ok = f.Row.(config.CheckRow)
	return ok
}

// TestAPrincipalNotAMemberNamesNoMember: /members/<did> names a member, so
// the owner's did:key resolves and a principal the policy does not hold
// names nothing.
func TestAPrincipalNotAMemberNamesNoMember(t *testing.T) {
	stranger := must(events.NewKey(bytes.NewReader(bytes.Repeat([]byte{2}, 32)))).Principal().String()
	if _, r := parse(baseState, schema, "/members/"+key.Principal().String()); r != nil {
		t.Fatalf("control: the owner's /members entry is refused: %v", r)
	}
	var none address.NotFound
	if _, r := parse(baseState, schema, "/members/"+stranger); !errors.As(r, &none) || none.ID != stranger {
		t.Errorf("a stranger's /members entry is %v; want it not found, naming the stranger", r)
	}
}

// TestInvalidPathsReturnTypedRefusals: each refusal carries its own reason,
// and an unknown field lists the rows the place has, which are the rows
// help prints there.
func TestInvalidPathsReturnTypedRefusals(t *testing.T) {
	s := baseState
	s, ev := mint(t, s, s, 0xa, top(2), [16]byte{0x10})
	seg := made(ev).Segment().String()
	s, ec := mint(t, s, s, 0xa, comment(made(ev).ID), [16]byte{0x30})
	noteSeg := made2(ec).Segment().String()
	note := seg + "/comments/" + noteSeg
	// the shape refusals, each beside a control that differs only in the
	// refused step, so a removed refusal or broken setup fails its row
	for _, tc := range []struct {
		text, control string
		want          error
	}{
		{"", "/", address.ErrEmptyPath},
		{seg + "/", seg, address.ErrEmptyStep},
		{seg + "/title/", seg + "/title", address.ErrEmptyStep},
		{seg + "/labels/", seg + "/labels", address.ErrEmptyStep},
		{note + "/", note, address.ErrEmptyStep},
		{seg + "//title", seg + "/title", address.ErrEmptyStep},
		{note + "//body", note + "/body", address.ErrEmptyStep},
		{seg + "/comments/Not.A", note, address.ErrSegments},
		{note + "." + noteSeg, note, address.ErrSegments},
		{seg + "/comments/zzz-" + noteSeg, note, address.ErrPrefixedElement},
	} {
		if _, r := parse(s, schema, tc.control); r != nil {
			t.Errorf("control %q refused: %v", tc.control, r)
		}
		_, r := parse(s, schema, tc.text)
		var syntax address.Syntax
		if !errors.As(r, &syntax) || !errors.Is(r, tc.want) || r.Reason() != "syntax" {
			t.Errorf("%q refused with %v; want a syntax refusal, %v", tc.text, r, tc.want)
		}
	}
	// every other refusal, identified by its type and then its wire reason;
	// seg/title is the control every row's setup shares
	if _, r := parse(s, schema, seg+"/title"); r != nil {
		t.Fatalf("control %s/title refused: %v", seg, r)
	}
	syntax := func() any { return new(address.Syntax) }
	notFound := func() any { return new(address.NotFound) }
	unknownField := func() any { return new(address.UnknownField) }
	notOnLevel := func() any { return new(address.NotOnLevel) }
	noElement := func() any { return new(address.NoElement) }
	for text, want := range map[string]struct {
		as     func() any
		reason string
	}{
		"Not An Id":             {syntax, "syntax"},
		"zzz":                   {notFound, "not_found"},
		seg + "/nope":           {unknownField, "unknown_field"},
		seg + "/status":         {notOnLevel, "not_on_level"},
		"/title":                {notOnLevel, "not_on_level"},
		seg + "/title/x":        {noElement, "names_no_element"},
		seg + "/children/x":     {noElement, "names_no_element"},
		seg + "/comments/zzz":   {notFound, "not_found"},
		seg + "/labels/Not A":   {syntax, "syntax"},
		seg + "/ready/x":        {noElement, "names_no_element"},
		seg + "/labels/ready/x": {noElement, "names_no_element"},
		"unfiled/description":   {notOnLevel, "not_on_level"},
		note + "/nope":          {unknownField, "unknown_field"},
		note + "/title":         {notOnLevel, "not_on_level"},
		note + "/body/x":        {noElement, "names_no_element"},
		"/status/reason":        {notOnLevel, "not_on_level"},
		note + "/status/reason": {notOnLevel, "not_on_level"},
		seg + "/status/x":       {notOnLevel, "not_on_level"},
	} {
		_, r := parse(s, schema, text)
		if target := want.as(); !errors.As(r, target) || r.Reason() != want.reason {
			t.Errorf("%q refused with %v; want %T, %s", text, r, target, want.reason)
		}
	}
	_, r := parse(s, schema, seg+"/nope")
	var unknown address.UnknownField
	if !errors.As(r, &unknown) {
		t.Fatalf("nope = %v", r)
	}
	var want []field.Path
	for _, row := range schema.Table().Rows(field.Node{Level: must(events.ParseLevel(2))}) {
		want = append(want, row.Path())
	}
	if !slices.Equal(unknown.Known, want) {
		t.Errorf("an unknown field lists %v; want the place's rows %v", unknown.Known, want)
	}
}

// TestAnAmbiguousCommentListsBoth: two writers offline can fix one segment
// for two comments of one item, as for two items, and it names neither.
func TestAnAmbiguousCommentListsBoth(t *testing.T) {
	s := baseState
	s, ev := mint(t, s, s, 0xa, top(2), [16]byte{0x10})
	feature := made(ev)
	view := s
	s, ea := mint(t, s, view, 0xa, comment(feature.ID), [16]byte{0, 0, 1})
	s, eb := mint(t, s, view, 0xb, comment(feature.ID), [16]byte{0, 0, 2})
	a, b := made2(ea), made2(eb)
	if a.Segment() != b.Segment() {
		t.Fatalf("the comments fixed %s and %s; the test wants one", a.Segment(), b.Segment())
	}
	_, r := parse(s, schema, feature.Segment().String()+"/comments/"+a.Segment().String())
	var amb address.Ambiguous
	if !errors.As(r, &amb) || !slices.Equal(amb.Candidates, []string{a.ID.String(), b.ID.String()}) {
		t.Errorf("the shared segment = %v; want both comments listed", r)
	}
}

// TestAnItemReplayCannotPlaceIsUnplaced: a fact about an id nothing
// created reads Orphaned, so it has no place and no fields.
func TestAnItemReplayCannotPlaceIsUnplaced(t *testing.T) {
	s := baseState
	ghost := must(events.ParseItemID("g0000000000000000000000000"))
	forged := events.CreateItem{Payload: events.ItemCreate{Place: events.BelowParent{Parent: ghost}}}
	s, ec := mint(t, s, s, 0xa, forged, [16]byte{0x20})
	_, r := parse(s, schema, made(ec).ID.String())
	var unplaced address.Unplaced
	if !errors.As(r, &unplaced) || r.Reason() != "unplaced" {
		t.Errorf("an orphan = %v; want unplaced", r)
	}
}

// TestADeclaredFieldIsAddressable: a field a workspace version declares is
// a path with no code change.
func TestADeclaredFieldIsAddressable(t *testing.T) {
	text := []byte("prefix = \"lit\"\nclaim_ttl = \"6h\"\n[levels.1]\nname = \"story\"\n[levels.1.fields.points]\nkind = \"enum\"\nvalues = [\"1\", \"2\", \"3\", \"5\", \"8\"]\n[levels.2]\nname = \"feature\"\ndefault_parent = \"unfiled\"\n[columns.backlog]\ninitial = true\nnext = [\"done\"]\n[columns.done]\nterminal = true\n")
	declared := must(config.Parse(text, "workspace.toml", running))
	s := baseState
	s, ev := mint(t, s, s, 0xa, top(1), [16]byte{0x10})
	a, r := parse(s, declared, made(ev).Segment().String()+"/points")
	if r != nil {
		t.Fatal(r)
	}
	row := a.Target.(address.Field).Row.(config.FieldRow)
	if _, err := row.Decl.Kind.Parse("5"); err != nil {
		t.Errorf("points takes 5: %v", err)
	}
	// the row carries the enum the version declares, so its kind refuses a
	// value the declaration leaves out; 5, above, is the control
	if _, err := row.Decl.Kind.Parse("13"); !errors.Is(err, field.ErrNotOneOf) {
		t.Errorf("points takes 13: %v; want field.ErrNotOneOf, the version declares 1, 2, 3, 5, 8", err)
	}
}
