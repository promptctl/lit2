// Package evaluate computes derived views that depend on workspace
// configuration or the wall clock.
//
// evaluate(state, config, now) → view is a pure function of replayed state,
// the active workspace schema, and the current timestamp, performing no I/O.
// It computes effective labels, unmet requirements, claim expiry, parent
// rollout stages, and ready-item selection.
package evaluate
