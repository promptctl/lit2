# Derivation

How every machine reads the same backlog from the same events, and where each
derived value is computed.

## Diagnosis

No write is coordinated. Two machines write offline for a day and then meet;
each must end with the same backlog as the other, with nothing lost and every
disagreement visible. A value stored by a writer that some rule could also
compute has two sources, and when they disagree nothing determines which is
right. A
write that records a result ("position 4") instead of an intent becomes false
the moment a concurrent write lands. Wall clocks on different machines skew,
so any order built on them differs between machines. And many answers depend
on the present (has a claim lapsed, has a ticket gone untouched), which no
stored value can keep current.

## Guiding policy

store only facts, as intents, and derive everything else with pure functions
sorted into two stages: the **fold**, a deterministic function of events alone
(including workspace rules evaluated under the applied workspace version in
force at each event's position), and **evaluate**, a function of folded state,
the active configuration and the reader's `now`. Every read is evaluate over
the fold, and every write is judged against the same view.

## Actions

**One total order with no wall clock.** The fold applies events in an order
every machine computes identically from the events themselves, so the same
event set gives equal state in any arrival order, from genesis or from a
snapshot. An event minted because its writer saw another always sorts after
it, so a decision made in view of the state it changes is the one that
stands. Between genuinely concurrent events the order is deterministic
arbitration: lit promises convergence there, not recency.
Serves: Data.
Spec: `specifications/fold.md`; the order's inputs are in
`specifications/events-and-store.md`.

**Events carry intent, not derived state.** A write records what the writer
meant in terms that stay meaningful whatever happened concurrently: place
this lane above that one, replace the values I saw with this one. The verb
layer compiles each write into such intents.
Serves: Data.
Spec: `specifications/events-and-store.md`, "Intent".

**Wall time is data, never order.** Every event carries its writer's own
clock reading. Durations read it; which event superseded which never does.
When a question asks *when*, its answer is the largest recorded time among
the events that qualify. A writer's clock running ahead or behind is
surfaced as an advisory rather than trusted or hidden.
Serves: Data.
Spec: `specifications/fold.md`.

**Time enters at the edges.** Expiry, staleness, `unmet_requirements`, `rollup`,
`check` fields and computed labels are computed by `evaluate` on every read
against the active configuration and `now`, so they update as facts change and
the fold's output stays cacheable. Clock-free structural derivations (`stage`
and `children_stage`) are pure functions of folded items and a workspace
version, readable both by workspace rules during replay and by evaluate on
read. A read writes no event.
Serves: Data, Performance.
Spec: `specifications/fold.md`.

**Contradictions are values.** The one class of contradiction only concurrent
offline writers produce, two individually legal writes that are jointly
contradictory, is settled by a deterministic rule for that structure and kept
as a value on the thing it concerns, with an advisory. Concurrent rewrites of
prose are not settled by any rule: both texts are kept and addressable, and
the resolution is another write from whoever judges it. `/integrity` is the
one list of what the fold could not settle silently.
Serves: Data.
Spec: `specifications/fold.md`.

**The fold is total.** Every event in the readable set is applied or
explicitly surfaced. An event a reader cannot interpret is retained byte for
byte and counted, never dropped or guessed at, and mutations that would race
it are refused; failure to decode is never treated as absence. A workspace can
gate writers too old to read what its store contains.
Serves: Data.
Spec: `specifications/events-and-store.md`; the gate is in
`specifications/workspace-file.md`.

**Determinism has no exceptions.** A change to any fold rule is a new fold
version, so no machine mixes two folds' outputs.
Serves: Data.
Spec: `specifications/fold.md`.
