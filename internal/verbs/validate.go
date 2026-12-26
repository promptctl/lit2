package verbs

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/replay"
)

// ValidateEvents validates a compiled command against the state produced by
// replaying its minted events over seen: first checking policy authorization
// on each event `[LAW:single-enforcer]`, then evaluating transition gates. A
// command the policy refuses any event of writes nothing: each operand
// with an event refused is refused, the first naming every event refused.
// The replay's outcome on each event is returned beside them, for the run to
// record.
func ValidateEvents(e replay.Env, seen Context, c Compiled, minted []events.Event) (Context, Compiled, []replay.Outcome) {
	ext := replay.Extend(e, seen.State(), minted)
	after := seen
	after.View = seen.Of(ext.State)
	no, hasRejected := Rejected(seen, ext.Outcomes)
	if !hasRejected {
		return after, Gate(after, c, minted), ext.Outcomes
	}
	byOperand := map[int][]replay.Outcome{}
	for i, op := range mintedBy(c) {
		byOperand[op] = append(byOperand[op], ext.Outcomes[i])
	}
	operands := slices.Clone(c.Operands)
	first := true
	for i, res := range operands {
		r, refused := Rejected(seen, byOperand[i])
		if !refused {
			continue
		}
		if first {
			r.err, first = no.err, false
		}
		operands[i] = Refused{Text: res.(Accepted).Text, Reason: r.Reason, err: r.err}
	}
	c.Operands, c.Drafts, c.Changes = operands, nil, nil
	return after, c, ext.Outcomes
}

// mintedBy is the operand each event c mints is of, in mint order: an
// operand's drafts are consecutive, and a create's Then follow it. Only a
// command compile refused no operand of is minted, so each is Accepted.
func mintedBy(c Compiled) []int {
	var out []int
	d := 0
	for i, r := range c.Operands {
		for range r.(Accepted).Drafts {
			n := 1
			if ci, ok := c.Drafts[d].(events.CreateItem); ok {
				n += len(ci.Then)
			}
			for range n {
				out = append(out, i)
			}
			d++
		}
	}
	return out
}

// Rejected builds the refusal for a command when the replay rejected one or more
// minted events against w: it returns the first rejection reason, formatted
// diagnostics for each rejected event, and false when all events applied.
func Rejected(w Context, outcomes []replay.Outcome) (Refused, bool) {
	var errs []error
	var why string
	for _, o := range outcomes {
		switch o := o.(type) {
		case replay.Applied:
		case replay.RejectedFor:
			errs = append(errs, w.rejected(o.Why))
			if why == "" {
				why = replay.ReasonName(o.Why)
			}
		case replay.UnappliedFor:
			// a kind this release mints and cannot read is the registry's
			// bug, which the replay's tests own; the event is written as before
		}
	}
	if len(errs) == 0 {
		return Refused{}, false
	}
	return Refused{Reason: why, err: errors.Join(errs...)}, true
}

// RejectedEvent represents an event rejected by the replay and its reason:
// it formats the refused write operation and why authorization failed.
// [LAW:one-type-per-behavior] one type for every reason the replay rejects
// an event, the reason its value.
type RejectedEvent struct {
	Why  replay.Reason
	line string
}

func (c RejectedEvent) Error() string { return c.line }

// rejected builds the error for an event rejected with why: for an unauthorized
// write, it formats the operation, the writer's membership status, and each capability
// of its verb with what it missed, read from the world before the write.
func (w Context) rejected(why replay.Reason) error {
	return RejectedEvent{Why: why, line: w.rejectedLine(why)}
}

func (w Context) rejectedLine(why replay.Reason) string {
	u, ok := why.(replay.Unauthorized)
	if !ok {
		return fmt.Sprintf("refused: %s; nothing written", replay.ReasonName(why))
	}
	write := fmt.Sprintf("%s %s", u.Intent.Verb, w.pathOf(u.Intent))
	var lines []string
	switch as := u.Refused.As.(type) {
	case replay.NotAMember:
		lines = append(lines, write+" refused: you are not a member of this store; nothing written")
	case replay.AsRole:
		lines = append(lines, fmt.Sprintf("%s refused: role %s holds no capability that allows it; nothing written", write, as.Role))
	}
	for _, m := range u.Refused.Misses {
		var why []string
		for _, f := range m.Failed {
			why = append(why, w.failure(u.Intent.At, m.Capability, f))
		}
		lines = append(lines, fmt.Sprintf("  %s: %s", m.Capability, strings.Join(why, "; ")))
	}
	return strings.Join(lines, "\n")
}

// pathOf is a write's path as its operand was typed: an item by its id,
// one the command creates as (new), a comment by its item and its segment,
// a default_parent container by its name, the root as /.
func (w Context) pathOf(p replay.PathWrite) string {
	var at string
	switch s := p.At.(type) {
	case replay.OfRoot:
		at = ""
	case replay.OfDefaultParent:
		l, _ := w.Schema().Level(s.Holds.Int()) // a default_parent exists at every non-leaf level the schema declares
		at = l.DefaultParent
	case replay.OfItem:
		at = w.render(s.ID)
		if _, made := w.State().Item(s.ID).(replay.NotFound); made {
			at = "(new)" // created by the command the write is of, as the echo names it
		}
	case replay.OfElement:
		at = w.render(s.Of) + "/comments/" + w.segmentOf(s)
	}
	return strings.Join(append([]string{at}, p.Field...), "/")
}

// failure is what a write at subject failed of capability c, as a fact of
// the world: the replay names the part, the world what the subject holds.
func (w Context) failure(at replay.Subject, c events.Capability, f replay.Failure) string {
	switch f := f.(type) {
	case replay.PathOutside:
		return "the path is outside it"
	case replay.BindingUnmet:
		if c.Binding == events.Assignee {
			return "no item has an assignee yet"
		}
		return "you did not create it"
	case replay.ConditionUnmet:
		switch f.Condition.(type) {
		case events.LevelIs:
			return w.levelOf(at)
		}
	}
	panic(fmt.Sprintf("verbs: %T is not a Failure", f))
}

// segmentOf is the segment comment e's create fixed, which a path names it
// by; its id when nothing created it.
func (w Context) segmentOf(e replay.OfElement) string {
	if f, ok := w.State().Item(e.Of).(replay.Found); ok {
		for _, el := range f.Item.Elements {
			if c, ok := replay.CreateOf(el.Origin); ok && el.ID == e.ID {
				return c.Segment.String()
			}
		}
	}
	return e.ID.String()
}

// levelOf is the level subject sits at, as a level condition reads it.
func (w Context) levelOf(at replay.Subject) string {
	it, ok := at.(replay.OfItem)
	if !ok {
		return "only an item has a level"
	}
	if f, ok := w.State().Item(it.ID).(replay.Found); ok {
		if l, ok := f.Item.Level.(replay.Leveled); ok {
			return fmt.Sprintf("it is level %d", l.Level.Int())
		}
	}
	return "its level could not be resolved"
}
