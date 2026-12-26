// Package field defines field types, value parsers, built-in field
// declarations, selector atoms, and the CLI value literal grammar.
//
// Selector atoms provide a single predicate syntax shared by transition
// requirements and path selectors. Package field sits below both config and
// address so neither depends on the other.
package field
