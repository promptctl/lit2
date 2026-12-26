package evaluate

import (
	"errors"
	"fmt"

	"github.com/promptctl/lit2/internal/config"
	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/replay"
)

// AncestryOf is the sections a thing placed in c is read through, nearest
// first: the one mapping from where a thing sits to its configuration
// `[LAW:one-source-of-truth]`. An item is read through itself and its
// ancestors; a default_parent through its section when its level declares one; no
// container through nothing but the root. Structure is the replay's: each
// step is State.Container, so a forged parent link is no step.
func AncestryOf(s replay.State, schema config.Schema, c replay.Container) config.Ancestry {
	var a config.Ancestry
	for c != nil {
		switch at := c.(type) {
		case replay.Under:
			a = append(a, config.ItemNode(at.Parent))
			c = s.Container(at.Parent)
		case replay.DefaultParent:
			if lv, ok := schema.Level(at.Holds.Int()); ok && lv.DefaultParent != "" {
				a = append(a, config.DefaultParentNode(lv.DefaultParent))
			}
			c = nil
		default:
			panic(fmt.Sprintf("evaluate: %T is not a Container", c))
		}
	}
	return a
}

// ItemAncestry is an existing item's ancestry: the item, then what it sits
// in.
func ItemAncestry(s replay.State, schema config.Schema, id events.ItemID) config.Ancestry {
	return append(config.Ancestry{config.ItemNode(id)}, AncestryOf(s, schema, s.Container(id))...)
}

// Effective is the graph a thing read through in is evaluated under, or the
// configuration's refusal of it: the one call every read and write make,
// so a fault in the configuration refuses them all alike, and any other
// answer is a defect.
func Effective(schema config.Schema, in config.Ancestry) (config.Effective, error) {
	eff, err := schema.Effective(in)
	var refused *config.ResolutionRefused
	if err != nil && !errors.As(err, &refused) {
		panic(fmt.Sprintf("evaluate: Effective answered %v", err))
	}
	return eff, err
}

// StatusIn is the column facts are in under eff: the settled column read
// through the graph, so a column renamed with an alias reads by its new
// name; a name the graph no longer reads stays as recorded; and with no
// transition, the zero Facts of a new item included, the graph's initial
// column.
func StatusIn(eff config.Effective, facts replay.Facts) string {
	switch f := facts.Plain(replay.Status).(type) {
	case replay.Unset:
		return eff.Columns.Initial().Name()
	case replay.Settled:
		if c, ok := eff.Columns.Resolve(f.Value); ok {
			return c.Name()
		}
		return f.Value
	}
	panic(fmt.Sprintf("evaluate: %T is not a PlainField", facts.Plain(replay.Status)))
}
