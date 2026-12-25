# Columns, stage and requirements

Carries out `strategy/process.md`.

## Column and ScheduleState

A **column** is a named node in a level's column graph,
`/levels/<n>/columns/<name>`. Every work item at every level carries
`schedule_state`, a pure scalar holding the bare name of the column it is in.
A phase, a status or a workflow state is a column, and a story's columns (level
1) and an epic's columns (level 2) can differ entirely. The default profile's
columns and their requirements are data in
`internal/assets/workspace/default.toml`, and a workspace may rename, add or
remove any column subject to "Validity of a column graph".

**`schedule_state` is moved, never a standing formula.**
`set x/schedule_state review` stores one transition event: this item moved
from `impl` to `review`, by this writer, at this time. The write is accepted
only if `review` is reachable from `impl` in the item's resolved column graph
for its level and the requirements on that edge hold. Workspace rules
(`specifications/workflows.md`, "Rules") can also move `schedule_state` during
fold replay, such as moving an epic to `active` when a child starts or to
`done` when its last child finishes. An item's `schedule_state` is the newest
transition in its trail, whether by a person or by a rule
(`specifications/fold.md`, "Order"); a rule's move does not block a later move
by hand and needs no override. Every history line and echo names who or which
rule made the move:

```
rin.dee/schedule_state  review → done    by dana
⇒ rin/schedule_state    active → done    by rule epic-finishes
```

Everything beyond `schedule_state` and rule moves is evaluate's
(`specifications/fold.md`, "Two functions").

Settling is expressed as derived fields. An item in `impl` whose blocker
reopens stays in `impl`, and its `blockers` reads the blocker; `/next` passes
its lane over naming the reason; when the blocker closes, the field is empty
on the next read, with no merge rule and arrival order irrelevant.
`get x/held` names each unmet test, and `get x/history` answers why an item is
in its column.

## The graph, stage and children_stage

A column node carries the flags `initial` and `terminal`, a `next` list, and
the requirement lists `entry` and `exit`.

**Edges.** A column some `next` names is entered only along those edges. A
column no `next` names is entered from every other column. A **forward edge**
is one a `next` list names. The flags are not consulted for edges; they give
stage.

**Stage.** `x/stage` has one definition for every item at every level, derived
from the flags on `x`'s column in its resolved graph: `initial`, `active`
(neither flag), or `terminal`. Start is any transition out of `initial`; on a
level-1 item it also writes a claim event for the item's lane
(`specifications/lanes-and-claims.md`), while on an item above level 1 it
writes no lane claim. Done is any transition into a `terminal` column.
Creation places the item into its level's `initial` column (unless the create
specifies another column and satisfies its entry requirements).

**`children_stage` and `rollup`.** Every item also exposes two derived
summaries of its descendants:

- **`x/children_stage`** summarizes `x`'s non-deleted direct children:
  - `empty`: `x` has no children (always `empty` at level 1, and `empty` on a
    newly created container with no children yet).
  - `initial`: `x` has at least one child and every child's `stage` is
    `initial`.
  - `terminal`: `x` has at least one child and every child's `stage` is
    `terminal`.
  - `active`: otherwise (some child is `active`, or children are split between
    `initial` and `terminal`).
- **`x/rollup`** is the count of non-deleted level-1 leaves in `x`'s subtree
  per column.

```
$ lit2 get 792a/schedule_state 792a/stage 792a/children_stage 792a/rollup
792a/schedule_state  active
792a/stage           active
792a/children_stage  active
792a/rollup          backlog 1 · impl 2 · review 1 · done 4
```

Because `empty` is distinct from `terminal`, a workspace rule watching
`parent/children_stage=terminal` never closes a newly created container before
children are filed into it. And a workspace that wants to forbid closing a
container by hand while children remain open declares
`{test = "children_stage=terminal,empty", severity = "error"}` on that
container column's `entry` list.

**Closing with context.** `schedule_state` is always a bare column name, never
a compound record. Where entering a terminal column needs structured context —
a duplicate link on `dup`, or a prose explanation on `wontfix` — the column's
`entry` requirement names an ordinary link or declared field (`duplicates`,
`resolution`), written in one atomic multi-path `set`:

```
set dee/duplicates '[4ou]' dee/schedule_state dup
set dee/resolution " superseded by native git hooks" dee/schedule_state wontfix
```

Because requirement verdicts are judged against the state the whole command's
intents fold onto (`specifications/code-layout.md`, "One command, start to
finish"), both paths land together and `4ou` sees the duplicate relationship
in the link graph.

## Nearest ancestor

A container node `<id>` may carry per-level column overrides for any
descendant level `<k> < level(<id>)`, under
`nodes."<id>".levels.<k>.columns` (`<id>/levels/<k>/columns/<name>`).
Descendants at level `k` resolve by walking up from `parent` to the root's
`/levels/<k>/columns`. Resolution is per column and whole: the nearest
ancestor declaring a column for level `k` supplies that column's flags,
`next`, `entry` and `exit`, and nothing is merged across nodes. An epic that
wants one more exit requirement on `backlog` for its stories redeclares
`rin/levels/1/columns/backlog` with the full list. The command event records
which node's section each column resolved to.

An epic `rin` that inserts an `audit` step for its stories edits the level-1
graph in its own node:

```
set rin/levels/1/columns/audit '{next:[impl]}'
set rin/levels/1/columns/plan/next '[audit]'
```

`rin`'s children resolve to the default level-1 graph with `audit` between
`plan` and `impl`, and the validity checks run on that resolved graph when the
configuration is applied. `(schedule_state=audit)` matches items holding it
under any node that defines it; `(stage=active)` matches them with every other
in-flight item, because stage comes from the resolved column's flags. Moving
an item under a parent whose resolved graph for the item's level lacks the
column it holds is refused at the write, the same check that refuses removing
a held column.

## Validity of a column graph

A version's column graphs are checked when the version is applied, for every
declared level, for every node's resolved graph per descendant level, and
against every live version (`specifications/workspace-file.md`, "Applying a
version"): one `initial` column, a `terminal` column reachable, every column a
`next` names present. A version that leaves a held column unresolved on any
item is refused, naming the `aliases` line that says where those items go.

The configuration parse refuses, naming the key: a `test` whose path names a
field or link declared on no level, a `severity` missing or not one of the
two, a `scope` not one of the two, and an `exit` list on a `terminal` column,
which has no forward edge and so could never be evaluated.

**An undeclared column.** Evaluate reports an item in a column the applied
version no longer declares for its level as `schedule_state: audit
(undeclared)` with stage `active`.

## Requirements

A column at any level declares two lists of requirements: `exit`, what an item
needs before it may leave along a forward edge, and `entry`, what it needs
before it may arrive by any edge. On a straight board the two are one check on
one move, and a declaration uses whichever states the reason.

An edge no `next` lists, closing into a `terminal` column or parking into the
`initial` one, carries the destination's `entry` requirements and never the
source's `exit` requirements. Creation carries the `initial` column's `entry`
requirements like any other arrival.

A requirement has three values:

- **`test`**: one selector atom over a path relative to the item. Reusable
  multi-atom checks are declared as derived fields of kind `verdict`
  (`specifications/work-items.md`, "Fields") and tested like any other field,
  `ready=pass`.
- **`scope`**: `self`, the default, reads the path on the item. `ancestors`
  reads it across the item and its ancestors: a list path is the union of
  the lists up the chain, a scalar path is the nearest value going up.
- **`severity`**: `error` or `warning`, with no default.

A path declared on some level but not on this item's level reads as absent;
that is what makes `scope = "ancestors"` on a higher-level field work.

### The atoms

The selector in `get '(schedule_state=backlog labels=bug)'`, a rule's or
handler's `where`, a `verdict` field's `where` and a requirement's `test` are
parsed by one grammar. The atoms are:

| atom | holds when |
|---|---|
| `p` | present: a scalar with a value, a list with an element |
| `!p` | absent |
| `p=v` | equal; on a list path, some element is |
| `p!=v` | the negation of `=` |
| `p~re` | matches the regular expression; on a list path, some element does |
| `p<v`, `p>v` | on a number or date path |

- `p` is a path relative to the item. A path may read through a scalar field
  that names a node, such as `parent`: `(stage=terminal
  parent/children_stage=terminal)` reads the parent's `children_stage`. When
  the referenced node does not exist or lacks that field — as when `parent` is
  the workspace root or a synthetic home — the path reads as absent. List
  fields are not read through.
- `v` is a value of the command line's literal grammar
  (`specifications/command-line.md`, "Values"). It may be several values,
  `schedule_state=backlog,impl`: `=` holds when any matches and `!=` when
  none.
- A date value is a date or time, or in `evaluate` (never in a workspace
  rule's `where`) a duration before `now`: `updated<-6h`.
- Every list exposes `count`, a derived number.
- `labels=ready` is "carries the label" and `labels!=manual` is "does not".
- `(level=2)` selects items at level 2 regardless of what that level is named.
- `schedule_state=<name>` matches the item's resolved column name, so
  `(schedule_state=review)` matches review items across every node's dialect
  of the column graph.
- An atom has no `and`, `or` or arithmetic; a selector's atoms and a
  column's list are each a conjunction.

**The verdict.** An atom evaluates to met, unmet, or `unknown (tier <name>)`:
a test that matches a prose (`text`) field by content (`=` or `~`) cannot be
evaluated by a reader without the tier's key, and reads as unknown, never as
met or unmet. Presence (`p` and `!p`) on an envelope needs no key. Workspace
rules in `fold` may test prose presence, never prose content.

### Derived fields a requirement reads

- **`blocked_by`**: the item's lane predecessor (at level 1) and every item
  whose dependency link (`blocks`) names this one. Derived from position and
  links, never stored.
- **`blockers`**: the members of `blocked_by` whose `stage` is not `terminal`.
- **`children_stage`**: `empty`, `initial`, `active`, or `terminal` ("The
  graph, stage and children_stage").
- **`plan/verdict`**, **`pr/verdict`**: see "Review and rework".
- **Declared `verdict` fields**: see `specifications/work-items.md`, "Fields".

### The declaration

Requirements live on the columns of `.lit/workspace.toml`, edited in TOML or
through the verbs (`specifications/workspace-file.md`, "Applying a version").
As paths, `/levels/1/columns/backlog/exit` is a list whose elements are
objects, edited with `add` and `rm` like any list:

```
add /levels/1/columns/backlog/exit '{test:points severity:warning}'
+ /levels/1/columns/backlog/exit/5
```

## The requirement gate

Requirements are evaluated by one pure function, from the item's folded
state, the resolved column graph, the edge and the caller's `now`, to a list
of verdicts, one per requirement ("The atoms"). It reads no clock of its own
and performs no I/O.

`held`, `--dry-run` and `/next` call the same function. An explicit transition
write (`set x/schedule_state …`) is the only caller that acts on its result;
computed workspace rule moves do not call the gate. The gate evaluates the
source column's `exit` list when the edge is forward and the destination's
`entry` list always, every requirement with no short-circuit, so a refusal
names everything unmet at once (unpacking any unmet atoms inside a failed
`verdict` field). If any `error` requirement is unmet, the write is refused
and nothing is written:

```
$ lit2 set dee/schedule_state plan
error (reason=gate): dee/schedule_state backlog → plan refused by backlog/exit; nothing written
  error  description     empty
  error  labels=ready    absent on dee and its ancestors (unfiled)
A ticket leaves the backlog once it says what to build and someone has put its
epic in order and marked it ready. …
```

The first line names the path, the edge and the side that refused; one line
per unmet requirement gives its severity, its test and the value found, so the
agent is not sent back to `get`; then the guidance of the item's current
column, the one that says how to leave it.

A `warning` lets the write through and prints the unmet requirement with the
echo, in the same line shape, under the derivations. It needs no
acknowledgement.

```
$ lit2 set dee/schedule_state review
dee/schedule_state impl → review
  warning review/entry  plan/verdict=pass   verdict is empty; plan revised since the review of revision 3
  requirements: 1 evaluated · 0 met · 1 unmet (warning) · 0 unmet (error)
```

## held

**`x/held`** is the unmet `error` requirements on each forward edge out of the
item's current column, keyed by destination: empty when some forward edge is
open, and empty on a `terminal` column. It is the dry run of the forward
transition exposed as a path, so `get '(held)'` lists the items whose
requirements hold them and `get dee/held` says why one is held. How `/next`
treats a held head is `specifications/lanes-and-claims.md`, "Routing".

## Review and rework

`x/plan` and `x/pr` are **reviewables**: two append-only lists,
`revisions` and `reviews`. A plan revision is a text; a PR revision is a head
commit the author records with `add x/pr/revisions <commit>`. Each review
names the revision it judged in `of`, which is required, and carries how it
was run (`how`), the reviewer's `result`, the agent's `response`, and a
`verdict` of `pass` or `fail`:

```
$ lit2 add s4l/pr/reviews '{of:1 how:"/code-review high" result:"…" verdict:fail}'
+ s4l/pr/reviews/9k2  fail, of:1
⇒ s4l/pr/verdict  (none) → fail   round 2
```

`x/plan` reads the latest revision with its number; `x/plan/revisions/3`
reads one. **`verdict`** is derived: the verdict of the last review naming the
latest revision, or nothing. Appending a revision empties it until a review
names the new one. A review of an older revision lands and derives nothing,
and the echo names the latest revision and the one last reviewed. `of` is
required because a review defaulting to the latest revision could pass one
the reviewer never read.

**Rework is inside review.** An item comes back from review when a reviewer
records findings, and it does not move: it is in `review` before and after a
`fail`, and leaves forward when a review passes. The round is derived: one
more than the number of `fail` reviews. There is no rework record: the review
is the record, and the author's answer is the `response` on it, a push
recorded as the next revision, and the next review. `get x` on a second trip
prints `review   round 2 · pr/verdict fail` and the handlers bound
`in review` whose `where` matches, such as `(pr/verdict=fail)`. A selector
finds rework in flight with `(schedule_state=review pr/verdict=fail)`.

## Observability

Every explicit transition echo ends with one summary line, printed when every
count is zero too, because a transition with no requirements declared and one
whose requirements were not evaluated must not look alike
`[LAW:nothing-unseen]`:

```
dee/schedule_state backlog → plan   ⇒ dee/claim = this checkout
  requirements: 5 evaluated · 5 met · 0 unmet (warning) · 0 unmet (error)
```

The command event for a transition records, per requirement evaluated: the
column and side, the test, the scope, the severity, the node it resolved
from, the outcome, and the value read, with `absent` as a value; the totals
the echo prints; any workspace rule transitions triggered; and `written:
false` on a refusal. The event for a configuration write that touches a
column's lists records the count of requirements before and after. In the
local command log, a `--dry-run` records the same event with `dry_run: true`.
