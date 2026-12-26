// Package verbs executes get, set, add, and rm against typed addresses and
// compiles mutations into event drafts.
//
// Operands expand into target-and-field writes, which compile into event
// drafts and change summaries. Any invalid operand rejects the entire command
// `[LAW:single-enforcer]`. Package verbs performs no signing or storage I/O;
// package root mints and appends the resulting frame, validates it against
// replay and transition gates, and formats output via Echo.
package verbs
