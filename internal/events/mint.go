package events

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/promptctl/lit2/internal/events/wire"
	"github.com/promptctl/lit2/internal/git"
	"github.com/promptctl/lit2/internal/store"
)

// Frontier is the highest causal position among the events replayed, the
// writer's own included: Lamport's rule mints the next event past it.
type Frontier struct{ highest uint64 }

// Observe is the frontier after replaying the event h heads. The replay
// observes verified events only, so no forged position moves the clock.
func (f Frontier) Observe(h Header) Frontier { return Frontier{highest: max(f.highest, h.position.n)} }

// Draft is one event a command means to mint.
//
//sumtype:decl
type Draft interface{ draft() }

// Action is an event targeting an existing node. A create replayed from
// another log is an Action targeting its NewItem or NewElement, preserving
// its id and segment (§3.2).
type Action struct {
	Target  Target
	Payload Payload
}

// CreateItem is an item.create: Mint names the item, in the namespace its
// placement puts it in. Then is the item's first facts, such as its title:
// each is signed as an event about the item, after its create, so a fact
// of an item not yet named is unrepresentable rather than refused.
type CreateItem struct {
	Payload ItemCreate
	Then    []Payload
}

// CreateElement is a create of an element of item Of, such as a
// comment.add: Mint names the element among Of's elements.
type CreateElement struct {
	Of      ItemID
	Payload Payload
}

func (Action) draft()        {}
func (CreateItem) draft()    {}
func (CreateElement) draft() {}

// Drafts is one command's drafts, in order; never empty, as store.Batch is.
type Drafts struct {
	first Draft
	rest  []Draft
}

// NewDrafts is the drafts first, then rest.
func NewDrafts(first Draft, rest ...Draft) Drafts { return Drafts{first: first, rest: rest} }

func (d Drafts) all() []Draft { return append([]Draft{d.first}, d.rest...) }

// Context is what one command mints under: its writer, what it replayed and
// read, and the root's one clock reading.
type Context struct {
	Writer    store.CheckoutID
	Agent     Agent
	ConfigRef git.ObjectID
	Policy    PolicyVersion
	Frontier  Frontier
	Known     Known
	Now       time.Time
}

// Minted is a command's events and the batch that appends them.
type Minted struct {
	Events []Event
	Batch  store.Batch
}

// Mint's refusals: a Context with no clock reading, a caller's bug, and an
// entropy source that fails or repeats.
var (
	errNoClock        = errors.New("Mint under a Context with no clock reading")
	errEntropyFails   = errors.New("a failing entropy source")
	errEntropyRepeats = errors.New("a repeating entropy source")
)

// Mint signs ds as events at the causal positions after c's frontier,
// one each, in order: the one place a position, an id or a signature is
// made `[LAW:single-enforcer]`. A create's id is 128 bits read from
// entropy, the process's source (D6), and its segment is as wide as its
// namespace's fill needs and wider than any known id's shared digits, so it
// is never a segment already fixed: a later mint goes wider (§3.2). The id
// and the width are signed header facts, never payload fields, so they
// outlive the payload. Its error is entropy failing or repeating, or the
// events being more than one frame of the log holds.
func Mint(c Context, ds Drafts, s Signer, entropy io.Reader) (Minted, error) {
	if c.Now.IsZero() {
		// [LAW:no-silent-failure] the zero time is past UnixNano's range and
		// would be signed as a recorded-at in 1754; the root reads one clock
		// for every command, so a Context without it is a caller's bug
		panic(fmt.Errorf("events: %w", errNoClock))
	}
	var m Minted
	var records []store.Record
	var mine [][16]byte
	fill := map[Namespace]int{}
	name := func(in Namespace) ([16]byte, int, error) {
		var id [16]byte
		if _, err := io.ReadFull(entropy, id[:]); err != nil {
			return id, 0, fmt.Errorf("drawing an id: %w: %w", errEntropyFails, err)
		}
		shared := c.Known.shared(id)
		for _, other := range mine {
			shared = max(shared, sharedDigits(id, other))
		}
		if shared == fullWidth {
			// [LAW:no-silent-failure] 128 random bits repeat only when the
			// source does
			return id, 0, fmt.Errorf("drawing an id: %s is already known: %w", digits(id, fullWidth), errEntropyRepeats)
		}
		w := max(Width(c.Known.Fill(in)+fill[in]), shared+1)
		mine, fill[in] = append(mine, id), fill[in]+1
		return id, w, nil
	}
	// sign is p about at as the next event: each event takes the next
	// position, so a create's facts follow it in order
	sign := func(p Payload, at Target) error {
		position := CausalPosition{n: c.Frontier.highest + 1 + uint64(len(m.Events))}
		body := payloadWire(p)
		var salt Salt
		if _, err := io.ReadFull(entropy, salt[:]); err != nil {
			return fmt.Errorf("drawing a payload's salt: %w: %w", errEntropyFails, err)
		}
		h := Header{
			kind: p.Kind(), schema: p.Schema(), target: at,
			by:        Attribution{Checkout: c.Writer, Principal: s.Principal(), Agent: c.Agent},
			configRef: c.ConfigRef, policy: c.Policy, position: position,
			recordedAt: c.Now, payload: payloadHash(salt, body),
		}
		raw := h.wire()
		read, err := readHeader(raw)
		if err != nil {
			// [LAW:single-enforcer] readHeader is the one evaluate of a header,
			// and its error names the field a caller left unset, its identity
			// kept for the caller's test to name
			panic(fmt.Errorf("events: Mint wrote a header that does not read: %w", err))
		}
		sig := s.Sign(signed(raw))
		sigRaw := signatureWire(sig)
		m.Events = append(m.Events, Event{id: eventID(raw, sigRaw), header: read, body: Readable{Payload: p, Salt: salt}, sig: sig, raw: raw, sigRaw: sigRaw})
		records = append(records, store.Record(recordWire(raw, sigRaw, salt, body)))
		return nil
	}
	for _, d := range ds.all() {
		var err error
		switch d := d.(type) {
		case Action:
			err = sign(d.Payload, d.Target)
		case CreateItem:
			var id [16]byte
			var w int
			if id, w, err = name(NamespaceOf(d.Payload.Place)); err != nil {
				return Minted{}, err
			}
			err = sign(d.Payload, NewItem{ID: ItemID{b: id}, Width: w})
			for _, p := range d.Then {
				if err != nil {
					break
				}
				err = sign(p, Item{ID: ItemID{b: id}})
			}
		case CreateElement:
			var id [16]byte
			var w int
			if id, w, err = name(ElementOf{Item: d.Of}); err != nil {
				return Minted{}, err
			}
			err = sign(d.Payload, NewElement{Of: d.Of, ID: ElementID{b: id}, Width: w})
		}
		if err != nil {
			return Minted{}, err
		}
	}
	b, err := store.NewBatch(records...)
	if err != nil {
		return Minted{}, fmt.Errorf("one command's events: %w", err)
	}
	m.Batch = b
	return m, nil
}

// NamespaceOf is the namespace an item placed at p is named in: every level's
// default_parent is the one top-level namespace. Mint widens by it and the replay counts
// fill by it `[LAW:one-source-of-truth]`.
func NamespaceOf(p Placement) Namespace {
	switch p := p.(type) {
	case AtLevel:
		return Top{}
	case BelowParent:
		return ChildOf{Parent: p.Parent}
	}
	panic(fmt.Sprintf("events: %T is not a Placement", p))
}

func payloadWire(p Payload) []byte {
	var w wire.Writer
	p.AppendTo(&w)
	return w.Encoded()
}

// OrderKey is an event's place in the total order: its causal position,
// then its writer, then its id. Two commands of one checkout can mint one
// (writer, position), since nothing locks a frontier, so the event id is
// the last word.
type OrderKey struct {
	Position CausalPosition
	Writer   store.CheckoutID
	ID       EventID
}

// Compare is the total order: negative when a sorts before b, zero only
// for one event.
func Compare(a, b OrderKey) int {
	switch {
	case a.Position.n < b.Position.n:
		return -1
	case a.Position.n > b.Position.n:
		return 1
	}
	if c := bytes.Compare(a.Writer[:], b.Writer[:]); c != 0 {
		return c
	}
	return bytes.Compare(a.ID[:], b.ID[:])
}
