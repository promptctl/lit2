# Fold and evaluate

Carries out `strategy/derivation.md`.

## Two functions

Every derived value is computed in one of two places.

- **`fold(events) → state`**, a pure deterministic function of events: nodes,
  fields (including `schedule_state` moves written by people and computed by
  workspace rules), comments, labels applied, links, lanes, their order and
  their rank, checklists, lane claimants, the applied workspace versions and
  which is in force, and every unresolved concurrent contradiction or
  post-merge rule cycle as a value on the thing it concerns.
- **`evaluate(state, config, now) → view`**, a pure function of folded
  state, the active workspace version and `now`: `unmet_requirements`, claim
  expiry, staleness, `stage`, `children_stage`, `rollup`, derived `check`
  fields, and labels computed from a `where` selector.

`stage` and `children_stage` are pure, clock-free, tier-free functions of
folded items and a workspace version: the fold reads them under the workspace
version in force at an event's position when evaluating rules, and evaluate
reads them under the active workspace version on read.

## Order

The fold orders stored events by `(causal-position, writer-id, event-id)`, a
total order every machine computes identically, and applies them by pure
per-type rules. Workspace rule transitions triggered by an event occupy
`(causal-position, writer-id, event-id, step)` for `step = 1, 2, …`, where the
stored event itself is `step = 0`. How `causal-position` advances is the event
model's (`specifications/events-and-store.md`).

Which transition superseded which is that extended total order's question
alone: an item's `schedule_state` is its newest transition in that order,
whether written by a person or computed by a rule, and a lane's claimant is
determined by its latest claim event. Because a writer who has folded an event mints its next
event at a strictly greater `causal-position`, a later hand move always sorts
after any rule transition that earlier event triggered.

A question that asks *when*, such as a claim's last refresh or an item's last
touch, is answered by the largest `recorded-at` among the events that qualify
(`INV:wall-time-is-data`). The total order cannot answer it, because between
concurrent events it is a tiebreak, not a sequence in time.

The fold may not be partitioned or parallelized by subject:
`place X above Y` concurrent with `place Y above X` has different subjects
and contradictory content, and workspace rules read and write across parent
and child items; only the one total order settles both identically everywhere.

## Rule replay

After each applied event in total order, the fold evaluates enabled workspace
rules (`specifications/workflows.md`, "Rules") from the workspace version in
force at that event's position:

1. Seed a FIFO queue with the hook events (`enter`, `leave`, `wrote`) raised
   by the applied event, if it changed state.
2. Pop the next hook event and resolve enabled rules for its subject node in
   rule-address order ascending.
3. For each rule whose `on` matches the hook event and whose `where` holds on
   the subject in the current state, apply its fixed-value `write` targets in
   declaration order:
   - **No-op:** if the target `(node, field)` already uncontestedly holds that
     exact value, nothing changes and no hook event is queued.
   - **Cycle:** if `(node, field)` already had that target value earlier in
     this event's chain (including its value before step 0), the chain has
     cycled. At a local command write, the whole command transaction is
     refused and nothing is appended. During replay of merged history, where
     no command is running, the cycle-closing write is skipped, the chain
     stops for that field, and the cycle is recorded on `/integrity` naming
     the trigger event, the rule and the path.
   - **Transition:** otherwise update `(node, field)` at the next `step` index,
     attributed to `rule <name>` with `recorded-at` taken from the triggering
     event, and push the hook events that change raises onto the queue.

Because rule writes assign only literal structural scalar values from a finite
configuration and no `(node, field)` may revisit an earlier value, every chain
terminates in bounded steps.

Rule moves do not run the column requirement gate
(`specifications/columns-and-requirements.md`, "The requirement gate") and are
authorized by the applied workspace rule rather than by the triggering event's
principal (`specifications/access.md`, "Verification").

## The contract

`INV:deterministic-fold`: the same event set gives equal state on every
machine, in any arrival order, from genesis or from a snapshot. The fold is
deterministic: no clock reads, no tier decryption keys, no map-iteration
order, no filesystem or environment input. No arbitrary user code runs in the
fold; only the declarative workspace rules carried inside applied
configuration events are interpreted.

The **fold version** is an explicit constant that bumps with any change to a
fold rule, config schema rule or rule-selector semantics, which invalidates
every snapshot. The snapshot's content and key are the fold's; its bytes are
the store's (`specifications/events-and-store.md`).

Determinism is tested as equality between independent folds of one event
set, through the state's own equality and never through a pinned
serialization.

## Time enters at the edges

Evaluate compares each writer's largest `recorded-at` to `now`. A writer
ahead of `now` by more than a tenth of the reader's freshness window is
surfaced as an advisory naming that writer and the reader's own checkout,
because a fast writer and a slow reader look identical from here: on a slow
machine every active writer appears ahead, and the advisory is how that
machine learns its own clock is behind.

## Contradictions are values

Each class of contradiction is settled by its own rule, below. Each line of
`/integrity` names the write that clears it.

- **A field.** Concurrent writes to one field remain active candidates in the
  fold, identified by `(event-id, step)`; `get` prints each candidate with its
  attribution and timestamp. A subsequent write lists, in `replaces`, the
  candidates it observed and supersedes, so a `set` by a writer that has folded
  both resolves the conflict, whereas a concurrent write that observed neither
  becomes a third candidate. No diverged state exists.
- **Prose.** Concurrent rewrites of a title, a description or any declared
  `text` field to different text are not settled by a rule: the field renders
  as conflicted with both texts addressable, and the resolution is another
  event from whoever judges the merge, a holder of the field's tier. The fold
  compares envelope commitments, not envelope bytes, so two writes of the same
  text are one value (`INV:opaque-envelope`). A checkout that cannot read the
  tier reports which tier is needed and leaves the conflict for a keyholder.
