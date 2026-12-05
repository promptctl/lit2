# Pending verdicts

Decisions about lit's model, taken on 2026-12-05, that the strategy and
specification documents do not say yet. Until each one has moved to its home
in those documents, this file contradicts them, and `document-strategy.md`
holds work while documents contradict each other. This file is deleted when
the last verdict has moved.

It has three parts. **Decided** items are rulings. **Proposed** items are
designs offered to carry out a ruling; none has been ruled on. **Undecided**
items wait for a ruling.

All of it serves `project-intent.md`, "Flexibility is structural, not
anticipatory".

## Decided

### How the model is designed

1. **The model is designed before the code.** The domain's sentences, its
   states, the types and the signatures are written and agreed before any
   function body, and a ticket's text is taken from them. A branch the types
   do not call for means the model is wrong, and the model is what gets
   fixed. Rearranging code over a wrong model moves its conditionals without
   removing them.
2. **The model itself is open to change.** A capability is kept for what it
   is worth to whoever uses it. When a smaller model gives the same
   capability, the smaller model wins. The model is minimal and built to be
   extended, not an exhaustive closed list, because a closed list is reopened
   for every new need.
3. **A special case is gone only when no site can tell the cases apart.** A
   design that leaves one place asking the old question has not removed it.
4. **Every node is handled the same way by construction.** The root, an item
   with children and an item without are not three kinds for the code to tell
   apart.

### Fields

5. **`description` is the field's name.** "Body" is the general word: an
   item's description is its body, and a comment is only a body.
   Replaces `body` as an item's field in `specifications/command-line.md` and
   `specifications/access.md`.
6. **A declared field may be prose.** No reason for the restriction was
   found, and the engine already seals any field of kind `text`.
   Replaces "Custom fields are not prose-shaped" in
   `specifications/work-items.md`.
7. **A check is a field of an ordinary type.** It is declared and read like
   any other field and has no syntax of its own.
   Replaces a check as a thing apart from fields in
   `specifications/columns-and-requirements.md`.
8. **The `prompt` field is removed.** A description is already text given to
   whoever works the ticket, so a second field for that adds nothing.
   Replaces `prompt` in `specifications/access.md` and
   `specifications/fold.md`.

### ScheduleState

9. **`status` is renamed `ScheduleState`.**
10. **Items at every level have a ScheduleState, and each level declares its
    own columns.** A story's columns and an epic's can differ entirely.
    Replaces "Nodes roll up; leaves move" in `strategy/process.md`, and "A
    node has a stage, not a column" and "Requirements bind to level 1 only"
    in `specifications/columns-and-requirements.md`.
11. **A ScheduleState is moved by a person or by a workspace rule, and is
    never derived.** A rule's move is the same as a person's: it does not
    block a later move and needs no override.
12. **A container's state follows its children by rule.** An epic can enter
    its in-progress column when a child does, and its finished column when
    its last child finishes. Because this is a rule, a workspace can decline
    it and a person can still move the container by hand. Some people want to
    close containers by hand rarely and others usually, and a derived state
    serves only the first.

### Rules

13. **One general mechanism: a change causes a write somewhere else.** Rules
    are declared in the workspace file. Each has a name, says which items it
    applies to and under what condition in the selector grammar, and says the
    write it makes. It is built from the primitives lit already has and kept
    simple.
14. **Every change records who or what made it:** a person, or a named rule.

    ```
    ABC-123/ScheduleState  In-Progress → Completed  by dana
    EPIC-3/ScheduleState   In-Progress → Completed  by rule epic-follows-children
    ```
15. **A command and every rule effect it causes are one transaction.**
    `--dry-run` shows the whole transaction and writes nothing. Undo reverses
    the last transaction. A rule that would return a field to a value it held
    earlier in the same transaction is a cycle, and the transaction is
    refused.
16. **A rule's move is authorized by the rule,** not by the person whose
    action triggered it. Someone who may not move an epic by hand can still
    cause it to move through a rule.
17. **Changes to the workspace configuration are permitted one kind at a
    time.** A person may be allowed to change a column and not to add a rule.

## Proposed

Each carries out the ruling it names. None has been ruled on.

- **One node shape** (4). A node has fields. A field holds one value or a
  list. A list's elements are names or nodes. The root is the node at the
  empty path, an item with no children is a node whose `children` is empty,
  and a comment and a policy member are elements of lists. Filing a child,
  adding a comment and admitting a member are then one operation: adding an
  element to a list.
- **A check is a derived field of kind `verdict`** (7). It reads `pass` or
  `fail`, as `plan/verdict` does, is declared with a level's fields, and a
  requirement reads it as `ready=pass`. A derived reading carries its reason.
- **`stage` is the column's flag** (10). It is `initial`, `terminal` or
  neither, read through the column a ScheduleState names, so it has one
  definition for every item. It stays because it lets the engine and rules
  work without naming a column. The summary of a container's children keeps a
  name of its own, which a rule reads.
- **A field that names a node is read through** (4). Selectors already write
  `parent/stage`. `level/name` would read the same way, so "epics" is
  `(level/name=Epic)`.
- **`status/reason` and `status/of` are parts of the ScheduleState value**
  (2), not fields with a write class of their own.
- **Written by proposal belongs to the policy node** (4), stated once; its
  fields are ordinary. Who may write, whether a field is stored or computed,
  and when a write takes effect are three separate questions.
- **An event names its subject one way, by node id** (4). The root has a
  fixed id, an element is named by its own id, and "new" is the event's type.
  The repository has no release tag, so no event shape has shipped.
- **A rule is a handler whose action is a write** (13). It has the handler's
  `on` and `where`, its address as its name, and its `enabled` switch. It
  fires on an event and never while a condition holds, or reopening a
  finished container would fire it again at once.
- **Setting a field to the value it already has is nothing,** not a cycle
  (15).
- **An apply is judged by its difference from the version in force** (17).
  Each changed path needs the applier's capability for that path, the check
  the policy document already gets.
- **Adding a rule needs the permission for what the rule writes** (16), so a
  rule never does more than its author could.

## Undecided

- **Whether a rule's move is written or computed.** Written: the command
  that triggered it appends it to the log. That is simple, but when two
  machines each finish one of a container's last two children offline, no
  command sees the condition, and nothing fires after they sync. It also
  stores what a rule could compute, which `strategy/derivation.md` rules out.
  Computed: every machine's fold places the move right after the event that
  caused it. That has no gap and nothing to forge, and it makes the fold
  evaluate workspace rules, which it does not do today.
- **Per-item switches for rules:** a field that stops rules writing to an
  item, and one that stops an item triggering them. The alternative is an
  ordinary field that a rule's `where` reads.
- **How undo works.**
