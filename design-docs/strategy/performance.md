# Performance

How lit keeps every command fast enough to call in a loop as history grows.

## Diagnosis

State is derived by replaying the event log, and replaying every event from scratch on each command so cost grows with history rather than with active work. Every
command also opens every writer's log and ref, and the store must be verified
in full the first time a clone adopts it, which is the most expensive thing
lit ever does. One machine holds many stores, each syncing in the background,
so background work compounds across them. And rank is the most contended
object in the system, reordered constantly by the whole fleet, which makes it
the most frequently replayed operation.

## Guiding policy

Make the cost of a command track what changed since it last ran: read from a
disposable snapshot and replay only newer events, and keep history bounded
by rewrites that compact it.

## Actions

**A disposable snapshot.** Reads come from a local materialized state that
remembers how far into each writer's log it has replayed, so commands replay
only new events. Snapshots are purely an optimization: deleting a snapshot
simply triggers one full replay with no effect on correctness. Correctness never depends on it.
Serves: Performance, Data.
Spec: `specifications/events-and-store.md`, "Cache".

**Replay-version upgrades rebuild snapshots once per store.** Snapshots include
the replay version in their key, so changing replay logic invalidates existing
snapshots once; the next command replays from the initial enrollment and writes
a new snapshot.
Nothing runs at install time.
Serves: Performance.
Spec: `specifications/events-and-store.md`, "Cache".

**History stays bounded.** Compaction is a rewrite that squashes ranges
within windows that preserve each item's state at every transition,
so cost can track active work rather than all history ever written. No
storage budget depends on compaction running.
Serves: Performance, Impact on git.
Spec: `specifications/events-and-store.md`, "Rewrite".

**Reads traverse replayed state.** The snapshot stores the replayed lane
order, so a new rank intent applies to a known order, and `/next` is one walk
of the lane order.
Serves: Performance.
Spec: `specifications/replay.md`, `specifications/events-and-store.md`.

**Background work is debounced and bounded.** Sync runs in a detached process
a write schedules, and a read starts one only when the last fetch is older
than the debounce, so many stores on one machine do not stampede.
Serves: Performance.
Spec: `specifications/events-and-store.md`, "Sync".

**Budgets are measured on realistic corpora.** Uniform random events would
understate replay cost, so the harness runs against corpora shaped like real stores
at ten times their depth and breadth, and command latency is measured on a
machine running a full fleet's background sync, not on a quiet one.
Serves: Performance.
Spec: `specifications/budgets.md`, which defines the figures, their role
as targets, the corpora and the harness contract.
