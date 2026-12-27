# Decision Log — 2026-12-26 Redesign & Simplification Pass

> **Authority boundary (`[LAW:one-source-of-truth]`):** The live specifications under `design-docs/` are the single authoritative definition of how `lit2` works now (`design-docs/document-strategy.md`). This log records *what was decided, simplified, cut, or deferred* during the 2026-12-26 design review and *why*, so removed or rejected concepts are not accidentally reintroduced.

---

## 1. Data Model & Schema Simplifications

### D1. One column field per work item: `schedule_state` (cut `stage`, `children_stage`, `rollup`, and compound `status/*`)
- **Decision:** Every work item at every level has one pure-scalar field, `schedule_state`, holding the bare name of its current column in its level's column graph (`/levels/<n>/columns/<name>`, with subtree overrides at `<node>/levels/<k>/columns/<name>`). Removed `stage`, `children_stage`, `rollup`, and compound transition subfields (`status/reason`, `status/of`).
- **Rationale:** On a Kanban board, the column an item sits in *is* its schedule state. Maintaining `stage` or `status` alongside `schedule_state` created competing representations of the same concept (`[LAW:one-source-of-truth]`), while `rollup` describes a category of derived aggregation rather than a specific field. Engine lifecycle behavior (creation placement, level-1 lane claiming, completion) reads `initial` and `terminal` flags directly off the column definition, and container progress is exposed directly as `children/open` alongside `children/count`.
- **PRs & Spec:** PR #14, PR #19 (`c1682b5`); `design-docs/specifications/columns-and-requirements.md`.

### D2. Uniform 128-bit `NodeID` model, three settlement modes, unified `field.set`, and `body` on child nodes
- **Decision:** Represent the workspace root, work items at any level, comments, checklist entries, lanes, and policy members uniformly as `NodeID`-addressed nodes governed by schema descriptors across three settlement modes:
  1. **Immediate** (append intent events to the checkout log),
  2. **Policy quorum** (signed `/policy` and `/members` proposals taking effect once threshold approvals land), and
  3. **Configuration draft** (edits to `.lit/workspace.toml` in the working tree, activated via `lit2 config commit`).
  Collapse `transition` and `checklist.set` wire events into `field.set` (with conflict resolution determined by the field's schema descriptor: multi-value conflict candidates on ordinary scalars, causal total-order LWW on `schedule_state`, and final `done`/`abandoned` winning over `pending` on checklist `state`), and standardize on `body` for text on comments, workflow handlers, and checklist entries.
- **Rationale:** Splitting `ItemID` from `ElementID`, leaves from containers, and `field.set` from `transition` / `checklist.set` forced every package from `events` through `verbs` to branch by entity class (`[LAW:one-type-per-behavior]`, `[LAW:dataflow-not-control-flow]`). Once transitions and checklist updates no longer carry special embedded subfields, separate scalar-write event types are pure duplication.
- **PRs & Spec:** PR #14, PR #21 (`57024cd`); `design-docs/specifications/work-items.md`, `design-docs/specifications/events-and-store.md`.

### D3. Bidirectional `x/relates_to` replacing `[links.*]`, `blocks`, `blocked_by`, `blockers`, and `duplicates`
- **Decision:** Delete top-level `[links.*]` declarations, per-link-type item fields (`blocks`, `duplicates`, `relates`), and the derived `blocked_by` and `blockers` fields. Replace them with a single built-in `x/relates_to` field backed by canonical edges in replay and projected onto both endpoint items:
  - Built-in types (zero config required): `blocker` ↔ `blocks` (directed, acyclic dependency), `duplicate` (symmetric), `superseded_by` ↔ `supersedes` (directed), and `related` (symmetric), plus optional custom `[relation_types.<name>]` (`inverse`, `blocking`).
  - Mutated via `add` and `rm` only (whole-list `set x/relates_to` replacement is refused).
  - Adding or removing an edge checks the writer's existing `add` or `rm` capability on `relates_to` against **both** endpoint items.
  - Each projected entry derives `open` (`true` while the referenced item is non-deleted and its `schedule_state` column is non-terminal), so column gates test `!relates_to/(type=blocker open=true)` and `relates_to/type=duplicate`.
- **Rationale:** Having separate fields for every link flavor plus two nearly identical derived dependency fields (`blocked_by` vs. `blockers`) over-specialized a single relationship concept (`[LAW:one-type-per-behavior]`). A canonical bidirectional edge in replay guarantees both tickets stay consistent (`[LAW:one-source-of-truth]`) and makes incoming blockers and duplicates visible directly on `get <id>` in O(1). Checking existing `add`/`rm` capabilities on both endpoints enforces access control without new permission primitives (`[LAW:single-enforcer]`), refusing whole-list `set` prevents accidentally wiping incoming links from peers, and deriving `open` per entry preserves historical blocker links after tickets close while unblocking dependent items automatically.
- **PRs & Spec:** PR #21 (`57024cd`); `design-docs/specifications/work-items.md`, `design-docs/specifications/columns-and-requirements.md`.

### D4. Keep `[computed_labels.<name>]` and cut `kind = "check"` / `[checks.*]`
- **Decision:** Remove top-level `[checks.*]` and per-level `kind = "check"` fields completely, placing default readiness requirements directly on `[columns.backlog]` `exit`. Keep computed labels, declared under `[computed_labels.<name>]` (`where = "(...)"`) separately from stored `labels = [...]`, and queried identically via `labels=<name>` and `labels!=<name>`.
- **Rationale:** Computed labels and `kind = "check"` fields were two mechanisms for user-defined derived predicates (`[LAW:one-type-per-behavior]`). Computed labels work across all levels and reuse the standard label selector syntax (`labels=stale`). Declaring them under `[computed_labels.<name>]` avoids TOML list-vs-table collisions; refusing `add`/`rm`/`set`/template mutations on computed label names as `derived` prevents read-write round-trip corruption; propagating `unknown (tier <name>)` preserves encrypted-tier safety; and verifying clock-free, text-content-free transitive `where` atoms at `config commit` lets workspace `[rules.*]` reference computed labels deterministically.
- **PRs & Spec:** PR #20 (`ba47f36`); `design-docs/specifications/work-items.md`, `design-docs/specifications/workspace-file.md`.

### D5. Cut `resolution` item field and per-entry checklist `reason`; keep optional event-level `--reason`
- **Decision:** Remove the `resolution` field on items (previously required on `wontfix` and `obsolete` entry) and remove the per-entry `reason` field on checklist updates. Keep `--reason "<text>"` as an optional flag on mutating commands (`set`, `add`, `rm`; refused with `usage` exit 64 on non-writes), stored as an encrypted text envelope on the write event and displayed in `get x/history`.
- **Rationale:** Having event-level `--reason`, item-level `resolution`, and checklist-payload `reason` created three overlapping places to record why an action happened—and caused `set x/schedule_state wontfix --reason "…"` to fail a gate checking `x/resolution`. Treating `--reason` uniformly as an optional commit-message-style audit note on any write event eliminates special-case close fields.
- **PRs & Spec:** PR #14, PR #15, PR #21 (`57024cd`); `design-docs/specifications/command-line.md`, `design-docs/specifications/columns-and-requirements.md`.

### D6. Scalar node-reference read-through and list sub-selectors
- **Decision:** Support reading one hop through scalar node-reference fields in selectors and requirement atoms (e.g., `parent/schedule_state`, `parent/children/open`, `parent/children/count`), returning `absent` when the target node is missing or lacks that field, and support filtering structured list elements with a sub-selector step (e.g., `!relates_to/(type=blocker open=true)`).
- **Rationale:** Enables container lifecycle rules and relationship gates to use the single shared selector grammar without bespoke builtins, while returning `absent` on root and `default_parent` containers prevents container rules from firing above real work items.
- **PRs & Spec:** PR #14, PR #21 (`57024cd`); `design-docs/specifications/columns-and-requirements.md`.

---

## 2. Rules, Workflows & CLI Surface

### D7. Deterministic workspace `[rules.*]` in replay vs. advisory `[workflows.*]` at CLI output
- **Decision:** Separate deterministic state automation (`[rules.<name>]`, stored only in applied `.lit/workspace.toml` versions in the store log, running during replay in breadth-first rule-address order with fixed-value scalar writes on `self` or `parent`, bypassing requirement gates, and refusing local cycles) from advisory guidance (`[workflows.<w>.handlers.<h>]`, layered across shipped, local `~/.config/lit`, and project configs at CLI render time). Dropped proposed multi-step config-commit approval overrides and built-in per-item rule-disable fields (use ordinary labels in `where` or subtree `enabled = false`).
- **Rationale:** Running state rules deterministically inside replay ensures concurrent offline completions (such as two clones finishing the last two children of an epic) always converge on identical container state after sync, while keeping local `~/.config/lit` files strictly advisory preserves `INV:deterministic-replay`. Standard `/workspace` capability authorization plus git commit history already protects configuration changes without extra approval modes (`[LAW:no-mode-explosion]`).
- **PRs & Spec:** PR #14 (`1d91597`); `design-docs/specifications/workflows.md`, `design-docs/specifications/replay.md`.

### D8. Scrap `undo`, keep `--dry-run` optional, and echo `(unchanged)` on uncontested no-op `set`
- **Decision:** Do not build an `undo` command. Every write echoes its full transaction diff (`old → new`, including rule cascades), and reversing an edit uses ordinary `set` (or `get x/<field>/versions/N | set x/<field> -`). Keep `--dry-run` strictly as an optional preview flag for bulk selectors/globs and `rm --purge`—never instruct agents to run `--dry-run` before routine writes. When `set` writes a value a field already uncontestedly holds, mint zero events and echo `(unchanged)`.
- **Rationale:** Rule moves carry no lock, so `set` reverses any change directly from its echoed diff without a dedicated `undo` engine. Mandating `--dry-run` in agent prompts would double mutating CLI calls, latency, and token cost. No-op idempotence prevents empty history churn and guarantees fixed-value rule chains terminate.
- **PRs & Spec:** PR #14 (`1d91597`); `design-docs/specifications/command-line.md`, `design-docs/specifications/events-and-store.md`.

### D9. Remove anti-`status` prohibition; keep read-only convenience aliases
- **Decision:** Remove the explicit rejection of a `status` subcommand from `command-line.md` (retaining `lit2 config status` and `get /workspace`). Keep three read-only / ergonomic aliases that introduce no duplicate storage: `/levels/<n>/columns/<c>/guidance`, `x/claim` on level-1 items (projecting `<lane>/claim`), and `add /children '{level: 2, …}'` routing to the level's `default_parent`.
- **Rationale:** Dogmatic prohibitions against intuitive status surfaces add friction without protecting any architectural invariant, whereas read-only projections derived from a single stored authority (`[LAW:one-source-of-truth]`) keep common reads concise.
- **PRs & Spec:** PR #21 (`57024cd`); `design-docs/specifications/command-line.md`, `design-docs/specifications/lanes-and-claims.md`, `design-docs/specifications/workflows.md`.

---

## 3. Terminology & Codebase Language

### D10. Standard software engineering English across specs, CLI, store files, and Go identifiers
- **Decision:** Eliminate coined, metaphorical, and courtroom/literary terminology across `design-docs/`, Go packages and identifiers, `.lit/` filenames, and backlog tickets:
  - `fold` → `replay` (`internal/replay`, `specifications/replay.md`)
  - `.lit/founding` / `founding` → `.lit/initial-enrollment` / `InitialEnrollment`
  - `home` (level container for parentless items) → `default_parent` (`DefaultParent`)
  - `held` / `hold` → `claimed` / `claim` (lane checkouts) and `blocked` / `unmet_requirements` (gated items)
  - `prose` → `text` (`EnvelopedText`)
  - `in force` → `active`
  - `frame` → `lane` / `column`
  - Metaphorical Go types/methods (`Judge`, `Admit`, `Inadmissible`, `About`, `Act`, `Past`, `FirstFacts`, `Truth`, `World`, `Broke`, `Gone`) → plain technical names (`PolicyState`, `Authorize`, `Rejected`, `Target`, `Action`, `Upcast`, `InitialEnrollment`, `bool`, `Harness`, `Cause`, `Missing`).
- **Rationale:** Invented project jargon forces every human engineer and coding agent to translate a private dialect before reasoning about standard event-sourcing, replay, schema validation, and access control.
- **PRs:** PR #16 (`1011bac`), PR #17 (`a80cc39`), PR #18 (`0a78c6c`).

---

## 4. Roadmap & Scope Ordering

### D11. Foundation cleanup and law hardening before new feature epics
- **Decision:** Keep CI guardrails (`lit-continuous-integration-amh`), data-model migration (`lit-model-g52`), and architectural-law hardening (`lit-law-review-xfz`) at the front of the backlog ahead of feature epics, and prune stale pre-redesign worktrees and branches.
- **Rationale:** Building new feature surfaces atop superseded prototype structures (`status`, split item/element IDs, existing law violations) compounds the volume of code that must be refactored later.
- **PRs:** PR #15 (`ba97b9a`).

### D12. Keep encrypted private text in core dogfooding scope; defer stored plans, PR reviews, and review verdicts
- **Decision:** Keep tier-encrypted private text envelopes over plaintext structural skeletons (`lit-visibility-xc1`) in the core roadmap, and defer storing plan revisions, PR reviews, and review verdicts on tickets (`lit-reviewables-0fv`, `lit-process-bv8.8fp`) out of the active roadmap.
- **Rationale:** Collaborating on a public git repository while keeping ticket text private is a primary reason `lit2` exists and is mandatory for dogfooding. Storing plans and PR review rounds inside tickets is non-essential workflow surface area that can wait until core work tracking is proven in daily use.
- **PRs:** PR #15 (`ba97b9a`), PR #16 (`1011bac`).
