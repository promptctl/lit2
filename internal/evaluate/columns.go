package evaluate

import (
	"fmt"

	"github.com/promptctl/lit2/internal/config"
	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/field"
	"github.com/promptctl/lit2/internal/replay"
)

// Column represents an item's resolved column in its effective column graph,
// or an undeclared column name when a later configuration removed it without an alias.
type Column struct {
	Name     string
	Terminal bool
	Declared bool
}

// ColumnIn resolves the column recorded in facts against eff.
func ColumnIn(eff config.Effective, facts replay.Facts) Column {
	name := StatusIn(eff, facts)
	if c, ok := eff.Columns.Resolve(name); ok {
		return Column{Name: name, Terminal: c.IsTerminal(), Declared: true}
	}
	return Column{Name: name}
}

// Removed reports whether facts hold the deleted tombstone set by rm `[LAW:one-source-of-truth]`.
func Removed(f replay.Facts) bool {
	s, ok := f.Plain(events.MustName(string(field.Deleted))).(replay.Settled)
	return ok && s.Value == "true"
}

// Column returns leaf id's resolved column under its effective graph.
func (v View) Column(id events.ItemID) (Column, error) {
	eff, err := Effective(v.schema, ItemAncestry(v.state, v.schema, id))
	if err != nil {
		return Column{}, err
	}
	return ColumnIn(eff, v.item(id).Facts), nil
}

// Leaf reports whether item id is a level-1 leaf item.
func (v View) Leaf(id events.ItemID) bool {
	l, ok := v.item(id).Level.(replay.Leveled)
	if !ok {
		panic(fmt.Sprintf("evaluate: %s is placed at no level", id))
	}
	return l.Leaf()
}

// item returns the replayed item id, which must exist.
func (v View) item(id events.ItemID) replay.Item {
	return v.state.Item(id).(replay.Found).Item
}
