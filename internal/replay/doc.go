// Package replay derives workspace state deterministically from stored events.
//
// replay(events) → state processes events in the total order defined by
// events.OrderKey (causal position, writer, event id) via events.Compare.
// Replaying the same event set in any stream arrival order produces equal
// state because every underlying CRDT shape (origin, multi-value register,
// observed-remove set) is commutative and idempotent. Replay reads neither
// the wall clock nor workspace configuration. Replay scans and deduplicates
// records, verifies signatures, and applies each authorized event in order.
package replay
