# Code layout

Carries out `strategy/code-structure.md`.

```
CGO_ENABLED=0 go build ./cmd/lit2     # writes ./lit2
go test ./...                         # the fast loop: unit tests and port contracts
go test -tags integration ./...       # and every other test of git, the disk and the binary
go tool golangci-lint run
```

## Module and tooling

- Go. The user's `git` binary writes lit's repository and reads the code
  repository's HEAD and history, never writing it, in either object format.
  go-git (Apache-2.0) reads lit's repository in process, through its storage
  and object packages, so none of its transport packages is linked.
- Tests are the standard `testing` package.
- Lint is golangci-lint, run as a `tool` directive. Sealed interfaces marked
  `//sumtype:decl` and typed-integer enums make a missing case in a switch
  over them a lint failure.

## Package layers

`cmd/lit2` is the binary entrypoint and imports only `root`; its integration
tests may also import a package's `*test` helper subpackage. Every other
package unit is a directory under `internal/` (including any private
subdirectories); `testdata` and directories starting with `.` or `_` are
ignored by the Go toolchain. Each package has a package doc comment stating
its responsibility.

Packages are arranged in a strict downward dependency order: a package may
import only packages below it `[LAW:one-way-deps]`. That order is declared
once in Go alongside each package's architectural role, covering every
directory under `internal/`.

Every file under `cmd/` and `internal/`, tests included, also keeps these:

- **Only `cmd/lit2` ends the process.** Everything below it returns, so
  nothing ends a run before its command event is written.
- **Embedded files only in `internal/assets`.** A `//go:embed` anywhere else
  would ship a file the assets unit does not name `[LAW:one-source-of-truth]`.
- **No network.** lit2 opens no connection and links no transport; the
  user's `git` does all transport (`specifications/events-and-store.md`,
  "Sync").
- **An envelope is opened only where plaintext is handled**
  (`INV:opaque-envelope`): where envelopes are defined, where keys are
  loaded, where verbs encrypt and decrypt text fields, and where output is rendered.

Each rule in this document that code can break has one check
`[LAW:single-enforcer]`:

- **Import rules are enforced by one Go test:** unit import order, single-unit
  external module ownership, no network packages, single-unit file embedding,
  `cmd/lit2` imports, and no `os/exec` in the fast test loop.
- **Identifier rules are enforced by the linter:** process termination, reading
  ambient process state, and opening text envelopes.

Both checks inspect resolved Go symbols rather than import spelling, so a renamed or
a dot import changes nothing. What a check needs to know (the order, each
module's unit, the names a rule forbids, the units it lets through) is
declared in the code beside the check.

## Dependencies

Each module outside the standard library is imported by one unit, declared
for it beside the units' order, so a module nobody declared fails the same
test as an upward import violation.

## The composition root

`root` is the one place a store is opened and the clock, the writer
identity, the clone's signing key, the encryption key with the wrapped tier
keys, and the agent label are read; every other layer is handed them.
Outside `root`, no file but a test reads the process's world: the clock and
its timers; the environment, the host, the process and user ids, the user's
account, the user and temporary directories and the executable; the standard
streams, and the logger and print functions that write to them; the
arguments, which `cmd/lit2` alone may also read; entropy; and the shared
random source.

- **`now`.** The root reads the clock once at the start and hands that
  instant down as `now`; a second reading is only the command's duration.
- **Entropy** is an `io.Reader` in the process: `crypto/rand.Reader`, and
  seeded ChaCha8 in the in-process test harness.
- **Agent label** is `LIT_AGENT`: unset or empty is no label, anything else
  is the label, opaque. A run with no label records on its command event
  whether `LIT_AGENT` was unset or empty.

### On disk

| scope | path | holds |
|---|---|---|
| per clone | `<git-common-dir>/lit/store/` | the store's root |
| per clone | `<git-common-dir>/lit/`, beside `store/` | the key material (`specifications/access.md`, "Identity") |
| per checkout | `<git-dir>/lit/checkout/id` | the checkout id (`specifications/events-and-store.md`, "Log, segments and refs") |
| per work tree | `.lit/workspace.toml`, `.lit/initial-enrollment` | the committed workspace configuration and initial enrollment event ID |
| per machine | `$XDG_STATE_HOME/lit/commands/<UTC date>.jsonl` (`~/.local/state` when it is unset, empty or relative, each line recording which) | the command log: one line per invocation in one `O_APPEND` write; every write removes day files older than 30 days and reports, without removing, any entry there that is not a day file |

**Ports.** Each directory above that lit2 itself writes, and the store's
`log/`, is read and written through its own `files` port over a base that
git or the work tree names. Every element of the port's directory is checked
from that base in turn and must be the real directory at its name, never a
symlink; a file's name is one path element, and the file must be a regular
file. So no port reaches another's files, and only the store opens `log/`.
`repo/`, lit's repository, is git's and on no port, because git takes paths:
every read and every write of it, by git or go-git, first checks each
element from the common dir the same way, `repo/` among them. A `repo/` that
is a symlink, dangling or not, is refused, never read through or created
over.

**Checkout discovery** is `git rev-parse` from the working directory, under
the process's environment, so `GIT_DIR`, `GIT_WORK_TREE`,
`GIT_CEILING_DIRECTORIES` and `safe.directory` count as they do for git.

## One command, start to finish

Every verb runs this pipeline on every call; the verb and the paths are
values `[LAW:dataflow-not-control-flow]`. Replay through Evaluate are pure
functions of `(events, clock, entropy, argv, writer)`; all I/O stays at the
outer boundary `[LAW:effects-at-boundaries]`.

1. **Open.** Read every writer ref head and open log under the git common
   directory (for this checkout and sibling worktrees); load the snapshot
   keyed by `(replay-version, ref heads, log lengths)`. A cache miss or
   corrupt snapshot triggers a full replay without locking.
2. **Replay** events newer than the snapshot from sealed segments and open
   logs, verifying each event and running enabled workspace rules under the
   workspace version active at each event's position.
3. **Parse** the active workspace version from replayed state into a typed
   schema. A store with no active workspace version refuses every verb,
   pointing to `lit2 config commit`.
4. **Address.** Parse each path into a typed address and expand selectors and
   globs once.
5. **Evaluate.** `get` computes its result with `evaluate` at `now`. A write
   builds a candidate transaction: it mints and signs the candidate events,
   replays them (including any triggered workspace rule moves), and checks
   permissions and transition requirements against the resulting state. Any
   refused path or rule cycle aborts the entire transaction.
6. **Perform.** Append the validated events to this checkout's log (unless
   `--dry-run` was passed) and update the snapshot.
7. **Render.** Print the read output or write diff and run matching workflow
   handlers; with `--json`, emit one JSON object keyed by path.
8. **Record** the command event: paths, expansion, check results, minted
   events, rules fired, handlers fired and suppressed, cache hit or full
   replay, timings,
   `dry_run`, `written`. One record per invocation, in the command log, local,
   never synced `[LAW:nothing-unseen]`.
9. **Sync.** A write schedules a detached `lit2 admin sync` to seal this
   checkout's log and publish its commit, and to fetch and verify the
   others'; a read starts the same when the last fetch is older than the
   debounce.

## Testing

How lit is tested is `strategy/code-structure.md`
`[LAW:behavior-not-structure]`. Concretely:

- Replay determinism is tested as specified in `specifications/replay.md`, "The contract".
- The acceptance scenarios are `internal/scenarios`.
- The budgets in `specifications/budgets.md` run in the harness.
- No test reads, parses or depends on a Markdown file.
- Tests run in two loops. The fast loop, `go test ./...`, runs unit tests and
  each port's contract suite against both the port's in-memory fake and its
  real adapter side by side, so the fast loop exercises git and the disk in
  those suites. Every other test of git, the disk or the built binary is
  `//go:build integration`.
- A file is in the fast loop when it has no `//go:build` line, or one that
  holds with `integration` unset. A `_test.go` file in the fast loop imports
  no `os/exec`. A helper a test kit exports to make a repository, run git or
  plant a directory is defined in the kit's `//go:build integration` file,
  so a fast-loop test that calls one does not compile.
- Tests use at most five levels of hierarchy.
