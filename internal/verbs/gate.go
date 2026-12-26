package verbs

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/promptctl/lit2/internal/config"
	"github.com/promptctl/lit2/internal/evaluate"
	"github.com/promptctl/lit2/internal/events"
)

// GateResult is one arrival's requirements evaluated: how many the lists stored,
// and each that does not hold, in list order.
type GateResult struct {
	Evaluated int
	Unmet     []UnmetRequirement
}

// UnmetRequirement is one requirement of a column's list that does not
// hold, as its line prints it: its severity, the list that declared it,
// the test, and the value found on the item that decided it.
type UnmetRequirement struct {
	Severity config.Severity
	Side     string
	Test     config.Test
	Found    []string
	On       TargetNode
}

// arrival is one item entering a column: by a move from the column it
// reads, or, with no from, by its filing into the initial one.
type arrival struct {
	who  TargetNode
	id   events.ItemID
	from *evaluate.Column
	to   string
}

// Gate evaluates every arrival the command makes in w, the state its minted
// events replay onto, so a write the same command makes counts: the one
// enforcer of the column graph's edges and requirement lists
// `[LAW:single-enforcer]`. A move must follow an edge the graph has; the
// source's exit list guards a forward edge, and the destination's entry
// list every arrival, a leaf's filing into the initial column included.
// Every list is evaluated whole, so a refusal names everything unmet at
// once. An unmet error refuses the command and it writes nothing; an unmet
// warning rides on the echo, in the evaluation the arriving change carries,
// and every evaluation's counts on the command event, a refused one's
// included (transition-requirements.md).
func Gate(w Context, c Compiled, minted []events.Event) Compiled {
	filed := newItems(c, minted)
	created := map[events.ItemID]int{}
	for n, id := range filed {
		created[id] = n
	}
	// an item the command files is named by its number, which every line
	// renders as the echo does `[LAW:one-source-of-truth]`
	whoOf := func(id events.ItemID) TargetNode {
		if n, ok := created[id]; ok {
			return Created{N: n}
		}
		return Existing{At: events.Item{ID: id}, Rendered: w.render(id)}
	}
	item := func(x TargetNode) events.ItemID {
		switch x := x.(type) {
		case Existing:
			return x.At.(events.Item).ID // only an item has a status
		case Created:
			return filed[x.N]
		case Member:
		}
		panic(fmt.Sprintf("verbs: %T has no status", x))
	}
	var errs []error
	refused := map[int]*refusal{}
	changes := slices.Clone(c.Changes)
	for i, ch := range changes {
		var r *refusal
		var op int
		switch ch := ch.(type) {
		case Moved:
			ch.Gate, r = evaluateGate(w, arrival{who: ch.TargetNode, id: item(ch.TargetNode), from: &ch.From, to: ch.To}, whoOf)
			changes[i], op = ch, ch.Op
			c.Tally = c.Tally.plus(ch.Gate.tally())
			if r != nil {
				r = attributed(ch.Source, r)
			}
		case Filed:
			id := filed[ch.N]
			if !w.Leaf(id) {
				continue // container nodes have no status column in the pre-schedule_state slice
			}
			ch.Gate, r = evaluateGate(w, arrival{who: Created{N: ch.N}, id: id}, whoOf)
			changes[i], op = ch, ch.Op
			c.Tally = c.Tally.plus(ch.Gate.tally())
		case Wrote, Added, Removed, Commented, Proposed, Approved:
			continue // no arrival
		}
		if r != nil {
			errs = append(errs, r.err)
			if refused[op] == nil {
				refused[op] = r
			}
		}
	}
	c.Changes = changes
	operands := slices.Clone(c.Operands)
	first := true
	for i, res := range operands {
		r, ok := refused[i]
		if !ok {
			continue
		}
		err := r.err
		if first {
			err, first = errors.Join(errs...), false // the command's refusal lists every arrival refused
		}
		operands[i] = Refused{Text: res.(Accepted).Text, Reason: r.reason, err: err}
	}
	c.Operands = operands
	if len(refused) > 0 {
		c.Drafts, c.Changes = nil, nil
	}
	return c
}

// evaluate is one arrival evaluated: the edge it takes, then each requirement of
// the lists that edge carries. A refusal writes nothing, so it names every
// item as no store holds it yet.
func evaluateGate(w Context, a arrival, whoOf func(events.ItemID) TargetNode) (GateResult, *refusal) {
	at := unwritten(a.who)
	eff, err := evaluate.Effective(w.Schema(), evaluate.ItemAncestry(w.State(), w.Schema(), a.id))
	if err != nil {
		return GateResult{}, refuse("configuration", "%v", err)
	}
	g := eff.Columns
	to := g.Initial()
	move := fmt.Sprintf("%s filed into %s", at, to.Name())
	var lists [][]config.Requirement
	var sides []string
	if a.from != nil {
		col, _ := g.Resolve(a.to) // compile resolved it, and no write of a command changes a graph
		to, move = col, fmt.Sprintf("%s/status %s → %s", at, column(*a.from), col.Name())
		kind, reached := g.Reach(a.from.Name, col.Name())
		if !reached {
			return GateResult{}, refuse("edge", "%s: %s is entered only from %s; nothing written", move, col.Name(), strings.Join(g.EnteredFrom(col.Name()), ", "))
		}
		if kind == config.Forward {
			src, _ := g.Resolve(a.from.Name) // a forward edge leaves a declared column
			lists, sides = append(lists, src.Exit()), append(sides, src.Name()+"/exit")
		}
	}
	lists, sides = append(lists, to.Entry()), append(sides, to.Name()+"/entry")
	var j GateResult
	var blocked []string
	for k, reqs := range lists {
		for _, req := range reqs {
			unmet, err := EvaluateTests(w, a.id, []config.Test{req.Test})
			if err != nil {
				return GateResult{}, refuse("configuration", "%v", err)
			}
			j.Evaluated++
			for _, u := range unmet {
				j.Unmet = append(j.Unmet, UnmetRequirement{Severity: req.Severity, Side: sides[k], Test: u.Test, Found: u.Found, On: whoOf(u.On)})
				if req.Severity == config.Error && (len(blocked) == 0 || blocked[len(blocked)-1] != sides[k]) {
					blocked = append(blocked, sides[k])
				}
			}
		}
	}
	if len(blocked) == 0 {
		return j, nil
	}
	lines := []string{fmt.Sprintf("%s refused by %s; nothing written", move, strings.Join(blocked, ", "))}
	for _, u := range j.Unmet {
		lines = append(lines, u.line(unwritten))
	}
	return j, &refusal{reason: "gate", err: errors.New(strings.Join(lines, "\n"))}
}

// line is the requirement's line, its items named by name: severity,
// list, test and the check it was written in, then the value found. An
// ancestors test names where that value was read: the item that broke a
// negative test, or for a positive one, which no item stored, the item
// evaluated and its ancestors.
func (r UnmetRequirement) line(name func(TargetNode) string) string {
	severity := "error"
	if r.Severity == config.Warning {
		severity = "warning"
	}
	test := r.Test.Atom.String()
	if r.Test.DeclaredIn != "" {
		test += " (" + r.Test.DeclaredIn + ")"
	}
	found := "(none)"
	if len(r.Found) > 0 {
		found = strings.Join(r.Found, ", ")
	}
	if r.Test.Scope == config.Ancestors {
		found += " on " + name(r.On)
		if !negative(r.Test.Atom) {
			found += " and its ancestors"
		}
	}
	return fmt.Sprintf("  %-7s  %s  %s  found %s", severity, r.Side, test, found)
}

// Tally is requirements evaluated: how many were evaluated, and how many of
// them are unmet, by severity.
type Tally struct{ Evaluated, Warnings, Errors int }

// tally is the evaluation's counts.
func (j GateResult) tally() Tally {
	t := Tally{Evaluated: j.Evaluated}
	for _, u := range j.Unmet {
		if u.Severity == config.Warning {
			t.Warnings++
		} else {
			t.Errors++
		}
	}
	return t
}

// plus is t and n summed.
func (t Tally) plus(n Tally) Tally {
	return Tally{Evaluated: t.Evaluated + n.Evaluated, Warnings: t.Warnings + n.Warnings, Errors: t.Errors + n.Errors}
}

// echo is what an evaluation adds under its change's line: each warning, an
// unmet error having refused the command, then the counts, and nothing
// when no list stored a requirement.
func (j GateResult) echo(name func(TargetNode) string) string {
	if j.Evaluated == 0 {
		return ""
	}
	var b strings.Builder
	for _, u := range j.Unmet {
		b.WriteString(u.line(name) + "\n")
	}
	t := j.tally()
	fmt.Fprintf(&b, "  requirements: %d evaluated · %d met · %d unmet (warning) · %d unmet (error)\n", t.Evaluated, t.Evaluated-t.Warnings-t.Errors, t.Warnings, t.Errors)
	return b.String()
}
