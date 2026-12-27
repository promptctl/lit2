# Lanes, claims and next

Carries out `strategy/parallel-work.md`.

## Lanes

A **lane** is an ordered list node, `<node>/lanes/<name>`, on any node
including the root. Its members are level-1 items from anywhere in the tree,
and its order is sequence. A level-1 item belongs to at most one lane: adding
it to another moves it, and the echo shows the removal from the old one. A
level-1 item's `lane` field is derived from membership. A level-1 item in no
declared lane is its own one-member lane at `/lanes/<id>`, so it has a rank
path like any other. Items above level 1 belong to no lane.

```
add /lanes/datetime '[dee, b64, fw9]'       create, one place per member
set /lanes/datetime '[b64, dee, fw9]'       reorder: one edit, echoed as a diff
rm /lanes/unfiled                            dissolve: every member becomes its own lane
```

Adding one-member lanes' tickets to a lane dissolves those lanes, echoed. A
lane's order sequences its members so `/next` serves its first unfinished member
(its head): in `[dee, b64, fw9]`, `/next` serves `dee` until `dee` enters a
`terminal` column, then advances to `b64`. A lane says "these, in this order"; a
`blocker` entry in `relates_to` says "that ticket, over there, first", and may
connect any two items.

**Identity.** A lane is identified by its name on its node. Creating a lane
at an existing `(node, name)` is idempotent. Two concurrent offline creations of the same
lane replay into a single lane merging members from both in causal total
order, with an advisory naming both creators: `[dee, b64]` and `[dee, fw9]`
merge to `[dee, b64, fw9]` on every machine.

**Head.** A lane's head is its first member whose `schedule_state` column is
not `terminal`. A lane is unfinished while it has one.

**Rank is on lanes, not tickets.** A ticket has a position in its lane, and
the lane has a rank in one order over all lanes. Rank is written as a
relation, `set /lanes/datetime/rank '{above: /lanes/help}'`, `'{below: …}'`,
`top` or `bottom`; how replay applies rank intents is defined in
`specifications/events-and-store.md`, "Rank". A new lane ranks last. Reranking
never changes which checkout claims a lane.

**Reading.** `get /lanes` in rank order prints the backlog, showing each lane's
claimant and each head's `unmet_requirements`. `get /lanes/datetime` prints the
members in order with each member's `schedule_state`, and the lane's claim:

```
/lanes/datetime  rank 4   claim this checkout
  dee   impl
  b64   backlog
  fw9   backlog
```

## Checkouts and claims

A **checkout** is one working directory of the repository: the primary clone
or a linked worktree. It is the durable unit of a work stream. Sessions,
agents and humans come and go inside it. Each checkout has a checkout id, and
every event is attributed to `(checkout, principal, agent)`
(`specifications/access.md`, "Identity"). Claims key on the checkout id.

A **claim** assigns a lane to a checkout, recorded by claim events in the
shared store. Replay computes the latest claimant from those events; evaluate applies
`claim_ttl` and liveness. A ticket's `claim` reads its lane's claim and is not
settable.

**Claim events.**

- A start, a transition of a level-1 item out of its initial column, writes a
  claim event for the item's lane, and the echo shows it:
  `⇒ dee/claim = this checkout`. Moving an item above level 1 (by hand or by
  rule) writes no claim event.
- The explicit take, `add <lane>/claim`, writes one.
- The release, `rm <lane>/claim`, clears the claim until the next claim event.

Finishing a ticket does not establish a claim, and neither do grooming edits,
comments, ranking or label changes, so a drive-by comment from another
checkout cannot capture a lane. The lane remains claimed when its head finishes.

### The claim predicate

A claim by checkout S on lane L needs all of these:

1. **L is unfinished.**
2. **S wrote the latest claim event on L.** "Latest" is replay's causal total
   order, `(causal-position, writer, event-id)`, so a takeover written on a
   machine with a slow clock still supersedes an earlier claim it observed. Replay
   orders claimants by that total order: `claim` is the latest, `contested`
   the rest.
3. **The claim is fresh.** Any event by S on L's members refreshes it, so
   working commentary keeps a claim alive through a long stretch on one
   ticket. A claim whose claimant's newest event on the lane is older than
   `claim_ttl` expires. Expiry is computed on every read against `now` and
   never stored.
4. **S is live, as far as this machine can tell** ("Liveness").

**Contested** is an annotation, not a state: a second checkout also has live
claim evidence on L, from an offline race or a takeover the previous claimant
has not seen. Routing stays deterministic, both sides are notified on their
next command, and the sync report surfaces the lane for review. A takeover
before expiry, `add <lane>/claim`, is a visible write; the previous claimant is
`contested` until its claim expires, and the head changes hands regardless of
which column it sits in.

**An expired claim is no claim.** A lane whose claim has aged past
`claim_ttl` derives unclaimed, identical to a lane nobody started, and no
surface reports the expired claim. It enters routing on the same terms; a
checkout's own expired claim is treated identically. While active,
`get <ticket>/claim` shows the claimant and the expiry time.

**`claim_ttl`** is declared in the workspace file at the root or on any node,
nearest ancestor winning; the default profile's value is in
`internal/assets/workspace/default.toml`.

### How a claim ends

1. **Completion**: the lane has no unfinished member.
2. **Release**: `rm <lane>/claim`.
3. **Parking**: a member moved back into the initial column.
4. **Age-out**: `claim_ttl` is a hard upper bound, measured from the
   claimant's newest event on the lane.
5. **Liveness**: the local liveness prune or a `live` session provider ends
   the claim early. Liveness never extends a claim.

The release exists for the checkout that knows it is leaving.

### Liveness

**The local prune.** When deriving claims, a machine enumerates its own live
worktrees and their checkout ids, in the `git worktree prune` pattern.
Evidence from this store whose checkout id matches no live local worktree
comes from a checkout that no longer exists and is void, immediately, on this
machine. Remote machines cannot see this filesystem, so for them the claim
ends by age-out. A different clone on the same machine has its own store and
is never pruned by this one.

**Session providers** are external commands in the git credential-helper
style, so lit2 works with any agent tool and with none:

- `identify` names the session a lit2 process runs in; its answer is the
  event's agent label. `LIT_AGENT` is the built-in provider.
- `live` names the checkouts with a live session on this machine. When the
  provider that wrote a checkout's newest event reports no live session
  there, its claim ends at once; otherwise `claim_ttl` decides.
- A lane's sessions are the agent labels on its members' events.

### Starting in a claimed lane

Starting a ticket in a lane claimed by another checkout is refused locally,
naming the claimant and offering the explicit takeover write:

```
s4l is the head of m2q/lanes/history, claimed by <A> · 2s
```

## Routing

`/next` walks the lane rank order under active claims. `<node>/next` runs the
same walk restricted to lanes whose head is under `<node>`.

1. **The checkout's own claimed lanes**, in rank order: each lane's head. A
   head whose `unmet_requirements` is non-empty is printed with its unmet
   requirements and skipped.
2. **Then every other lane of an epic the checkout has already claimed**, in
   rank order, before any lane of another epic: the first such head that is not
   claimed by another checkout and whose `unmet_requirements` is empty.
3. **Then the first lane head in rank order that is not claimed by another
   checkout and whose `unmet_requirements` is empty**, labeled as outside
   current claims. A checkout with no active claims reaches this step directly.
4. **Every skipped lane is reported with its reason**: claimed by another
   checkout, non-empty `unmet_requirements` on its head, an ancestor in a
   `terminal` column, an undeclared column, or a member containing unreadable
   events from a newer `lit2` version. A checkout whose claimed lanes are all
   blocked is informed and served the next eligible lane in rank order beside
   the reason.
5. **An urgent head is served ahead of claimed lanes, among lanes eligible for
   this checkout**: `priority: urgent` on a ticket serves its lane's head
   first, labeled as an interrupt. Claims define eligibility and urgency
   reorders within eligible lanes, so urgency never overrides another
   checkout's claim.

**Pick output.** `/next` reports a candidate item without mutating state; the
transition write claims it. A pick whose start will establish a new claim
states that conditionally, naming the write: "`set B.1/schedule_state plan`
claims lane one of epic B". Single-member implicit lanes omit the lane name.
Serving a ticket prints its column's guidance (the handlers bound
`in <column>`).

```
$ lit2 get /next
fw9   /lanes/parser   rank 2   backlog
skipped above it:
  /lanes/datetime  b64   plan ← backlog/exit  description empty; labels=ready absent on b64 and its ancestors (rin)
```

**Routed around, not hidden.** Lanes claimed by another checkout are skipped
with the reason; `get /lanes` shows every lane and its claimant. When nothing
is eligible, `/next` prints `(none)` and the count of lanes considered, so an
empty backlog and a backlog where all lanes are claimed or blocked are
distinguishable. The finishing transition's echo reports the lane's next head:
`⇒ m2q/lanes/history head is now 7ka, claimed by this checkout`.

## Finding a claimant

- **The claim summary travels with the store.** Any machine renders the claim
  metadata: `claimed: checkout 7f3a (elsewhere) · 2h ago · pgct.11 in progress,
  5/9 done`.
- **Filesystem paths resolve locally.** When the claimant is a live worktree of
  this store on this machine, liveness enumeration resolves its path and branch
  at render time: `claimed here: ../links-wt-pgct (links-sync-pgct.11)`. A
  remote claimant renders by principal display name from the policy's member
  entries, plus the claim summary.

## Considered and rejected

- **Per-checkout persistent focus state**: invisible to other clones, so it
  cannot keep the shared backlog meaningful under distribution.
- **An environment variable selecting the focused epic**: does not survive
  into fresh sessions without external plumbing, and is invisible state.
- **A shared local registry file of streams**: shared mutable state between
  worktrees outside the store, without its merge machinery.
- **A rank on every item, resolved per container, with the container
  doubling as the lane**, and **a stored `assignee` and a stored claim
  record, reconciled by hand**: each makes the things around it expensive to
  replace.

## Observability

The command event for `/next` records every lane considered, each head's
`unmet_requirements`, which lane was served (or that none was), and the count
of claimed or blocked lanes skipped, zero included `[LAW:nothing-unseen]`.
