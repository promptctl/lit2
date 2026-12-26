package replay

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/store"
)

// State is the replayed backlog: the item table, the workspace's applied
// versions, the policy, the frontier and the integrity record. It is
// immutable; each step returns the next one, and the zero State is the
// replay of nothing.
type State struct {
	items     table[events.ItemID, *item, byItem]
	workspace versions
	policy    policyState
	frontier  events.Frontier
	integrity integrity
}

// integrity is what the replay rejected, left unapplied, or could not read:
// each a table keyed by its event, or by where a malformed record was
// read, and read in its order by the lists below.
type integrity struct {
	rejected  table[events.EventID, rejectedAt, byEvent]
	unapplied table[events.EventID, Unapplied, byEvent]
	malformed table[recordAt, Malformed, byRecord]
}

// recordAt is where a malformed record was read, and what it stored. Two
// records of one batch can hold the same bytes, so their place is part of it.
type recordAt struct {
	ref    string
	at     store.Offset
	index  int
	digest [32]byte
}

func (c rejectedAt) key() events.EventID { return c.rejected.Event }
func (u Unapplied) key() events.EventID  { return u.Stamp.Event }
func (m Malformed) key() recordAt {
	return recordAt{ref: m.Ref, at: m.At, index: m.Index, digest: m.Digest}
}

// rejectedList is the rejected events by total order.
func (in integrity) rejectedList() []rejectedAt {
	return in.rejected.sorted(func(a, b rejectedAt) int { return events.Compare(a.order, b.order) })
}

// unappliedList is the unapplied events by total order.
func (in integrity) unappliedList() []Unapplied {
	return in.unapplied.sorted(func(a, b Unapplied) int { return events.Compare(a.Stamp.Order, b.Stamp.Order) })
}

// malformedList is the malformed records by ref, offset, index and digest.
func (in integrity) malformedList() []Malformed { return in.malformed.sorted(compareMalformed) }

func compareMalformed(a, b Malformed) int {
	if c := cmp.Compare(a.Ref, b.Ref); c != 0 {
		return c
	}
	if c := cmp.Compare(a.At, b.At); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Index, b.Index); c != 0 {
		return c
	}
	return slices.Compare(a.Digest[:], b.Digest[:])
}

// rejectedAt is a rejected event and its place in the total order.
type rejectedAt struct {
	order    events.OrderKey
	rejected Rejected
}

// Lookup is what the state holds of one id.
//
//sumtype:decl
type Lookup interface{ lookup() }

// Found is an id with facts: created, or written about before its create
// arrived.
type Found struct{ Item Item }

// NotFound is an id no replayed event names.
type NotFound struct{}

func (Found) lookup()    {}
func (NotFound) lookup() {}

// Item is one item as replayed.
type Item struct {
	ID     events.ItemID
	Origin Origin
	Level  LevelOf
	Facts  Facts
	// Elements are the item's created elements, in the total order of the
	// creates that placed each.
	Elements []Element
}

// Origin is who created a node.
//
//sumtype:decl
type Origin interface{ origin() }

// Created is a node's one create: where it put the node, and the segment
// it fixed at mint, which the node renders by (§3.2).
type Created struct {
	Stamp   Stamp
	In      Container
	Segment events.Segment
}

// Collided is a node two or more creates name: First is the first in
// total order, which places it, and Others the rest, in order.
type Collided struct {
	First  Created
	Others []Stamp
}

// Uncreated is a node facts arrived for that no replayed event created.
type Uncreated struct{}

func (Created) origin()   {}
func (Collided) origin()  {}
func (Uncreated) origin() {}

// Container is where a created item sits in the tree.
//
//sumtype:decl
type Container interface{ container() }

// Under is a child's place, under its parent.
type Under struct{ Parent events.ItemID }

// DefaultParent is the default_parent container of the parentless items at level Holds, which
// evaluate names unfiled, unassigned or the root by the reader's file: no item
// is parentless `[LAW:types-are-the-program]`.
type DefaultParent struct{ Holds events.Level }

func (Under) container()         {}
func (DefaultParent) container() {}

// LevelOf is an item's level, derived from its parent chain: a child is
// one level below its parent, so no child stores a level (§3.4).
//
//sumtype:decl
type LevelOf interface{ levelOf() }

// Leveled is an item at Level.
type Leveled struct{ Level events.Level }

// Leaf is whether the item sits at level 1, the one level with a status:
// the one reading of leaf or node `[LAW:one-source-of-truth]`.
func (l Leveled) Leaf() bool {
	_, below := l.Level.Below()
	return !below
}

// Orphaned is an item whose chain reaches Missing, an id with no create
// before its child's in total order: nobody created it, or a create sorting
// after the child's, which no honest mint makes, since a writer names a
// parent it has replayed and Lamport's rule mints past it. Missing may be
// the item itself: a Found item whose Origin is Uncreated, which facts name
// but nothing created, reads Level Orphaned{Missing: its own id}.
type Orphaned struct{ Missing events.ItemID }

// UnderLeaf is an item whose chain reaches a child of Leaf, a level-1 item,
// which holds no children.
type UnderLeaf struct{ Leaf events.ItemID }

func (Leveled) levelOf()   {}
func (Orphaned) levelOf()  {}
func (UnderLeaf) levelOf() {}

// Element is one created element of an item, such as a comment.
type Element struct {
	ID events.ElementID
	// In is the list it shows in, the first create's.
	In     events.Name
	Origin Origin
	Facts  Facts
}

// TextField is a text field: a multi-value register, whose concurrent
// texts coexist until a write names every one in Replaces.
//
//sumtype:decl
type TextField interface{ textField() }

// PlainField is a structural field: it settles to its last live value in
// total order, and names every other live value it overruled.
//
//sumtype:decl
type PlainField interface{ plainField() }

// Unset is a field no live write holds.
type Unset struct{}

// Agreed is a text field whose live writes all hold one text.
type Agreed struct {
	Body events.Envelope
	By   []Stamp
}

// Conflicted is a text field whose live writes hold two or more texts.
type Conflicted struct{ Candidates []Candidate }

// Settled is a structural field's value, By its last live write in total
// order; Overruled is every other live value, each a contradiction no
// write resolved, and each an advisory.
type Settled struct {
	Value     string
	By        Stamp
	Overruled []Candidate
}

func (Unset) textField()      {}
func (Agreed) textField()     {}
func (Conflicted) textField() {}
func (Unset) plainField()     {}
func (Settled) plainField()   {}

// Candidate is one value of a field, with the fields a status's move
// included, and the live writes that hold it, in total order.
type Candidate struct {
	Value  events.Value
	Fields []events.TransitionField
	By     []Stamp
}

// Member is one member of a set and its live adds, in total order.
type Member struct {
	Name  events.Name
	Added []Stamp
}

// Advisory is a contradiction or a gap the replay names on the node it
// concerns, the list /integrity shows.
type Advisory struct {
	At Node
	Is Concern
}

// Concern is what an advisory reports.
//
//sumtype:decl
type Concern interface{ concern() }

// Conflict is a field holding values no write resolved: a text field
// Conflicted, or a structural one that overruled a value.
type Conflict struct{ Field events.Name }

// MixedForms is a field holding live values in both forms; which form is
// right is the reader's file's to report, in evaluate.
type MixedForms struct{ Field events.Name }

func (Conflict) concern()   {}
func (MixedForms) concern() {}
func (Collided) concern()   {}
func (Orphaned) concern()   {}
func (UnderLeaf) concern()  {}
func (Uncreated) concern()  {}

// Integrity is every event the replay rejected, every event it left
// unapplied, and every record it could not read, each in its order.
type Integrity struct {
	Rejected  []Rejected
	Unapplied []Unapplied
	Malformed []Malformed
}

// Rejected is an event the replay kept and never applied, with its writer
// and why.
type Rejected struct {
	Event      events.EventID
	Writer     store.CheckoutID
	Principal  events.PrincipalID
	RecordedAt time.Time
	Reason     Reason
}

// Reason is why an event was rejected.
//
//sumtype:decl
type Reason interface{ reason() }

// BadSignature is a signature that does not verify against its principal.
type BadSignature struct{}

// UnknownSuite is a signature of a suite this binary does not have; a
// newer binary that has it verifies it when it replays.
type UnknownSuite struct{}

// NoActivePolicy is an event sorting before the initial enrollment, or in a store
// whose initial enrollment is not replayed: verification seeds there and never walks
// before it (§3.17).
type NoActivePolicy struct{}

// NotInitialEnrollment is an enrollment other than the one the replay's InitialEnrollment
// names.
type NotInitialEnrollment struct{}

// CitesFutureVersion is an event citing a policy version not yet active
// at its position.
type CitesFutureVersion struct{ Cited, Active events.PolicyVersion }

// VersionRegressed is an event citing a version older than its writer last
// cited (§3.20).
type VersionRegressed struct{ Cited, Previous events.PolicyVersion }

// Unauthorized is an event whose Intent the policy active at its position
// refused.
type Unauthorized struct {
	Intent  PathWrite
	Refused Refused
}

// NotAnApprover is an approval by a principal the proposal's requirement
// does not count.
type NotAnApprover struct{ Proposal events.Digest }

// UnknownProposal is an approval of a proposal no replayed event made.
type UnknownProposal struct{ Proposal events.Digest }

// InvalidPolicy is a proposal no policy can be, Why as NewPolicy reports.
type InvalidPolicy struct{ Why string }

// NotAMemberWrote is an event no rule reads by a writer the policy active
// does not list: its intent cannot be evaluated, its writer's membership status can.
type NotAMemberWrote struct{}

func (BadSignature) reason()         {}
func (UnknownSuite) reason()         {}
func (NoActivePolicy) reason()       {}
func (NotInitialEnrollment) reason() {}
func (CitesFutureVersion) reason()   {}
func (VersionRegressed) reason()     {}
func (Unauthorized) reason()         {}
func (NotAnApprover) reason()        {}
func (UnknownProposal) reason()      {}
func (InvalidPolicy) reason()        {}
func (NotAMemberWrote) reason()      {}

// Unapplied is a verified event whose facts the replay did not apply.
type Unapplied struct {
	Stamp  Stamp
	Kind   events.Kind
	Target events.Target
	Why    UnappliedWhy
}

// UnappliedWhy is why a verified event was not applied.
//
//sumtype:decl
type UnappliedWhy interface{ why() }

// Unread is a payload this binary cannot read (INV:preserve-unknown).
type Unread struct{ Why events.UnreadWhy }

// Erased is a payload a rewrite dropped.
type Erased struct{}

// Uncommitted is a payload its header does not commit to.
type Uncommitted struct{}

func (Unread) why()       {}
func (Erased) why()       {}
func (Uncommitted) why()  {}
func (Misaddressed) why() {}

// Malformed is a record with no readable header, where it was read: its
// ref, its frame's offset, and its place in that frame's batch.
type Malformed struct {
	Ref    string
	At     store.Offset
	Index  int
	Digest [32]byte
	Why    string
}

// Item is what the state holds of id.
func (s State) Item(id events.ItemID) Lookup {
	r, ok := s.items.get(id)
	if !ok {
		return NotFound{}
	}
	return Found{Item: s.itemOf(r)}
}

// Items is every created item, by id.
func (s State) Items() []Item {
	var out []Item
	for _, r := range s.records() {
		if !r.creates.empty() {
			out = append(out, s.itemOf(r))
		}
	}
	return out
}

// Children is the items placed in c, in creation order: a child is under
// its parent only when the parent's create sorts first, as levelOf and
// Path read the chain, so no walk down the tree meets a cycle.
func (s State) Children(c Container) []events.ItemID {
	var in []*item
	s.items.each(func(r *item) {
		if !r.creates.empty() && s.placedIn(r.firstCreate(), c) {
			in = append(in, r)
		}
	})
	slices.SortFunc(in, byCreate)
	ids := make([]events.ItemID, len(in))
	for i, r := range in {
		ids[i] = r.id
	}
	return ids
}

// byCreate orders items by their first creates in total order: the order
// children and lanes are both in.
func byCreate(a, b *item) int {
	return events.Compare(a.firstCreate().stamp.Order, b.firstCreate().stamp.Order)
}

// Lane is an ordered list of leaves, its members in sequence.
type Lane struct{ Members []events.ItemID }

// Lanes is every lane in rank order (architecture.md §3.7). No lane or
// rank intent is replayed yet, so each placed leaf is its own one-member
// lane, and a new lane ranks last: rank is the order of the leaves'
// creates.
func (s State) Lanes() []Lane {
	var leaves []*item
	s.items.each(func(r *item) {
		if r.creates.empty() {
			return
		}
		if l, ok := s.levelOf(r.id).(Leveled); ok && l.Leaf() {
			leaves = append(leaves, r)
		}
	})
	slices.SortFunc(leaves, byCreate)
	lanes := make([]Lane, len(leaves))
	for i, r := range leaves {
		lanes[i] = Lane{Members: []events.ItemID{r.id}}
	}
	return lanes
}

// Container is the container id is placed in, as Children lists it: its
// default_parent, or its parent when the parent's create sorts first, as levelOf
// and Path read the chain. An id with no create, or whose parent link is
// no link, is in none. Every step up a chain of Containers goes to an
// earlier create, so a walk up ends, a forged cycle included; it is the
// one reading of a parent link `[LAW:single-enforcer]`.
func (s State) Container(id events.ItemID) Container {
	c, ok := s.placing(id, nil)
	if !ok || !s.placedIn(c, c.in) {
		return nil
	}
	return c.in
}

// Known is every id a replayed event made or named, created or not, with
// each namespace's created count, so Mint widens past all of them;
// rejected events name none.
func (s State) Known() events.Known {
	var b events.KnownBuilder
	saw := func(a events.Target) {
		switch a := a.(type) {
		case events.Item:
			b.Saw(a.ID)
		case events.NewItem:
			b.Saw(a.ID)
		case events.Element:
			b.Saw(a.Of)
			b.Saw(a.ID)
		case events.NewElement:
			b.Saw(a.Of)
			b.Saw(a.ID)
		case events.Root:
		}
	}
	s.items.each(func(r *item) {
		b.Saw(r.id)
		r.creates.each(func(c creation) {
			switch in := c.in.(type) {
			case Under:
				b.Saw(in.Parent)
			case DefaultParent:
			}
		})
		if !r.creates.empty() {
			b.Created(r.firstCreate().ns)
		}
		r.elements.each(func(el *element) {
			b.Saw(el.id)
			if !el.creates.empty() {
				b.Created(events.ElementOf{Item: r.id})
			}
		})
	})
	s.integrity.unapplied.each(func(u Unapplied) { saw(u.Target) })
	return b.Known()
}

// Frontier is the highest position among the verified events replayed.
func (s State) Frontier() events.Frontier { return s.frontier }

// Integrity is the state's integrity record.
func (s State) Integrity() Integrity {
	in := Integrity{Unapplied: s.integrity.unappliedList(), Malformed: s.integrity.malformedList()}
	for _, c := range s.integrity.rejectedList() {
		in.Rejected = append(in.Rejected, c.rejected)
	}
	return in
}

// Advisories is every contradiction and gap in the state, by the node it
// concerns.
func (s State) Advisories() []Advisory {
	var out []Advisory
	for _, r := range s.records() {
		at := OnItem{ID: r.id}
		it := s.itemOf(r)
		switch o := it.Origin.(type) {
		case Created:
		case Collided:
			out = append(out, Advisory{At: at, Is: o})
		case Uncreated:
			out = append(out, Advisory{At: at, Is: o})
		}
		if !r.creates.empty() {
			switch l := it.Level.(type) {
			case Leveled:
			case Orphaned:
				out = append(out, Advisory{At: at, Is: l})
			case UnderLeaf:
				out = append(out, Advisory{At: at, Is: l})
			}
		}
		out = append(out, r.facts.advisories(at)...)
		for _, el := range r.sortedElements() {
			eat := OnElement{Of: r.id, ID: el.id}
			switch o := el.origin(r.id).(type) {
			case Created:
			case Collided:
				out = append(out, Advisory{At: eat, Is: o})
			case Uncreated:
				out = append(out, Advisory{At: eat, Is: o})
			}
			out = append(out, el.facts.advisories(eat)...)
		}
	}
	return out
}

// records is every item record, by id: for the readers whose result is in
// that order; the rest read the table with each.
func (s State) records() []*item {
	var rs []*item
	s.items.each(func(r *item) { rs = append(rs, r) })
	slices.SortFunc(rs, func(a, b *item) int { return a.id.Compare(b.id) })
	return rs
}

// itemOf is the record r as an Item, its level derived.
func (s State) itemOf(r *item) Item {
	it := Item{ID: r.id, Origin: r.origin(), Level: s.levelOf(r.id), Facts: r.facts}
	for _, el := range r.sortedElements() {
		if !el.creates.empty() {
			it.Elements = append(it.Elements, Element{ID: el.id, In: el.firstCreate().in, Origin: el.origin(r.id), Facts: el.facts})
		}
	}
	slices.SortStableFunc(it.Elements, func(a, b Element) int {
		ca, _ := CreateOf(a.Origin) // every element here is created
		cb, _ := CreateOf(b.Origin)
		return events.Compare(ca.Stamp.Order, cb.Stamp.Order)
	})
	return it
}

// levelOf is id's level, from its parent chain: an id with no create
// placing it is the chain's missing link.
func (s State) levelOf(id events.ItemID) LevelOf { return s.levelBelow(id, nil) }

// levelBelow is levelOf, reading only a create of id that sorts before
// child, the create of the item below it.
func (s State) levelBelow(id events.ItemID, child *events.OrderKey) LevelOf {
	c, ok := s.placing(id, child)
	if !ok {
		return Orphaned{Missing: id}
	}
	switch in := c.in.(type) {
	case DefaultParent:
		return Leveled{Level: in.Holds}
	case Under:
		switch up := s.levelBelow(in.Parent, &c.stamp.Order).(type) {
		case Leveled:
			if below, ok := up.Level.Below(); ok {
				return Leveled{Level: below}
			}
			return UnderLeaf{Leaf: in.Parent}
		case Orphaned:
			return up
		case UnderLeaf:
			return up
		}
	}
	panic(fmt.Sprintf("replay: %s is in no container", id))
}

// placing is the create that places id, read from below: its first create,
// when it sorts before child. Following a link only toward earlier creates
// ends every walk up a chain, and a forged back-link, which could make a
// cycle, reads as a missing parent `[LAW:types-are-the-program]`.
func (s State) placing(id events.ItemID, child *events.OrderKey) (creation, bool) {
	r, ok := s.items.get(id)
	if !ok || r.creates.empty() {
		return creation{}, false
	}
	c := r.firstCreate()
	if child != nil && events.Compare(c.stamp.Order, *child) >= 0 {
		return creation{}, false
	}
	return c, true
}

// placedIn is whether create k places its item in c: a default_parent always, a
// parent only when the parent's own placing create sorts before k.
func (s State) placedIn(k creation, c Container) bool {
	if k.in != c {
		return false
	}
	switch in := c.(type) {
	case DefaultParent:
		return true
	case Under:
		_, ok := s.placing(in.Parent, &k.stamp.Order)
		return ok
	}
	panic(fmt.Sprintf("replay: %T is not a Container", c))
}

// Path is the segments id renders by, the top-most first (§3.2): each
// item's own, fixed by its first create, up the chain levelOf walks. A
// chain broken above an item renders from the first item below the break,
// and an item with no create has no segments and renders by its full id.
func (s State) Path(id events.ItemID) []events.Segment { return s.pathBelow(id, nil) }

func (s State) pathBelow(id events.ItemID, child *events.OrderKey) []events.Segment {
	c, ok := s.placing(id, child)
	if !ok {
		return nil
	}
	switch in := c.in.(type) {
	case DefaultParent:
		return []events.Segment{c.segment}
	case Under:
		return append(s.pathBelow(in.Parent, &c.stamp.Order), c.segment)
	}
	panic(fmt.Sprintf("replay: %s is in no container", id))
}

// CreateOf is the create that placed a node: its first, when two name it,
// and false for a node facts only name `[LAW:single-enforcer]`.
func CreateOf(o Origin) (Created, bool) {
	switch o := o.(type) {
	case Created:
		return o, true
	case Collided:
		return o.First, true
	case Uncreated:
		return Created{}, false
	}
	panic(fmt.Sprintf("replay: %T is not an Origin", o))
}
