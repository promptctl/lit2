# Derivation

How every machine computes the same backlog from the same events, and where each
derived value is calculated.

## Diagnosis

Writes happen without central coordination. Two checkouts work offline and later
sync; both must converge on the exact same backlog with no lost edits and every
conflict surfaced explicitly. If a writer stores a value that a rule also
computes, those two sources can diverge with no way to tell which is authoritative.
A write that records a computed position ("index 4") instead of user intent
becomes stale as soon as a concurrent write lands. Wall clocks skew across
machines, so ordering events by wall-clock time produces different results on
different machines. Meanwhile, time-sensitive state (whether a claim has expired
or a ticket has gone stale) depends on the current time and cannot be stored
statically.

## Guiding policy

Store only append-only intent events, and derive current state with pure
functions split into two stages: **replay**, a deterministic function of events
alone (including workspace rules evaluated under the workspace configuration
active at each event's position), and **evaluate**, a pure function of replayed
state, the active configuration, and the reader's current timestamp `now`. Every
read runs `evaluate` on replayed state, and every write is validated against
that same view.

## Actions

**Deterministic causal order without wall clocks.** Replay processes events in a
total order computed solely from event headers, so the same event set produces
identical state regardless of arrival order, whether replayed from scratch or
resumed from a snapshot. An event created after observing an earlier event
always sorts after it, so an update based on prior state supersedes that prior
state everywhere. Truly concurrent events are ordered by deterministic
tiebreaking: `lit2` guarantees convergence rather than wall-clock recency.
Serves: Data.
Spec: `specifications/replay.md`; ordering fields are defined in
`specifications/events-and-store.md`.

**Events record intent, not precomputed state.** A write records the requested
change in terms that remain valid under concurrent edits: rank this lane above
that lane, or replace these specific observed write IDs with a new value. The
verb layer compiles CLI operations into intent events.
Serves: Data.
Spec: `specifications/events-and-store.md`, "Intent".

**Wall time is metadata, never causal order.** Every event records its writer's
wall-clock timestamp. Elapsed durations and TTL checks use `recorded-at`, while
event ordering never does. Queries about when something last changed take the
maximum `recorded-at` among matching events. Clock skew between writers is
reported as an advisory rather than trusted for ordering or silently ignored.
Serves: Data.
Spec: `specifications/replay.md`.

**Time-dependent values are computed on read.** Claim expiry, staleness,
`unmet_requirements`, `rollup`, `check` fields, and computed labels are
calculated by `evaluate` on read using the active configuration and `now`, so
they stay accurate as time passes while replayed state remains cacheable.
Clock-free structural derivations (`stage` and `children_stage`) are pure
functions of replayed items and a workspace version, shared by workspace rules
during replay and `evaluate` on read. Reads never write events.
Serves: Data, Performance.
Spec: `specifications/replay.md`.

**Conflicts are represented explicitly in state.** When concurrent offline
writes conflict, replay retains the competing candidates deterministically on
the affected node alongside an advisory. Concurrent edits to encrypted text
fields retain both candidates so a user with tier access can inspect and resolve
them with an ordinary write. `/integrity` lists all unresolved conflicts and
rejected or unapplied events in one place.
Serves: Data.
Spec: `specifications/replay.md`.

**Replay accounts for every event.** Every readable event is either applied or
explicitly recorded as rejected or unapplied. An event from a newer schema or
unknown kind is preserved byte-for-byte and counted, never dropped or guessed
at, and writes that would overwrite unrecognized state on that item are refused.
A workspace can set `min-reader-version` to prevent outdated binaries from
writing to the store.
Serves: Data.
Spec: `specifications/events-and-store.md`; version gating is in
`specifications/workspace-file.md`.

**Strict replay determinism.** Any change to replay semantics increments the
replay version constant so cached snapshots from older replay logic are never
reused.
Serves: Data.
Spec: `specifications/replay.md`.
