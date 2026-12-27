package config

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/field"
)

// Table is the field table of one version: every built-in field and every
// field a level declares, each one row. It is the one answer to what a path
// names at a place, which templates, tests, paths, and help all read; if a
// field is not in it, it does not exist anywhere `[LAW:one-source-of-truth]`.
// Only Parse builds one.
type Table struct {
	rows   []Row
	levels []Level
}

// Row is one field row in the table: its path and its declaration.
type Row struct {
	At   field.Path
	Decl field.FieldDecl
}

// Path returns the field path the row answers to.
func (r Row) Path() field.Path { return r.At }

// at reports whether r exists at p.
func at(r Row, p field.Place) bool {
	return r.Decl.At.Holds(p)
}

// UnknownField is a path that names no row at its place. Known is every
// path that does, which is what help prints there.
type UnknownField struct {
	Path  field.Path
	Known []field.Path
}

// NotOnLevel is a path that names a row, but not at this place: status on
// a feature, children on a leaf.
type NotOnLevel struct {
	Path  field.Path
	Place field.Place
}

func (u UnknownField) Error() string {
	known := make([]string, len(u.Known))
	for i, k := range u.Known {
		known[i] = string(k)
	}
	return fmt.Sprintf("%s is no field here; the fields here are %s", u.Path, strings.Join(known, ", "))
}

func (n NotOnLevel) Error() string {
	return fmt.Sprintf("%s is a field, but not of %s", n.Path, PlaceName(n.Place))
}

// PlaceName formats a place for refusals and help text.
func PlaceName(p field.Place) string {
	switch p := p.(type) {
	case field.Root:
		return "the root"
	case field.DefaultParent:
		return fmt.Sprintf("a default_parent container for level %d items", p.Level.Int())
	case field.Leaf:
		return "a leaf item, at level 1"
	case field.Node:
		return fmt.Sprintf("an item at level %d", p.Level.Int())
	case field.Comment:
		return "a comment"
	case field.MemberEntry:
		return "a member of the policy"
	}
	panic(fmt.Sprintf("config: %T is not a Place", p))
}

// Find looks up the row path names at p `[LAW:single-enforcer]`.
func (t Table) Find(p field.Place, path field.Path) (Row, error) {
	named := false
	for _, r := range t.rows {
		if r.Path() != path {
			continue
		}
		if at(r, p) {
			return r, nil
		}
		named = true
	}
	if named {
		return Row{}, NotOnLevel{Path: path, Place: p}
	}
	var known []field.Path
	for _, r := range t.Rows(p) {
		known = append(known, r.Path())
	}
	return Row{}, UnknownField{Path: path, Known: known}
}

// Named returns every field declaration matching path on items of any level.
func (t Table) Named(path field.Path) []field.FieldDecl {
	var out []field.FieldDecl
	for _, r := range t.rows {
		if r.At == path && r.Decl.At.OfItems() {
			out = append(out, r.Decl)
		}
	}
	return out
}

// Rows returns the rows at p, sorted by path.
func (t Table) Rows(p field.Place) []Row {
	var out []Row
	for _, r := range t.rows {
		if at(r, p) {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b Row) int { return cmp.Compare(a.Path(), b.Path()) })
	return out
}

// Places returns every place declared by this version, top first.
func (t Table) Places() []field.Place {
	out := []field.Place{field.Root{}}
	for n := len(t.levels); n >= 1; n-- {
		l, _ := events.ParseLevel(n)
		if t.levels[n-1].DefaultParent != "" {
			out = append(out, field.DefaultParent{Level: l})
		}
		out = append(out, field.ItemPlace(l))
	}
	return append(out, field.Comment{}, field.MemberEntry{})
}

// Origins counts rows by origin: built-in fields and declared fields.
func (t Table) Origins() (builtin, declared int) {
	for _, r := range t.rows {
		if r.Decl.Origin == field.Builtin {
			builtin++
		} else {
			declared++
		}
	}
	return builtin, declared
}
