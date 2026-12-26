package verbs

import (
	"fmt"
	"slices"
	"strings"

	"github.com/promptctl/lit2/internal/evaluate"
	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/field"
	"github.com/promptctl/lit2/internal/replay"
)

// Change is what one write does, as the echo shows it. A compile function
// returns it beside its payloads and never renders it.
//
//sumtype:decl
type Change interface{ change() }

// Wrote is a register written: what it read before, what it reads after.
// EnvelopedText is whether its values are text, which the echo quotes.
type Wrote struct {
	TargetNode TargetNode
	Path       field.Path
	IsText     bool
	Before     []string
	After      string
	Source     Source
}

// Moved is a status written: a move from the column the subject reads to
// another, or into the same column with updated transition fields, which the
// gate evaluates once the command's events replay; each field the move carries
// is a Wrote beside it. Op is the operand that wrote it, and Gate holds
// the gate evaluation result.
type Moved struct {
	TargetNode TargetNode
	Path       field.Path
	From       evaluate.Column
	To         string
	Source     Source
	Op         int
	Gate       GateResult
}

// Added is a member added to a set.
type Added struct {
	TargetNode TargetNode
	Path       field.Path
	Member     string
	Source     Source
}

// Removed is a member removed from a set.
type Removed struct {
	TargetNode TargetNode
	Path       field.Path
	Member     string
}

// Commented is a comment created in the list at Path, by the draft that
// creates it, whose minted element names it.
type Commented struct {
	TargetNode TargetNode
	Path       field.Path
	Draft      int
}

// Filed is the Nth new item, by the draft that creates it, the
// container it is placed in, and the operand that filed it. A leaf's
// filing is its arrival in the initial column, which the gate evaluates into
// Gate.
type Filed struct {
	N      int
	Draft  int
	Parent string
	Op     int
	Gate   GateResult
}

func (Wrote) change()     {}
func (Moved) change()     {}
func (Added) change()     {}
func (Removed) change()   {}
func (Commented) change() {}
func (Filed) change()     {}

// compile is one write compiled by its shape's one function. Each reads
// the subject's facts and ancestry and never which kind of subject it is;
// what it writes over is named, for the twice pass, only for a node that
// exists, since what a create writes is new by construction.
func compile(w Context, wr write) ([]piece, []Change, []claim, *refusal) {
	// [LAW:single-enforcer] the one gate every write passes
	if no := field.Writable(wr.decl); no != nil {
		return nil, nil, nil, refuse(no.Reason(), "%s: %v", wr.path, no)
	}
	var pieces []piece
	var changes []Change
	var keys []claim
	var r *refusal
	switch wr.shape {
	case setOne:
		pieces, changes, r = one(w, wr)
		keys = []claim{{path: wr.path}}
	case addMember:
		var members []events.Name
		pieces, changes, members, r = add(wr)
		for _, m := range members {
			keys = append(keys, claim{path: wr.path, member: m.String()})
		}
	case rmMember:
		pieces, changes, r = remove(wr)
		keys = []claim{{path: wr.path, member: wr.value.(field.Scalar).Text}}
	case setMembers:
		pieces, changes, r = replace(wr)
		keys = []claim{{path: wr.path}}
	case addComment:
		pieces, changes, r = comment(wr)
		keys = nil
	case governSet, governAdd, governRm:
		// a governed write's claim is the policy's, whatever its subject
		return govern(w, wr)
	case addChild:
		panic("verbs: an add of children expands to creates and their writes, never one write")
	default:
		panic(fmt.Sprintf("verbs: shape %d compiles no write", wr.shape))
	}
	if r != nil {
		return nil, nil, nil, r
	}
	e, ok := wr.subject.At.(Existing)
	if !ok {
		return pieces, changes, nil, nil
	}
	for i := range keys {
		keys[i].who = e.At
	}
	return pieces, changes, keys, nil
}

// one sets a register. A status is a move, which move compiles; any other
// register a field.set, of text for text and of the canonical value
// otherwise. Replaces lists every live write of the register, so the write
// replaces what it read and leaves a write it did not read live beside
// it. A write that changes nothing, the field already reading exactly
// this value by at most one live write, drafts nothing.
func one(w Context, wr write) ([]piece, []Change, *refusal) {
	if _, column := wr.decl.Kind.(field.Column); column {
		return move(w, wr)
	}
	s, ok := wr.value.(field.Scalar)
	if !ok {
		return nil, nil, refuse("value", "%s holds one value", wr.path)
	}
	v, err := w.value(wr.decl.Kind, s.Text)
	if err != nil {
		return nil, nil, refuse("value", "%s: %v", wr.path, err)
	}
	canon := w.text(wr.decl.Kind, v)
	facts := wr.subject.Facts
	name := events.MustName(string(wr.path))
	live := facts.Live(name)
	before, _ := stored(w.Schema(), facts, wr.subject.In, wr.path, wr.decl) // no status, so nothing the configuration evaluates
	if len(before) == 1 && before[0] == canon && len(live) <= 1 {
		return nil, nil, nil
	}
	_, isText := v.(events.EnvelopedText)
	set := events.FieldSet{Field: name, Value: v, Replaces: live}
	return []piece{fact{set}}, []Change{Wrote{TargetNode: wr.subject.At, Path: wr.path, IsText: isText, Before: before, After: canon, Source: wr.source}}, nil
}

// move writes a status: a transition between the columns of the graph
// the subject is evaluated under, carrying the fields its value gives. A
// value that names the column the item reads and no fields keeps what
// its prior transition fields, so repeating the current column and fields changes
// nothing (or settles a conflicted register without re-entering); changing
// transition fields triggers a new arrival evaluated against entry requirements.
func move(w Context, wr write) ([]piece, []Change, *refusal) {
	to, given, r := destination(w, wr)
	if r != nil {
		return nil, nil, r
	}
	eff, err := evaluate.Effective(w.Schema(), wr.subject.In)
	if err != nil {
		return nil, nil, refuse("configuration", "%v", err)
	}
	col, ok := eff.Columns.Resolve(to)
	if !ok {
		return nil, nil, refuse("value", "%s is not a column this item can be in; the columns are %s", to, strings.Join(eff.Columns.Names(), ", "))
	}
	facts := wr.subject.Facts
	live := facts.Live(replay.Status)
	from := evaluate.ColumnIn(eff, facts)
	priorFields := facts.Arrival()
	fields := make([]events.TransitionField, len(given))
	for i, c := range given {
		fields[i] = c.field
	}
	if from.Name == col.Name() && len(given) == 0 {
		fields = priorFields
	}
	stays := from.Name == col.Name() && replay.SameArrival(fields, priorFields)
	if stays && len(live) <= 1 {
		return nil, nil, nil
	}
	t := events.Transition{From: events.MustName(from.Name), To: events.MustName(col.Name()), Replaces: live, Fields: fields}
	if stays {
		return []piece{fact{t}}, []Change{Wrote{TargetNode: wr.subject.At, Path: wr.path, Before: []string{from.Name}, After: from.Name, Source: wr.source}}, nil
	}
	changes := []Change{Moved{TargetNode: wr.subject.At, Path: wr.path, From: from, To: col.Name(), Source: wr.source}}
	for _, c := range given {
		path := wr.path.Under(c.field.Field.String())
		_, isText := c.field.Value.(events.EnvelopedText)
		changes = append(changes, Wrote{TargetNode: wr.subject.At, Path: path, IsText: isText, Before: w.arrived(priorFields, path, c.kind), After: w.text(c.kind, c.field.Value), Source: wr.source})
	}
	return []piece{fact{t}}, changes, nil
}

// transitionFieldValue pairs a transition field payload with its declared kind.
type transitionFieldValue struct {
	field events.TransitionField
	kind  field.Kind
}

// destination reads a status's value: a column, or an object naming its
// column and the fields the move carries, each a field of the subject's
// place below the status, which the configuration makes a transition
// field, read by its kind, in name order. An item it names is another
// than the one that moves.
func destination(w Context, wr write) (string, []transitionFieldValue, *refusal) {
	spelled := func(why string, a ...any) *refusal {
		return refuse("value", "%s is a column, or {column: <column>, <field>: <value>…}: %s", wr.path, fmt.Sprintf(why, a...))
	}
	column := func(text string) (string, *refusal) {
		canon, err := wr.decl.Kind.Parse(text)
		if err != nil {
			return "", refuse("value", "%s: %v", wr.path, err)
		}
		return canon, nil
	}
	var pairs []field.Pair
	switch v := wr.value.(type) {
	case field.Scalar:
		to, r := column(v.Text)
		return to, nil, r
	case field.List:
		return "", nil, spelled("a list is neither")
	case field.Object:
		pairs = v.Pairs
	}
	var to string
	var fields []transitionFieldValue
	for _, p := range pairs {
		s, ok := p.Value.(field.Scalar)
		if !ok {
			return "", nil, spelled("%s is one value", p.Key)
		}
		if p.Key == field.MoveColumn {
			var r *refusal
			if to, r = column(s.Text); r != nil {
				return "", nil, r
			}
			continue
		}
		path := wr.path.Under(p.Key)
		row, err := w.Schema().Table().Find(wr.subject.Place, path)
		if err != nil {
			return "", nil, refuse("unknown_field", "%s: %v", path, err)
		}
		d, no := fieldOf(row, path)
		if no != nil {
			return "", nil, no
		}
		v, err := w.value(d.Kind, s.Text)
		if err != nil {
			return "", nil, refuse("value", "%s: %v", path, err)
		}
		if _, item := d.Kind.(field.ItemRef); item {
			if moving, ok := wr.subject.At.(Existing); ok && v.(events.Plain).Canonical == moving.At.(events.Item).ID.String() {
				return "", nil, refuse("value", "%s names %s, the item that moves", path, moving.Rendered)
			}
		}
		fields = append(fields, transitionFieldValue{field: events.TransitionField{Field: events.MustName(p.Key), Value: v}, kind: d.Kind})
	}
	if to == "" {
		return "", nil, spelled("it names no column")
	}
	slices.SortFunc(fields, func(a, b transitionFieldValue) int {
		return strings.Compare(a.field.Field.String(), b.field.Field.String())
	})
	return to, fields, nil
}

// add adds each member a value names: one, or a list. Each is read by the
// set's kind as a name, a member named twice in one value is refused, and
// one the subject already holds changes nothing.
func add(wr write) ([]piece, []Change, []events.Name, *refusal) {
	var texts []string
	switch v := wr.value.(type) {
	case field.Scalar:
		texts = []string{v.Text}
	case field.List:
		for _, it := range v.Items {
			s, ok := it.(field.Scalar)
			if !ok {
				return nil, nil, nil, refuse("value", "a member of %s is one value", wr.path)
			}
			texts = append(texts, s.Text)
		}
	case field.Object:
		return nil, nil, nil, refuse("value", "%s takes a member or a list of them", wr.path)
	}
	name := events.MustName(string(wr.path))
	existingMembers := wr.subject.Facts.Members(name)
	var pieces []piece
	var changes []Change
	var members []events.Name
	for _, t := range texts {
		canon, err := wr.decl.Kind.Parse(t)
		if err != nil {
			return nil, nil, nil, refuse("value", "%s: %v", wr.path, err)
		}
		m, err := events.ParseName(canon)
		if err != nil {
			return nil, nil, nil, refuse("value", "a member of %s is a name: %v", wr.path, err)
		}
		if slices.Contains(members, m) {
			return nil, nil, nil, refuse("twice", "%s/%s is written twice in this command", wr.path, m)
		}
		members = append(members, m)
		if slices.ContainsFunc(existingMembers, func(h replay.Member) bool { return h.Name == m }) {
			continue
		}
		pieces = append(pieces, fact{events.MemberAdd{Field: name, Member: m}})
		changes = append(changes, Added{TargetNode: wr.subject.At, Path: wr.path, Member: m.String(), Source: wr.source})
	}
	return pieces, changes, members, nil
}

// remove removes a member. A existingMembers one is removed whatever the version now
// declares, so a label dropped from the file can come off; one not existingMembers
// that the kind allows changes nothing; and one the kind refuses is a
// value refused, which is how a typo shows.
func remove(wr write) ([]piece, []Change, *refusal) {
	text := wr.value.(field.Scalar).Text
	name := events.MustName(string(wr.path))
	m := events.MustName(text)
	for _, h := range wr.subject.Facts.Members(name) {
		if h.Name != m {
			continue
		}
		observed := make([]events.EventID, len(h.Added))
		for i, s := range h.Added {
			observed[i] = s.Event
		}
		return []piece{fact{events.MemberRm{Field: name, Member: m, Observed: observed}}}, []Change{Removed{TargetNode: wr.subject.At, Path: wr.path, Member: text}}, nil
	}
	if _, err := wr.decl.Kind.Parse(text); err != nil {
		return nil, nil, refuse("value", "%s: %v", wr.path, err)
	}
	return nil, nil, nil
}

// replace makes a set hold exactly the members a value names: each one it
// does not hold added, as add adds it, and each it holds that the value
// does not name removed, as remove removes it.
func replace(wr write) ([]piece, []Change, *refusal) {
	pieces, changes, named, r := add(wr)
	if r != nil {
		return nil, nil, r
	}
	for _, h := range wr.subject.Facts.Members(events.MustName(string(wr.path))) {
		if slices.Contains(named, h.Name) {
			continue
		}
		rm := wr
		rm.value = field.Scalar{Text: h.Name.String()}
		ps, chs, _ := remove(rm) // a existingMembers member is removed whatever its kind reads
		pieces, changes = append(pieces, ps...), append(changes, chs...)
	}
	return pieces, changes, nil
}

// comment creates one comment: one non-empty text.
func comment(wr write) ([]piece, []Change, *refusal) {
	s, ok := wr.value.(field.Scalar)
	if !ok {
		return nil, nil, refuse("value", "a comment is one text")
	}
	text, err := wr.decl.Kind.Parse(s.Text)
	if err != nil {
		return nil, nil, refuse("value", "a comment: %v", err)
	}
	return []piece{newElement{events.CommentAdd{Body: events.SealPlain(text)}}}, []Change{Commented{TargetNode: wr.subject.At, Path: wr.path}}, nil
}
