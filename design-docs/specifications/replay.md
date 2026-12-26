# Replay and evaluate

Carries out `strategy/derivation.md`.

## Two functions

Every derived value is computed in one of two stages:

- **`replay(events) → state`**, a pure deterministic function of events: nodes,
  fields (including `schedule_state` moves written by users and computed by
  workspace rules), comments, applied labels, links, lanes, lane membership and
  rank order, checklists, lane claimants, applied workspace versions and which
  version is active, and every unresolved concurrent conflict or post-merge rule
  cycle recorded on the affected node.
- **`evaluate(state, config, now) → view`**, a pure function of replayed state,
  the active workspace version, and `now`: `unmet_requirements`, claim expiry,
  staleness, `stage`, `children_stage`, `rollup`, derived `check` fields, and
  labels computed from a `where` selector.

`stage` and `children_stage` are pure, clock-free, tier-free functions of
replayed items and a workspace version: event replay computes them against the
workspace version active at an event's causal position when running workspace
rules, and `evaluate` computes them against the active workspace version on
read.

## Order

Event replay orders stored events by `(causal-position, writer-id, event-id)`, a
total order that every machine computes identically, and applies them using pure
per-type rules. Workspace rule transitions triggered by an event occupy
`(causal-position, writer-id, event-id, step)` for `step = 1, 2, …`, where the
stored event itself is `step = 0`. Causal-position advancement is defined in
`specifications/events-and-store.md`.

That extended total order alone determines which transition superseded which: an
item's `schedule_state` is its latest transition in that order, whether written
explicitly or computed by a rule, and a lane's claimant comes from its latest
claim event. Because a writer that has replayed an event mints its next event at
a strictly greater `causal-position`, a subsequent manual move always sorts
after any rule transition triggered by the earlier event.

Wall-clock questions — such as a claim's last refresh or an item's last update —
use the largest `recorded-at` timestamp among qualifying events
(`INV:wall-time-is-data`). The causal total order cannot answer elapsed-time
questions because for concurrent events it is a deterministic tiebreaker, not a
wall-clock sequence.

Event replay cannot be partitioned or parallelized by target node:
`place X above Y` concurrent with `place Y above X` targets different nodes
with conflicting outcomes, and workspace rules read and write across parent and
child items; a single total order resolves both identically on every machine.

## Rule replay

After each applied event in total order, replay evaluates enabled workspace
rules (`specifications/workflows.md`, "Rules") from the workspace version active
at that event's position:

1. Seed a FIFO queue with the hook events (`enter`, `leave`, `wrote`) raised
   by the applied event, if it changed state.
2. Pop the next hook event and resolve enabled rules for its subject node in
   ascending rule-address order.
3. For each rule whose `on` matches the hook event and whose `where` matches
   the subject in the current state, apply its fixed-value `write` targets in
   declaration order:
   - **No-op:** if the target `(node, field)` already uncontestedly holds that
     exact value, nothing changes and no hook event is queued.
   - **Cycle:** if `(node, field)` already held that target value earlier in
     this event's chain (including its value before step 0), the chain has
     cycled. During a local write command, the entire transaction is refused and
     nothing is appended. During replay of merged history, where no command is
     running, the cycle-closing write is skipped, the chain stops for that
     field, and the cycle is recorded on `/integrity` naming the trigger event,
     the rule, and the path.
   - **Transition:** otherwise update `(node, field)` at the next `step` index,
     attributed to `rule <name>` with `recorded-at` copied from the triggering
     event, and push the resulting hook events onto the queue.

Because rule writes assign only literal structural scalar values from a finite
configuration and no `(node, field)` may revisit an earlier value, every chain
terminates in bounded steps.

Rule moves bypass the column requirement gate
(`specifications/columns-and-requirements.md`, "The requirement gate") and are
authorized by the active workspace rule rather than by the triggering event's
principal (`specifications/access.md`, "Verification").

## The contract

`INV:deterministic-replay`: the same event set produces identical state on every
machine, regardless of arrival order, whether replayed from the initial
enrollment or incrementally from a snapshot. Event replay is strictly
deterministic: no clock reads, no tier decryption keys, no map-iteration order
dependence, and no filesystem or environment reads. No arbitrary user code runs
during replay; only declarative workspace rules stored inside applied
configuration events are interpreted.

The **replay version** is an explicit constant incremented whenever a replay
rule, configuration schema rule, or rule-selector rule changes, invalidating
existing snapshots. Replay defines the snapshot's logical content and cache key;
the store manages its serialized bytes on disk
(`specifications/events-and-store.md`).

Determinism is tested by checking structural state equality across independent
replays of the same event set rather than comparing serialized bytes.

## Clock skew advisories

`evaluate` compares each writer's largest `recorded-at` timestamp against `now`.
A writer ahead of `now` by more than one tenth of the reader's freshness window
produces an advisory naming that writer and the reader's checkout. From the
reader's perspective, a fast remote clock and a slow local clock look identical:
if the local machine's clock is behind, every active peer appears ahead, making
the clock skew obvious.

## Concurrent conflicts

Each kind of concurrent conflict is resolved by a deterministic rule, and each
entry on `/integrity` shows the write command that resolves it:

- **Scalar fields.** Concurrent writes to the same field remain active
  candidates in replayed state, identified by `(event-id, step)`; `get` prints
  each candidate with its attribution and timestamp. A subsequent write lists in
  `replaces` the candidates it observed and supersedes, so a `set` by a writer
  that has replayed both resolves the conflict, whereas a concurrent write that
  observed neither becomes a third candidate. Replicas never diverge.
- **Text fields.** Concurrent edits to `title`, `description`, or any declared
  `text` field with different content are not silently overwritten: the field
  renders as conflicted with both values addressable, and a user with access to
  the field's tier resolves it with a new `set`. Replay compares envelope
  commitments rather than ciphertext bytes so two concurrent writes of identical
  text converge automatically (`INV:opaque-envelope`). A checkout without the
  tier key reports which tier is required and leaves the conflict intact.
