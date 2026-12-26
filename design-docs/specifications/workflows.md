# Rules, workflows and the guidance surfaces

Carries out `strategy/process.md` and `strategy/guidance.md`.

Workspace **rules** and workflow **handlers** share one hook-event vocabulary
and one selector grammar, and do two distinct jobs at two different points in
the pipeline:

- A **rule** runs inside deterministic event replay (`specifications/replay.md`,
  "Rule replay") and writes fixed structural scalar values when a write hook
  event fires.
- A **handler** runs at the CLI output boundary (`Render`) and prints advisory
  guidance text on write, read or refusal hook events.

## Hook events

A hook event is a kind and an argument. What happens at a hook event is data
`[LAW:types-are-the-program]`. The kinds:

| hook event | fires when | subject | usable by |
|---|---|---|---|
| `enter <column>` | a transition landed and put the item in the column | the item | rules, handlers |
| `leave <column>` | a transition landed and took the item out of the column | the item | rules, handlers |
| `wrote <glob>` | a write landed on a path matching the glob | the item owning the path; for `*/children`, the child created | rules, handlers |
| `in <column>` | a read printed an item in the column whole: `get x`, or `/next` serving it | the item | handlers only |
| `refused <column>` | a transition into the column was refused by an entry or exit requirement | the item, unchanged | handlers only |
| `read <glob>` | a read printed a node matching the glob | the node read, when it is an item | handlers only |

The argument is a glob in the command line's glob grammar: `enter *` is every
arrival, `wrote */comments` is every comment on any item.

`where` is a selector in the command line's grammar
(`specifications/columns-and-requirements.md`, "Selector atoms"), evaluated against
the subject after the change for `enter`, `leave` and `wrote`, and unchanged
for `refused`. A hook event with no subject item (`read /lanes`) has nothing
for a selector to match, so only handlers with an empty `where` fire there
`[LAW:composability]`.

## Rules

A **rule** is a named configuration record at `/rules/<name>` (`[rules.<name>]`
in `.lit/workspace.toml`, or `<node>/rules/<name>` under
`[nodes."<id>".rules.<name>]`).

| rule field | type | meaning |
|---|---|---|
| `on` | list of write hook events | `enter`, `leave` or `wrote`; at least one |
| `where` | selector | clock-free, text-content-free condition on the subject; empty matches every subject |
| `write` | list of `"<target> <value>"` | one or more fixed-value assignments to stored structural scalar fields on the subject (`<field>`) or its parent (`parent/<field>`) |
| `enabled` | bool | whether it fires; `true` unless set |

- **Only in applied workspace versions.** Rules exist only in the project's
  applied `.lit/workspace.toml` versions in the store log, never in a local
  user layer or hardcoded in the binary, so every replica replays the exact same
  rules at every historical position and upgrading `lit2` never alters
  existing history. Default rules are written into `.lit/workspace.toml` from
  `internal/assets/workspace/default.toml` at `lit2 admin init`.
- **Resolution.** For a subject item, rules resolve whole by nearest ancestor,
  walking from `subject/parent` up to the root's `/rules`. Setting
  `rin/rules/epic-finishes/enabled false` turns that rule off for `rin`'s
  children. There are no built-in per-item rule-disable fields; a workspace
  that wants an ad-hoc per-item opt-out tests an ordinary label in `where`
  (for example, `parent/labels!=manual`).
- **Firing, cycles and attribution.** Rules fire on transitions and writes,
  never continuously while a condition holds, so reopening a finished epic by
  hand does not immediately re-close it. How chains execute in breadth-first
  rule-address order, ignore no-op writes, detect cycles, skip the requirement
  gate, and record `by rule <name>` under the rule's authority is
  `specifications/replay.md`, "Rule replay".
- **Validation at `config commit`.** `Parse` refuses a rule whose `on` names a
  read/refusal hook (`in`, `read`, `refused`), whose `where` uses a clock-
  relative duration (`updated<-6h`) or matches a `text` field by value or
  regex, or whose `write` names an undeclared, derived or `text` field or a
  literal that fails the target field's parse (or a column declared on no
  level when writing `schedule_state`). When a `parent/<field>` write fires on
  a subject whose parent lacks `<field>` (such as the root or a
  `default_parent` container) or lacks the target column in its resolved graph,
  no write is viable; well-formed container rules guard `parent/schedule_state`
  in `where`, which reads as `absent` on the root and `default_parent`
  containers and prevents firing there.

The default profile's container rules:

```toml
[rules.epic-starts]
on    = ["enter *"]
where = "(schedule_state!=backlog,done,dup,superseded,obsolete,wontfix parent/schedule_state=backlog)"
write = ["parent/schedule_state active"]

[rules.epic-finishes]
on    = ["enter *", "wrote */deleted"]
where = "(parent/children/count>0 parent/children/open=0 parent/schedule_state!=done)"
write = ["parent/schedule_state done"]
```

## Workflow and handler

A **workflow** is a named node holding advisory handlers, `/workflows/<name>`.
It is the unit a project adopts, declines and reads about as one thing, and
its name is the name of a discipline: `plan-review`, `capture`.

A **handler** is one binding and one text body,
`/workflows/<name>/handlers/<id>`. It binds to any hook event lit observes and
prints its body at that hook event. Several handlers matching one hook event
run in address order, `<workflow>/<handler>` ascending.

| handler field | type | meaning |
|---|---|---|
| `on` | list of hook events | when it fires; at least one |
| `where` | selector | which subjects it fires for (evaluated in `evaluate` with `now` and available tier keys); empty matches every subject |
| `body` | text | guidance text printed at the hook event |
| `enabled` | bool | whether it fires; `true` unless set |

| workflow field | type | meaning |
|---|---|---|
| `summary` | one line | the discipline, for the listing |
| `enabled` | bool | `true` unless set; `false` fires none of its handlers, whatever theirs say |
| `handlers` | map id → handler | the handlers |

The body is text with two substitutions: `{$}` is the subject's id, and
`{$/<field>}` is a field of the subject read after the write, such as
`{$/schedule_state}`. A field not in the field table is refused when the body
is written.

## Where workflows live

The layers, farthest to nearest:

1. **shipped**: the workflows compiled into `lit2`.
2. **user**: one person, every repository, in that person's local
   configuration (never written to the repository's synced event log).
3. **project**: `.lit/workspace.toml`, `[workflows.<name>]` at the root and in
   `nodes."<id>".workflows.<name>` on a container node. `/workflows/<name>`
   and `<node>/workflows/<name>` address them, and a write through the verbs
   edits the working-tree draft (`specifications/workspace-file.md`, "Applying
   a version").

Shipped workflows are on by default. Declining one is one write,
`set /workflows/plan-review/enabled false`. Authoring one is
`set /workflows/<name> '{…}'` and one `set` per handler.

### Resolution

A handler resolves whole: the nearest record that defines it, walking from
the item's own node up through its ancestors to the root, then the user layer,
then the shipped layer, supplies the whole handler, and nothing is merged
across records. A project that rewrites the `body` of `phases/handlers/impl`
holds a record of the whole handler, so a release that changes the shipped
handler does not reach it, and the override reads stale.

### The layers view

Every workflow and handler node has a derived child, `layers`, holding each
layer's raw record at that address: `…/handlers/impl/layers/shipped`,
`…/layers/user`, `…/layers/project`. The resolved path is the default write
target and writes the project layer. `…/layers/user/<f>` is the write target
for the user layer. `…/layers/shipped` is derived, so `set` on it fails at
parse. A `set` on one field of a resolved handler writes the project record of
the whole handler, starting from the resolved one.

`rm` on a resolved path removes the project record at that address and
nothing else; what remains is what the farther layers say. `rm` where no
project record exists is refused, naming `set …/enabled false` as the way to
turn something off. `rm …/layers/user/…` removes the user record the same
way.

### Staleness

When lit2 writes an override it records beside it the digest of the record
it shadowed in the next farther layer. An override is **stale** when that
layer's current record has a different digest, and **unchanged** when it
equals the record it shadows. Both are computed on read, never stored. A
record written by hand with no shadow digest reads `base unknown`.

## Column guidance

A column's guidance is the handlers bound `in <column>`.
`/levels/<n>/columns/<c>/guidance` is derived: the bodies of the enabled
handlers bound `in <c>`, in address order, for the node it is read in. It is
not settable; the write is `set /workflows/<w>/handlers/<h>/body`. A column
record carries no guidance of its own.

## Shipped workflows

Undecided: the shipped list and names.

## Inspection

`get /rules` lists every resolved workspace rule, its `on`, `where`, `write`,
and whether it is enabled.

`get /workflows` lists every resolved workflow in the node it is run from,
one line per workflow and per handler: name, on or off, the hook events and
selector, then the layer that supplied it and, where it applies, `stale`,
`unchanged` or `base unknown`:

```
/workflows/phases        on   which write records the next move     shipped
  impl                   on   enter impl, in impl                   shipped
  review                 off  enter review, in review               project
  merge                  on   enter merge, in merge                 shipped
/workflows/plan-review   on   a plan is written, proven and reviewed before code   shipped
  plan                   on   enter plan, in plan                   project stale
  unreviewed             on   refused impl                          shipped
/workflows/review        on   what a review is in this repository   project
  entered                on   enter review, in review               project
  not-yet                on   refused done                          project
```

`get /workflows/plan-review/handlers/plan` prints the handler whole, with the
layer that supplied it, then the body. `get …/plan/layers` prints the raw
record at each layer, which is how the shipped text behind a stale override
is read. `--json` on any of these prints the same, keyed by path.

`--dry-run` on a write prints, after the expanded targets, the direct diff,
the triggered rule moves and the derivations the write would echo, the
handlers that would fire, each body headed by its handler's address.

## The guidance surfaces

**The managed block.** `lit2 admin init` writes a block into `AGENTS.md` and
`CLAUDE.md`, files lit2 does not own. `lit2 admin` installs the block and the
pre-push hook.

**The quickstart is a workflow.** Bare `lit2` in a workspace is `get /`: the
root prints its children, `lanes`, `levels`, `integrity`, `next`, and the
`workspace` line naming the active workspace version and whether `.lit/workspace.toml` matches it.
The handler bound `read /` prints after it.

## Observability

The command's event records, under `rules` and `handlers`:

- `rules_fired`: per rule transition in the transaction, its rule address,
  trigger hook event, target path, and `old → new`.
- `hook_events`: the hook events the command raised, `[]` when none.
- `fired`: per handler that fired, its address, the hook event it matched, the
  layer that supplied it, and whether it is stale.
- `suppressed`: per handler that matched a hook event and did not fire:
  address, hook event, and one reason, `workflow-off@<layer>`,
  `handler-off@<layer>` or `where-unmatched`.

`hook_events: []` and `fired: []` are different facts and both are written
`[LAW:nothing-unseen]`.
