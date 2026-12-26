# Configuration

How a workspace declares its own model, and how every machine agrees on the
active configuration.

## Diagnosis

A workspace's levels, fields, columns, requirements, rules, labels and link
types decide what a write may do and how a fact reads, so two machines that
disagree about them disagree about the backlog. Yet the model must be data a
person edits without a code change, and a change to it is a change to how the
team works, which deserves the same review as any change to the repository.
People edit it concurrently. A half-finished edit must not stop anyone's
commands. Every verifier must be able to inspect the configuration a write was validated
against, long after the file has moved on. And some settings, such as how a
machine syncs or a person's own workflows, are nobody else's business.

## Guiding policy

The model is one committed file: the intent, edited in an editor, versioned
and merged by git, reviewed however the team reviews any change. The active configuration is the latest version of that file applied to the store as an event that
carries its bytes.
What belongs in the file is decided by one test: a value is the workspace's
when two machines that disagree about it cannot both be right about the
backlog, and a person's own when they can.

## Actions

**Working-tree edits are drafts until explicitly applied.** Writing to a
schema path updates `.lit/workspace.toml` in the working tree; committing it to
git and running `lit2 config commit` activates it. Unapplied drafts do not
affect running commands, even if invalid, and commands refuse to run if no
workspace version has been applied yet.
Serves: Operations, Data.
Spec: `specifications/workspace-file.md`, "Applying a version".

**Every write names the version it ran under.** Each event carries the id of
the workspace version active when it was written, and the log stores that version's
bytes so every replica can inspect the schema used at write time.
Serves: Data.
Spec: `specifications/events-and-store.md`, `specifications/workspace-file.md`.

**Git merges file edits; replay tracks active applied versions.** Concurrent
file edits are resolved through standard git merges. Concurrent `config commit`
applies are surfaced as contending versions in replayed state and resolved by
the next `config commit`.
Serves: Data, Operations.
Spec: `specifications/workspace-file.md`, "Applying a version".

**One document, one parse.** The model is one document rather than one table
per concern, so the parse has a single boundary, the applied version has one
id, and the person edits one file in a syntax they already know. The apply
parses the whole document and refuses, naming every fault with its key path,
so a cross-reference is caught whichever key an edit touched.
Serves: Complexity, Operations.
Spec: `specifications/workspace-file.md`, "Validation".

**The engine knows roles; the file supplies names.** Code knows level
numbers and the roles of a leaf and a node, never their names, so renaming a
level needs no migration and a selector on a level works under any name. The
default profile is a data file in the same grammar, applied at init, and a
workspace that wants a different hierarchy, fields or columns edits data.
Serves: Operations; project-intent.md, "Flexibility is structural, not
anticipatory".
Spec: `specifications/workspace-file.md`, "The default profile";
`specifications/work-items.md`.

**A schema change never rewrites items.** Values, links and labels a change
leaves undeclared stay, are shown as undeclared and are counted on
`/integrity`; the engine reports and a person decides. Nothing a person typed
vanishes because a definition changed.
Serves: Data.
Spec: `specifications/workspace-file.md`, `specifications/work-items.md`.

**Personal settings stay personal.** How a machine syncs and caches, and a
person's own layer of workflows, live in that person's configuration; the
records they produce are in the store either way.
Serves: Operations.
Spec: `specifications/workflows.md`.
