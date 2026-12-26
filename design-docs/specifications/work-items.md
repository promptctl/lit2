# Work items and the tree

Carries out `strategy/process.md`, `strategy/configuration.md` and
`strategy/code-structure.md`.

## One node shape and settlement

Every addressable entity in lit2 is a **node** identified by a `NodeID`
(`specifications/events-and-store.md`, "Ids") and governed by a schema
descriptor. A node has **fields**; a field holds one typed scalar value or a
list whose elements are scalar values, node ids or child nodes.

- The **root** is the node at `/` with a fixed `NodeID`.
- A **work item** at any level has the same node representation: a level-1
  item is simply an item whose `children` list is empty because no level 0 is
  declared, never a separate kind for code to branch on.
- A **comment**, a **checklist entry**, a **lane** and a **policy member** are
  child nodes in lists (`comments`, `checklist`, `lanes`, `members`). Filing a
  work item, adding a comment and admitting a member are one operation:
  appending an element to a list with `add`.

Three questions about any path are separate:

1. **Who may write it**: checked against the principal's `(verb, glob,
   binding)` capabilities (`specifications/access.md`, "Capabilities and
   roles").
2. **Storage vs derivation**: stored from events, or derived by `fold` or
   `evaluate`.
3. **When a write takes effect (settlement)**:
   - **Immediate**: work items, comments, checklists, lanes and claims mint
     intent events and append them to this checkout's log immediately.
   - **Policy quorum**: `/policy` and `/members` mint a signed proposal (and
     the writer's approval), taking effect at the causal position where the
     required approvals are present (`specifications/access.md`, "The
     policy").
   - **Configuration draft**: workspace schema paths edit
     `.lit/workspace.toml` in the working tree and take effect when committed
     and applied with `lit2 config commit`
     (`specifications/workspace-file.md`, "Applying a version").

## Levels and the tree

A **work item** is a node of the tree at a **level**. The workspace file
declares the levels, numbered from 1 at the bottom to `n` at the top, each
with a distinct non-empty display name. A level is addressed by its number so
renaming it needs no migration. Every level declares its own column graph, and
every work item carries `schedule_state`, `stage`, `children_stage` and
`rollup` (`specifications/columns-and-requirements.md`, "The graph, stage and
children_stage").

The workspace file's schema is read and written with the four verbs as root
and per-node paths:

```
/levels/<n>                  name, default_parent, fields, columns, template
/levels/<n>/fields/<f>       kind, parameters
/levels/<n>/columns/<c>      the level's column graph: flags, next, entry, exit
/levels/<n>/template         defaults applied to a new item
/links/<name>                kind, between
/labels                      declared labels
/rules/<name>                a project state rule; <node>/rules/<name> on a node
/workflows/<name>            a project workflow; <node>/workflows/<name> on a node
```

```
get /levels                                      the hierarchy as configured
set /levels/2/name feature                       rename level 2
set /levels/1/fields/points '{kind:enum values:[1,2,3,5,8]}'
set /levels/1/fields/ready '{kind:check where:"(description points)"}'
set /links/blocks/between '[[1,1],[2,2]]'
set /levels/1/template '{priority:normal}'
rm /links/tests
get /levels /links --json                        the schema as one object keyed by path
```

**Containment is exact.** A parent is exactly one level up. Every level
above 1 declares a synthetic **`default_parent`** container, and an item
created without an explicit parent is placed under its level's
`default_parent`: `add /children '{level: 2, title:"…"}'` echoes
`⇒ <id>/parent = unfiled`. A one-level workspace is a flat list of level-1
items under the root.

**Filing.** `add <parent>/children '{…}'`, or a list of objects, creates
items at `level(parent) - 1` (failing with a schema refusal when
`level(parent)` is 1 because `/levels/0` is undeclared); a value may nest
`children`.

Deletion is `rm x`, a reversible tombstone (`set x/deleted true`), and
`rm x --purge`, a rewrite (`specifications/command-line.md`, "Verbs").

## Templates

A template is the default values for a new item: an object at
`/levels/<n>/template` whose keys are settable fields declared on that level,
built-in or custom. `add <parent>/children '{…}'` applies the child level's
template: each field absent from the value is filled from the template and
echoed as a derivation, and a field present in the value wins. Every value
in a template parses under its field's kind.

```
set /levels/1/template '{priority:normal labels:[needs-grooming]}'
add rin/children '{title:"Zone names match in any letter case"}'
+ rin.k3f
⇒ rin.k3f/priority = normal            /levels/1/template
⇒ rin.k3f/labels = [needs-grooming]     /levels/1/template
```

The default profile ships every level's template empty. A required field
left empty blocks the item at the initial column's exit requirement;
pre-filling placeholder text would satisfy presence checks prematurely.

## Fields

An item's fields are the rows of the field table
(`specifications/command-line.md`, "The table is the schema"): the built-in
fields the engine exposes and the fields the workspace file declares per
level.

**Built-in prose fields.** Every work item carries `title` and `description`
(there is no `prompt` field; `description` holds the full brief for whoever
works the item). "Body" is the general word for prose content: an item's
`description` is its body, and a comment node carries only `body`.

**Declared fields.** A declared field on a level has a name, a kind and the
kind's parameters:

```toml
[levels.2.fields.target_release]
kind = "pattern"
pattern = '^\d+\.\d+$'

[levels.1.fields.points]
kind = "enum"
values = ["1", "2", "3", "5", "8"]

[levels.1.fields.resolution]
kind = "text"

[levels.1.fields.ready]
kind = "check"
where = "(description labels=ready)"
```

The stored kinds are:

- `text`: enveloped prose, sealed under the item's `tier` like `title` and
  `description` (`specifications/access.md`, "Tiers and envelopes");
- `number`, `date`, `enum` with its `values`, and `pattern` with its regular
  expression: structural plaintext scalars.

The derived kind is:

- `check`: a derived predicate computed by `evaluate` from its `where`
  selector, evaluating to `pass`, `fail`, or `unknown (tier <name>)` when a
  prose-content atom in `where` cannot be decrypted
  (`specifications/columns-and-requirements.md`, "The atoms"). It uses standard
  field syntax: `get x/ready` reads it, a selector or column requirement tests
  `ready=pass`, and a gate refusal unpacks the unmet atoms of its `where`.
  `Parse` checks that `check` fields' `where` references form a directed
  acyclic graph and refuses cycles.

A field declared on level 2 exists on level-2 items and not on level-1 items.
A name is unique within a level, and the same name on two levels is two
fields. A built-in field exists on every level with its built-in kind and
cannot be redeclared with another. Whether a stored field is required, and
before which transition, is a requirement on a column
(`specifications/columns-and-requirements.md`).

Raw text crosses the parse at `set` and `add` and comes back as a typed value
or a refusal naming the field, the kind and the offending input; the store
persists only what passed. The definitions the parse reads are the active
version's. The value recorded for structural scalars is the canonical encoding
of the parsed value: a number as its decimal text, a date as `YYYY-MM-DD`, an
enum member and a pattern match as given; a `text` value is sealed in an
envelope. `get x/history` shows a field change under the field's declared
name, `points: - → 5`.

`set x/points 5` writes a declared stored field; writing a `check` field
fails at parse as any derived field does; a name not declared on the item's
level is refused, listing the names that are. `get x` prints every declared
field that has a value, one path per line; `get x/points` returns the value
bare, so the round trip into `set` works for custom names as for built-in
ones; a selector reads a custom field like any other, `(points=8)`; bulk
filing takes stored fields as keys of each item.

Changing a stored field's kind leaves existing values as they are; a value
that no longer parses under the new kind is listed on `/integrity` with the
item, the field and the value.

**`topic`** is a built-in settable field: one short word that groups items
across the tree. The create supplies it, or lit2 derives one from the title
and echoes the derivation. A child's default is its parent's topic.
`(topic=cli)` selects on it, and it renders in the id
(`specifications/events-and-store.md`, "Ids").

**`priority`** is a built-in field an item carries; `priority: urgent` is the
urgent interrupt `/next` serves (`specifications/lanes-and-claims.md`,
"Routing").

## Links

A **link** is a typed edge between items. A link type is a named node under
`/links` with a `kind` and `between`, the ordered `[from, to]` level pairs it
may join. The engine knows two kinds: `dependency`, directed and acyclic, read
by `/next` and by the derived `blocked_by`; and `relates`, a reference with no
scheduling meaning (such as `relates` and `duplicates`). A link type's
`between` is non-empty and names declared levels, and link type names are
unique. A workspace adds a link type of either kind under a new name,
`set /links/tests '{kind:relates between:[[1,1]]}'`; a kind is a behavior and
a link type is an instance of one. The default profile's link types are in
`internal/assets/workspace/default.toml`; its `blocks` joins same-level items
(`[[1,1],[2,2]]`), and a workspace that wants cross-level dependencies writes
the pair into `between`.

`add dee/blocks 4ou` says `dee` blocks `4ou`. Legality is per level pair and
explicit: `add x/blocks y` is refused when `[level(x), level(y)]` is not in
`/links/blocks/between`, naming the pair and the pairs that are. A dependency
`add` that would close a cycle is refused, naming the cycle. Both are checked
on the write, and a cycle that sync forms from two offline adds is detected
again after sync and listed on `/integrity`.

`blocked_by` and `blockers` derive from links and lane position together
(`specifications/columns-and-requirements.md`, "Derived fields a requirement
reads").

An edge to a deleted item is listed on `/integrity`.

## Labels

A **label** is a value of the built-in `labels` field, an enum that holds many
values. A label is declared in the workspace file's top-level `labels` list.
It is applied to an item, `add x/labels ready`, removed with
`rm x/labels/<name>`, or computed from a `where` selector, which evaluate
computes as it computes any derived field. It reads as `labels=<name>` in a
selector or a requirement. A test naming an undeclared label is refused at
parse. The engine reserves no label.

## Checklists

A work item carries a **checklist**, `x/checklist`: child nodes with a minted
`NodeID`, a `text`, and a `state` of `pending`, `done`, or `abandoned` with an
optional `reason`. Checklist entries have no level, lane, claim, link or
`schedule_state`. `done` and `abandoned` are final. An entry is removed only
by a rewrite, so a finished item shows long after what was done, what was
abandoned and why.

- `add x/checklist '["…", "…"]'` mints entries.
- `set x/checklist/<id>/state done` moves one.
- `set x/checklist '[…]'` replaces the list and the verb layer diffs it:
  entries whose text it knows keep their id and state, new text is added, and
  vanished text is abandoned.

The fold merges per entry, and a final state wins over `pending`. No event per
check enters history beyond the entry events themselves; the item's
transitions carry the counts. The checklist exposes `checklist/pending`, its
count of pending entries, so a column that requires `checklist/pending=0` on
entry refuses to finish an item with pending checklist entries and names them.
The default profile declares no such requirement. Entry text is prose and an
envelope; the `set` diff matches entries on the envelope's commitment.
