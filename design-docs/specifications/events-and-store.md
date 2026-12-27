# Events and the store

Carries out `strategy/storage-and-sync.md`.

## Event model

An event is `(type, schema-version, subject, payload, attribution,
config-ref, policy-version, causal-position, recorded-at, signature-slot)`.

- **Signature.** The signature covers a **header**: every field but the
  payload, plus a salted hash committing to the payload. It never covers the
  payload itself or any other event. A rewrite that replaces or drops a
  payload therefore leaves the author's signature valid: it still proves who
  made which change where, and a verifier reports the payload as rewritten,
  pointing at the rewrite event and its own signature. The salt travels with
  the payload and is erased with it, so a low-entropy value cannot be
  recovered by guessing its hash. The signature slot names its crypto suite.
- **Subject.** Every event names its `subject` one way, by `NodeID` ("Ids"):
  the workspace root has a fixed `NodeID`, and every work item, comment,
  checklist entry, lane and policy member is named by its own `NodeID`.
- **Attribution** is `(checkout, principal, agent)`
  (`specifications/access.md`, "Identity").
- **`config-ref`** is the git blob id, in the code repository's object
  format, of the active workspace version the writer ran under
  (`specifications/workspace-file.md`, "Applying a version").
  **`policy-version`** is the active policy version in the writer's replayed state
  (`INV:config-versioned`).
- **`causal-position`** is a Lamport timestamp with the Lamport advance
  rule: a writer mints its next event at `1 + max(its own last counter, the
  highest causal-position among all events it has replayed)`. Observing an
  event always places your next event after it, so an intent minted because
  you saw something supersedes that something on every machine. A plain
  per-writer sequence number was rejected because a deliberate override
  could sort before the event it overrides. Within a command's batch the
  counter advances per event: a command minting k events occupies k strictly
  increasing positions, so the total order never leans on payload iteration
  order.
- **Total order** is `(causal-position, writer-id, event-id)`, computed
  identically on every machine and needing no wall clock. The event id is
  needed because two concurrent commands in one checkout can observe the same frontier and so
  mint one `(writer, position)`.

## Wall time

`recorded-at` is the writer's clock reading when it minted the event, stored
as read. It is data, not order (`INV:wall-time-is-data`). Durations read it:
how long a ticket has been in progress, how long since it was last touched,
whether a claim has outlived `claim_ttl`.

A writer's `recorded-at` is always its own local clock reading, never copied
forward from replayed remote events. Otherwise one fast clock would propagate
future timestamps to every writer that replayed its events, and every claim they
refreshed would read as fresh until real time caught up.

## Intent

Events carry **intent, not derived state**. The verb layer compiles every
write into intent events:

| on the command line | events minted |
|---|---|
| `set x/title "…"`, `set x/schedule_state review`, or `set x/checklist/<id>/state done` | `field.set {subject, field, value, replaces}`, where `replaces` lists the `(event-id, step)` candidates the writer observed and supersedes; conflict resolution in replay follows the field's schema descriptor (multi-value conflict on ordinary scalars, causal total-order LWW on `schedule_state`, and final `done`/`abandoned` winning over `pending` on checklist `state`); mints nothing and echoes `(unchanged)` when the field already uncontestedly equals `value` |
| `add x/labels ready` / `rm x/labels/ready` | `member.add {subject: x, field, member}` / `member.rm {subject: x, field, member, observed}`, `observed` the adds the writer saw |
| `set x/labels '[a, b]'` | one `member.rm` per element removed, one `member.add` per element added |
| `add x/relates_to '{item: y, type: blocker}'` / `rm 'x/relates_to/(item=y type=blocker)'` | `relation.add {subject: from, target: to, type}` / `relation.rm {subject: from, target: to, type, observed}` normalized to the relationship type's canonical endpoint direction (`(x, y, blocker)` whether written from `x` as `blocker` or from `y` as `blocks`, and `(min(id), max(id), type)` for symmetric types), authorized against `add`/`rm` on `relates_to` for both endpoints |
| `add <parent>/children '{…}'` | `node.create {subject: id, parent, list: children, level}`, plus initial `field.set` (and any `member.add` or `relation.add`) events on `id` |
| `add x/comments "…"` | `node.create {subject: id, parent: x, list: comments}` with `field.set` for `body` on `id` |
| `rm x/comments/<id>`, which is `set x/comments/<id>/deleted true` | `field.set {subject: id, field: deleted, value: true}` on the comment node |
| `add <node>/lanes/datetime '[dee, b64]'` | `node.create {subject: id, parent: node, list: lanes, name: datetime}`, then `lane.place {subject: id, item, after}` per member |
| `set <node>/lanes/datetime '[b64, dee, fw9]'` | one `lane.place` per member whose predecessor changed |
| `add x/checklist '["…", "…"]'` | `node.create {subject: id, parent: x, list: checklist}` with `field.set` for `body` and `state: pending` on `id` |
| `set <lane>/rank '{above: y}'`, `'{below: y}'`, `top`, `bottom` | `rank.place {subject: lane, above \| below \| top \| bottom}` |
| `set /levels/1/columns/impl/entry '[…]'` | no event: an edit to `.lit/workspace.toml` in the working tree, echoed as such |
| `lit2 config commit` | an apply on the root `NodeID` carrying the version's bytes (`specifications/workspace-file.md`, "Applying a version") |
| `rm x`, which is `set x/deleted true` | `field.set {subject: x, field: deleted, value: true}` |
| `add <lane>/claim` / `rm <lane>/claim` | `claim.take {subject: lane}` / `claim.release {subject: lane}` |
| any write with `--reason "…"` | the reason on every event the write mints, an encrypted text envelope |
| `rm x --purge` | a rewrite naming `x` ("Purge") |

## Ids

The workspace root has a fixed well-known 128-bit `NodeID`. Every other
`NodeID` — an item's or a list element's such as a comment's, checklist
entry's, lane's or policy member's — is minted with no coordination, so ids
are collision-proof by construction: 128 random bits minted at `node.create`
and carried as the create event's `subject`. Replay reads it from there, so
where the event lands in a log is no part of identity, two offline checkouts
cannot mint one id, and a create replayed into another log keeps its id. A
purged id is never reused: a create with that id never arrives again, because
the purge drops it.

**Segment.** An id is rendered by its segment, a short form fixed at mint:
the shortest prefix of the id that no ID in this writer's replayed state shares, as
wide as the namespace's fill needs, so a later mint goes wider rather than
making an earlier segment ambiguous. Two offline writers can fix one segment
for two items; after sync that segment resolves to neither, the reader is
shown both, and each item keeps its id. A child renders as
`<parent>.<segment>` from its parent link, which is not part of the id.

**Rendering.** An item renders as `<prefix>-<topic>-<segments>`, for example
`lit-bootstrap-1f9.zc7`: the prefix is the label the active workspace version
supplies, and the topic is the item's own `topic` field
(`specifications/work-items.md`). Neither is part of the id, so a reader can
tell otherwise arbitrary segments apart, and changing either rewrites
nothing. An `@` reference in a text field is stored as `@<segments>` and rendered
with the current prefix and topic, so text references follow renames automatically. Parsing accepts the segments bare,
or under any prefix a version in this store's log has ever declared and any
topic the item has ever carried. It refuses a prefix none has declared,
naming it as another project's, and a topic the item never had, naming the
item's current rendering. A rendered form is display; the id is what agents
store.

## Schema versions

Every shipped event shape stays readable while any store may hold its
version. Readers hold a chain of pure upcasters (v1→v2→…) applied during
replay; a schema bump changes no bytes on disk.

A binary built from a working tree mints no event at a schema version no
published release carries, so a remote never holds events only a dev build
can read. Raising the schema a remote holds is a release's act, and
`min-reader-version` in the workspace file is how a workspace then gates
binaries too old to read it.

## Unknown events

A reader meeting an event type or version it cannot interpret
(`INV:preserve-unknown`) retains it byte for byte and surfaces one warning
naming the version gap. It never drops, never guesses, and never treats
failure to decode as absence.

`/next` lists any lane with a member carrying unread events as unreadable
and skips it. `set` on such an item is refused naming the version. Reads of
other items proceed. Once the workspace's `min-reader-version` exceeds the
binary's own, every command refuses, naming the version and the remedy.

## Log, segments and refs

**Checkout id.** Each checkout's id is a full-entropy 128-bit token minted
once into `<git-dir>/lit/checkout/id`, 32 lowercase hex digits and a
newline, which git deletes with the worktree. The short forms surfaces
render are display aliases, never identity. Ref names and replay's
writer-id tiebreak lean on its uniqueness, and at full entropy it holds even
between never-connected workspaces that later meet on one remote.

**Log.** A command appends its events to the writer's own append-only log
under the common dir, one record per event, and touches nothing else in the
store. A crash mid-append loses at most the record being written. A command
reads every writer ref head and every open log under the common dir, its own
and its sibling worktrees', so a sibling's write is visible to the next
command without a sync.

**Segments and the ref.** Sync seals the log into segment blobs of bounded
size and publishes one commit per writer, whose tree holds the writer's
segments, to `refs/lit/log/<checkout-id>`. No checkout ever writes another's
ref (`INV:single-writer-ref`). The ref is replaced on each push, never
advanced, because only its writer updates it. The events are the history
and the ref has none, so the remote holds, per live writer, one commit, one
tree and a few segment blobs, and the number of events never reaches git.
A writer's log is the source of its ref: its next sync re-publishes the full
tree over a ref that is missing or vandalized on the remote.

Rejected: one commit per command on a chained ref, which grows git with
every mutation; and a merged state file on one branch.

## The code repository's git

lit adds nothing to the code repository's refs or object database, and on
the remote its data lives under `refs/lit/` and nowhere else. A developer's
clone and fetch ask for `refs/heads/*` and `refs/tags/*`, so lit's refs and
the objects behind them are never transferred. Under protocol v2 the
advertisement is filtered by the prefixes asked for, so lit's refs are not
listed either; a protocol v0 client is sent every ref on every fetch and pays
in proportion to the ref count, which the sweep ("Ref sweep") keeps at live
checkouts plus unswept inbox refs. `specifications/budgets.md` carries the
check.

## Rewrite

A **rewrite** is an event appended to the rewriter's log that names the
events it drops, the payloads it replaces, and the ranges it squashes; a
mangled event is one more thing a rewrite replaces or drops. Replay
applies it on every replica the moment it arrives. Each writer then re-seals
its segments without the rewritten material and replaces its ref, and a
receiver accepts the new tree only when the events it lacks are the ones
rewrite events name (`INV:rewrite-is-an-event`). A rewrite re-seals
segments, never events, so surviving events keep their bytes and their
original signatures.

**Compaction** is the rewrite that squashes, keeping and dropping by address
within windows bounded by an item's create and its transitions, so the state
an item was in when it moved stays as it was validated when written. Rejected:
compaction by truncation, dropping old events with no rewrite event naming
them, because a replica could not tell it from corruption and the survivors'
signatures would prove nothing about what went; and a `gc` that edits
history in place. Snapshots accelerate; they never replace events.

### Purge

Purge, `rm x --purge`, removes one ticket the way a git history rewrite
removes content, in three parts.

- **The record.** A purge is an event appended to the purging checkout's own
  log. It names the ticket by its id and birth (`created_at`) and carries
  nothing else of the ticket. Nothing un-purges, and the purge event is what
  reaches other stores.
- **Replay.** Replay drops every event whose subject is a purged ID,
  wherever it sits and whenever it was minted: before the purge, or after it
  by a writer that had not yet received it. The ticket is gone from derived
  state on every machine the purge has reached, the moment it arrives,
  whatever that machine had done to it. Another ticket's events stay: an
  edge that names the purged id resolves to no edge, as an edge to an id that
  never existed does, and a mention in text stays text. Events whose subject
  is purged and which arrived after the purge are counted, and `/integrity`
  lists them with their writer, so a writer whose comment was dropped
  learns of it on its next command.
- **The rewrite.** Each checkout re-seals its own segments without the
  purged ticket's events, including those in the dead writers' and inbox
  trees it anchors, and pushes the new commit as a compare-and-swap against
  the one it replaced. A checkout writes only its own ref, so the purge
  completes as each writer next syncs, and replay filters out the purged events in the
  meantime. Once nothing reaches the objects, gc removes them: locally at
  the next gc, and on the remote only when its host collects garbage, as
  after any git force-push.

## Ref sweep

Writer refs are per checkout, and checkouts die. The store prunes refs whose
checkout is proven dead by the liveness evidence the claims derive
(`specifications/lanes-and-claims.md`); pruning trims the namespace, never
the events. Rejected: heartbeat signals for writer refs.

The sweep needs no shared ref and no exception to `INV:single-writer-ref`.
The sweeping checkout appends a sweep event to its own log and anchors the
dead writer's one tree from its own published commit, so the dead writer's
segments stay reachable from a live ref. The dead ref is then deleted,
locally and on the remote by a ref-deletion push, with a compare-and-swap
against the anchored commit.

The anchor tells stale from alive. A reappearing ref containing no events
beyond the anchored tree is stale and deleted again; a ref containing
events newer than the anchor proves the checkout is still active, so sync
retains it and replays the new events. A checkout whose own ref is absent, swept
locally under a shared common dir or deleted on the remote, keeps its log,
so its next sync publishes a tree holding everything the anchor holds and
more, which passes the liveness test. Two survivors racing to sweep one
corpse is harmless: sweep events are idempotent facts deduplicated during replay,
and each compare-and-swap delete has at most one winner.

## Inbox refs

Remote filing is the ordinary write path from a machine without a store:
mint events, seal them into one segment, and publish a commit holding it to
a fresh, uniquely named ref under `refs/lit/inbox/`. An inbox ref is a
writer ref with one segment and no checkout behind it. Any clone's receive
verifies inbox refs, replays them, and anchors them.

Rejected: mutating the remote's store in place from a storeless machine,
which needs a partial fetch the git transport cannot promise and a full lit
peer wherever a bug is filed.

## Sync

**Out.** A write schedules a detached `lit2 admin sync`, which seals this
checkout's log into segments and publishes its one commit, replacing its
ref. Replacing a ref only you write cannot conflict
(`INV:single-writer-ref`).

**In.** The same background sync fetches peers' refs and verifies each
writer's published segments before accepting them
(`specifications/access.md`, "Verification"). A read starts one when the
last fetch is older than the debounce. Arrival needs no merge: new events
simply exist locally, and the next command's staleness check replays them.
Evaluate compares local refs to remote-tracking refs and reads the last push
outcome, and reports either in one advisory line on read and on write.

**Transport.** The background sync process runs the user's own `git` binary
for push and fetch, so the user's credential helpers, `~/.ssh/config` and
`insteadOf` apply. The same binary writes every object and ref of lit's
repository. git creates that repository in the one format go-git reads
whole: SHA-1, refs as files, no automatic gc, and every object and ref
fsynced, which needs git 2.36 or later, so lit refuses an older git before
any write. go-git reads it in process and does no network I/O. A read never
mutates the repository: an unreadable ref or object is reported as an
unreadable stream without stopping other streams.

**Adoption**, the first clone of an existing workspace, fetches
`refs/lit/log/*` and `refs/lit/inbox/*`. Inbox events replay just like
ordinary fetched segments, so a newly initialized store immediately sees
remotely filed items. Joining a store verifies every
writer's segments from the initial enrollment forward (`specifications/access.md`,
"Enrollment and joining") and replays them. The first-adopt verification budget is
`specifications/budgets.md`.

Rejected: a compare-and-swap retry loop on one shared spine (a single data
branch, fetch-rebase-push). It is safe, but it serializes all writers
through retry contention, keeps a merge and replay step alive, and imports
the remote's availability into the write path.

## Rank

Rank is on lanes, and rank events are relative intents: place lane X above
or below lane Y, or at the top or bottom ("Intent"). Replay applies them
in causal total order. An intent whose anchor no longer exists when it arrives
places the subject at the bottom of the order, and `/integrity` names the
intent.

The snapshot stores the replayed lane order, so a new `rank.place` applies to a
known order.

## Cache

Reads come from a local materialized state under the common dir, keyed by
`(replay-version, ref heads, log lengths)` and updated incrementally by
replaying only events newer than the snapshot, which records the last consumed
segment and byte offset per writer. Each command checks writer ref heads and
open log lengths locally and replays any delta.

The snapshot cache requires no lock. Commands update the snapshot via atomic
rename; if two worktree processes race, the slower write is harmlessly
overwritten, and a corrupt or torn snapshot fails its checksum and triggers a
full replay.

The replay version (`specifications/replay.md`) is part of the cache key, so
bumping it invalidates each store's snapshot once. The next command performs
a full replay from the initial enrollment within the cold-cache budget and
writes a fresh snapshot.

## Export and import

`lit2 admin export` writes every event as one JSON document naming its
schema version. `lit2 admin import` replays such a document into a store as
this checkout's writes, each carrying its source attribution and time as
provenance. A create carries its id, so every item keeps its id.
