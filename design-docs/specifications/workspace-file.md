# The workspace file

Carries out `strategy/configuration.md`.

A workspace's model is one declared configuration, `.lit/workspace.toml`,
committed in the repository with the code. The configuration used by commands is the
**active version**, the latest version applied to the store with
`lit2 config commit`. The file itself never becomes an event; an apply
carries its bytes.

## Schema

The file declares:

| key | what it declares | meaning defined in |
|---|---|---|
| `prefix` | the project prefix ids render under | `specifications/events-and-store.md`, "Ids" |
| `min-reader-version` | the oldest binary that may read or write the store | `specifications/events-and-store.md`, "Unknown events" |
| `levels.<n>` | the hierarchy levels: `name`, and `default_parent` above level 1 | `specifications/work-items.md` |
| `levels.<n>.fields.<f>` | a declared field (`text`, `number`, `date`, `enum`, `pattern`) | `specifications/work-items.md` |
| `levels.<n>.columns.<name>` | the level's column graph: flags, `next`, `entry`, `exit` | `specifications/columns-and-requirements.md` |
| `levels.<n>.template` | defaults applied to a new item at that level | `specifications/work-items.md` |
| `labels` | the declared stored labels, a top-level list | `specifications/work-items.md` |
| `computed_labels.<name>` | a computed label derived from a `where` selector | `specifications/work-items.md` |
| `relation_types.<name>` | optional custom `relates_to` relationship types (`inverse`, `blocking`) beyond the built-ins | `specifications/work-items.md` |
| `rules.<name>` | workspace state rules: `on`, `where`, `write`, `enabled` | `specifications/workflows.md` |
| `workflows.<name>` | the project layer of workflows and handlers | `specifications/workflows.md` |
| `claim_ttl` | the claim freshness window | `specifications/lanes-and-claims.md` |
| `nodes."<id>"` | a per-node section keyed by a container node's id, carrying `levels.<k>.columns`, `rules`, `workflows` or `claim_ttl` for that node and its descendants | the spec of each key it carries |

Every key is also a node under the root, read and written with the four
verbs under configuration-draft settlement (`specifications/work-items.md`,
"One node shape and settlement").

## Applying a version

`lit2 config commit` applies a committed blob of the file as the next active
version. It refuses a dirty or untracked file, and is authorized by a single
`set /workspace` capability (`specifications/access.md`, "Capabilities and
roles").

An apply is an event that carries the version's bytes and its git blob id
and names, by event id, the applies it replaces, as any register write names
its parents. Every event's `config-ref` records the active workspace version its writer
ran under, and writes are validated against that version; workspace rules during
replay run under the workspace version active at each event's causal position
(`specifications/replay.md`). An apply event's own `config-ref` is the active
version when it was created (or its own blob ID for version one).

When no workspace version is active, commands fail and point to `lit2 config commit`.

**Init.** `lit2 admin init` writes the default profile to
`.lit/workspace.toml` when no file exists and applies the same bytes as
version one, so the file and the active version share one blob id from the
start. An existing file is applied instead, and must parse. Where the apply
falls in init is `specifications/access.md`, "Enrollment and joining".

**Contending applies.** The live applies are those no later apply names;
the active version is the last live one in total order. Live applies holding
two or more blobs are contending, a conflict recorded on the workspace in
replayed state; one blob applied twice, as two inits of the default are, is agreement.
While they contend, every command runs on the active version, the board line
and `config status` name each contending blob and its writer, and the next
`config commit` names every live apply, which resolves them. Before sync
each writer sees only its own apply.

**Drift.** The file and the active version drift apart whenever one is
edited or the other applied. `config status` reports the drift and whether
the active blob is in HEAD's history, and the board carries one line for it.
The board compares git's id for the working file's bytes with the active
blob rather than parsing the file. The code repository's HEAD and history are
read through the user's git, in either object format. A history walk that
reaches a commit the clone does not hold, past a shallow clone's boundary, is
refused as unknown, never answered no.

Rejected: reading the configuration from the code repository at command
time. Because the log carries the applied version's bytes, every verifier
can inspect the workspace configuration active at every historical position.

## Validation

**One parse of the whole document, at apply.** `lit2 config commit` parses
the version it applies into one typed value. A refusal names every fault
with its key path and applies nothing, and nothing overrides it:

```
error (reason=schema): /levels/1/columns/backlog/next ["nowhere"] names no column; nothing applied
```

`Parse` reads one version's bytes into one typed schema. It is a pure
function with no I/O, and every command runs it over applied versions, so
every checkout of the repository holds the same typed schema
`[LAW:parse-dont-validate]`.

The parse checks every rule the levels, fields, labels and computed labels
(including `computed_labels` `where` acyclicity), custom `relation_types` and
templates (`specifications/work-items.md`), the per-level columns and requirements (`specifications/columns-and-requirements.md`,
"Validity of a column graph"), and the workspace rules
(`specifications/workflows.md`, "Rules") state, with the column-graph check
run against every live version at `config commit`, so an item moved into a
column only a contending version declares is protected too.

**The configuration check.** `config status` reports, beside drift and
contention, the warnings a valid version can still carry, such as a handler
or rule bound to a column name no level declares.

## The default profile

The default profile is `internal/assets/workspace/default.toml`, a data file
in the same grammar.
