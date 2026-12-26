// Package config parses .lit/workspace.toml into a validated Schema value.
//
// Load parses and validates the active workspace configuration (levels,
// columns, labels, checks, links, and custom fields), reporting all syntax and
// structural errors including column-graph validation. It sits above replay
// (which does not depend on workspace configuration) and above field (whose
// field kinds and selector atoms it uses). It also owns the unified field
// lookup table for built-in fields, custom fields, and named checks.
package config
