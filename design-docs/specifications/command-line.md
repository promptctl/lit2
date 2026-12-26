# Paths and the command line

Carries out `strategy/command-line.md`.

## Node and path

Every node has a path: an item, then `/` and a field, then a sub-id, as deep
as the tree goes. Item ids use `.` for children; `/` descends into a node's
fields. A path beginning with `/` is anchored at the workspace root. The two
separators cannot collide: `.` is part of an id and only ever precedes a
minted child id, `/` only ever precedes a field name. An item is addressed by
its own segment; how ids are minted, rendered and parsed is
`specifications/events-and-store.md`.

```
dee                     the item
dee/title               scalar
dee/description         scalar
dee/schedule_state      scalar, validated against the level's column graph
dee/labels              list
dee/comments            list; elements have system-minted ids
dee/comments/43s        one comment (carries body)
dee/comments/(by=claude_64e3)   one session's comments: a selector filters any step
dee/blocks              list of item ids
dee/parent              scalar item id
dee/claim               scalar, the lane's claimant, not settable
dee/stage               scalar, derived from the column
dee/children_stage      scalar, derived summary of direct children
792a.dee/description    a child's field: `.` for the child, `/` for the field
/levels/1/columns       level 1's column graph
/rules                  the workspace state rules
/lanes/datetime         a lane at the root
/lanes/dee              the one-member lane a level-1 item in no lane is
/integrity              a computed field on the root
```

### The root

Bare `lit2` is `get /`. The root prints its children, `lanes`, `levels`,
`integrity`, `next` and the `workspace` line, then the handlers bound
`read /`. Derived nodes on the root are read like any other path:

```
get /lanes                              the backlog: lanes in rank order
get /next                               the head this checkout should work
get rin/next                            the same walk, over the lanes whose head is under rin
get /integrity                          conflicts, rule cycles, and rejected or unapplied events
get /me                                 this checkout, principal, agent label and available tiers
get /members                            the policy's members
get /levels/1/columns                   level 1's resolved column graph
get /rules                              the resolved workspace rules
get /workflows                          the resolved workflows
```

### Everything else is a path

Every tracker operation is a verb on a path:

```
set dee/schedule_state plan             a transition; out of initial at level 1 it claims the lane
set dee/duplicates '[4ou]' dee/schedule_state dup   a move with the link its column's entry needs
set dee/deleted false                   restore
add /lanes/datetime/claim               take the lane
set dee/parent rin                      reparent
add dee/blocks 4ou                      a dependency
add rin/children '{title:…}'            file under rin, at the level below it
add rin/children '{title:… children:[{title:…}]}'  file with its own children
add /children '{title:…}'               file at the top level
get dee/history                         every change to dee, each beside its reason
get '(stage=active updated<-6h)'        in-flight work untouched for six hours
get '(text~"…")'                        search
```

Maintenance (init, sync, gc, export, import) is under `lit2 admin`, and
applying and inspecting configuration is `lit2 config commit` and
`lit2 config status`.

## Verbs

```
VERB  TARGET          DOES
get   path...         read. Many paths; shared ancestors printed once.
set   path value...   replace a scalar or a whole list. Pairs. Echoes old → new per path.
add   path value...   append to a list. Pairs. The system mints the id and echoes it.
rm    path...         delete a node: a ticket, a comment, a label, a dependency.
```

What each write mints is the verb-to-intent table in
`specifications/events-and-store.md`.

- `set` on a list replaces the list. `set` echoes every element it removed.
- `add` appends; a list value appends each element. `add` never takes an id
  for the element it creates: for comments and children the system mints
  the id and echoes `+ $/comments/43s`.
- `rm dee` is `set dee/deleted true`, a reversible tombstone, and
  `set dee/deleted false` restores it. `rm dee/comments/43s` is
  `set dee/comments/43s/deleted true`; `get dee/comments` still lists the
  comment, marked. A deleted item matches a selector only when the selector
  names `deleted`. `rm dee --purge` rewrites the item out of history.
- There is no `undo` verb: a command and every workspace rule effect it
  triggers echo their full `old → new` diff together, and reversing a change
  is `set` back from the echo, or from a text field's numbered versions:
  `get x/description/versions/N | set x/description -`.

Flags:

- `--reason "…"`, on every write: carried on every event the write mints, as
  an encrypted text envelope, and printed in `get x/history` beside the
  change.
- On `get`: `--sort <path>` orders the matches by a scalar field, `--desc`
  reverses, `--limit N` keeps the first N. Without them matches print in
  backlog order.
- `--json`: see "Output".

### Argv

Argv is parsed with the standard library and a scan over one command table:
its rows, each named by `commandname` as a verb or a group's command
(`admin init`), and what a bare `lit2` runs. A flag is `--name` anywhere,
`--` ends the flags, `-` is a value.

## Values

The literal grammar, one for every value a verb takes:

- a bare word;
- a `"quoted string"`, in which `""` is a literal `"` and every other
  character is itself, a newline or a backslash included, so a regex or a
  path passes through the shell and lit2 untouched;
- `-` for stdin, once per command; for a list path, one element per line,
  so a `get` of ids pipes in;
- `[a, b]` for a list, `{k:v k:v}` for an object;
- `@id` for the addressed node's own id;
- inside one `add`, `@N` for the Nth object the value declares in document
  order, so `'[{title:A}, {title:B blocks:[@1]}]'` files two tickets with
  the edge between them in one call.

A selector or glob is never a value. Selectors, globs, lists and objects are
made of shell metacharacters, so on a command line they are single-quoted:
`get '(schedule_state=backlog)/title'`, `set 'rin.*/priority' urgent`. Unquoted in
zsh, they fail before lit2 runs.

### `@` references in text

In text fields, `@` before an item ID or `@N` is an item reference: stored as
`@<segments>` and rendered as `@` plus the item's current display ID, so
`"see @2 for the API shape"` in a batch renders as `see @lit-ids-1f9.zc7 …`
after a rename and round-trips cleanly through `get` and `set`. `@@` escapes
a literal `@`; any other `@` is left as-is so email addresses and decorators
need no escaping. Doubling is the sole escape rule: `""` inside quoted
strings, `@@` inside text references.

## Selectors and globs

A **selector** is a query in parens that expands to ids, and the path
continues after it: `(schedule_state=backlog labels=bug)/priority`. It is a list of
atoms, space-separated, all of which must match; the atoms and their evaluation
results are `specifications/columns-and-requirements.md`, "Selector atoms". Below an
item,
a selector filters its comments and history like any list:
`dee/comments/(by=claude_64e3)`.

A **glob** expands to the paths it matches: `rin.*` is every child of `rin`,
`*/title` every item's title. The same glob grammar binds handler hook events
(`specifications/workflows.md`).

## Bulk

A write with many paths is one write. It takes three escalating forms:

1. **Many paths.** `set dee/priority urgent b64/priority urgent`.
2. **Globs.** `add 'rin.*/labels' decompose`; `get '*/title'`;
   `set 'unfiled.*/parent' @id`.
3. **Selectors.** `set '(schedule_state=backlog labels=bug)/priority' urgent`.

A refusal of a bulk write lists the paths that would have landed. Bulk
filing is a list value on one `add`, each item's fields as keys.

## Output

Output is a contract `[LAW:nothing-unseen]`.

- `get` prints exactly the paths it read, with `$` standing for the ticket,
  so what is read is what is typed, and prints each shared ancestor once:

  ```
  $ = template-unfiled-792a.dee
  $/title         dateInZone accepts zone names in any letter case
  $/lane          datetime
  $/comments/43s  [claude_64e3…] Facts from PR #43 …
  ```

- `get` on one scalar prints the bare value, so it pipes. `get` on many
  paths or a glob prints `path<TAB>value`, one per line, so it can be
  grepped and fed back to `set`. A value holding a newline, a tab, a quote
  or an edge space prints as a quoted string, `""` for a quote and
  everything else verbatim; every other value prints bare. So a line splits
  on its first tab, a quoted value runs to its closing quote across as many
  lines as the body has, and the round trip holds for a body with no
  backslash anywhere for the shell to eat. The read–edit–write round trip
  works without JSON.
- Every write echoes the diff it made, one line per path:
  `dee/schedule_state backlog → plan`.
- Every workspace rule move and derivation a write sets off is echoed with it,
  naming the rule for rule moves:
  `⇒ rin/schedule_state backlog → active   by rule epic-starts`,
  `⇒ dee/claim = this checkout`.
- `--dry-run` prints the expanded selector or glob first, then the full
  transaction (direct diffs, triggered rule moves, derivations and handlers)
  the write would echo, then `(dry run: nothing written)`. On `rm x --purge`
  it prints the subtree, each item's comment and edge counts, and any lane
  that will have no members.
- A refusal is `error (reason=<reason>): <path> …; nothing written`, then
  one line per cause.
- `--json` on one scalar prints the scalar; on many paths, one object keyed
  by path.

## Exit status

The exit status is part of the contract "Output" states: it tells whoever
ran lit2 what to do next. A failure names its reason, each reason belongs to
one of four classes, and the class is the status.

| status | class | what happened |
|---|---|---|
| 0 | | the command did what was asked |
| 1 | refused | a requirement, rule cycle, or capability check refused the command; nothing was written |
| 2 | | lit2 ended a run it could not record |
| 64 | usage | the arguments are not a lit2 command line (`EX_USAGE`) |
| 70 | internal | lit2 failed, and recorded why (`EX_SOFTWARE`) |
| 78 | environment | what lit2 stands on is missing or unreadable: no checkout, no initialized store, a workspace file that does not parse, a stdout that will not take the answer (`EX_CONFIG`) |

lit2 exits 2 when it has no command event to write, because its build has no
version to record or its start or end panicked, or when it lost the event
and stderr would not take the loss. Any other status means lit2 died
unrecorded.

stdout carries only the requested output. stderr carries the error line, the
line reporting an unrecorded run, and any command-log write or retention
failures: a lost command event, a directory listing or file removal that
failed, and each retained entry that is not a day file.

## The table is the schema

`lit2 --help` lists the verbs and every field from the field table: its
type, whether it is settable or derived, and what `set` validates.

Considered and rejected, because each makes the things around it expensive
to replace: a hand-written help text and a `status` subcommand; a `new`
subcommand with one flag per field; `show`, `ls`, `backlog` and `history` as
separate commands with their own output shapes; a `closed` flag and a
`close` command.
