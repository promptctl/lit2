# Identity, access and encryption

Carries out `strategy/authority-and-visibility.md`.

## Identity

Every event's attribution is `(checkout, principal, agent)`:

- **checkout**: the 128-bit token in the checkout's private git dir, which
  claims and writer refs key on. It says where the work happened.
- **principal**: the person on whose authority the event is written. There
  is one principal per person, not per clone.
- **agent**: an optional opaque label the invoking harness supplies, shown
  beside comments and history.

The principal id is the fingerprint of the principal's public signing key:
opaque, stable, and the only identity form that enters the store. No
username, hostname or session id is stored. Display names live in the
policy's member entries and are rendered at display time. `own` reads the
principal on a node's create event. Ids carry nothing of a title, topic or
creator (`specifications/events-and-store.md`, "Ids").

`get /me` prints the three and the tiers available to this principal.

A store is opened through the principal the clone signs for and the tier
keys available to it. Key material lives once per clone under `<git-common-dir>/lit/`,
beside the store's root and outside it, never in the store; the signing key
and the encryption key are separate files.

## Crypto suite

Go's standard library and its extended crypto packages: Ed25519 for
signatures, X25519 for key wrapping, each its own key and never one
converted into the other, ChaCha20-Poly1305 for envelopes, HKDF for the
commitment subkey. The age file format is the reference design. The suite
is replaceable: every signature and every envelope names its suite, so a
second suite can coexist with the first without a schema change.

## Principals and keys

**Signing key.** A principal is a signing key of the suite. Every event is
signed, from the first event of every store, by its principal or by a key
the principal delegated (the signed header is
`specifications/events-and-store.md`, "Event model").

**Encryption key.** A principal signs; it never decrypts. Each member entry
also carries a separate X25519 encryption key, signed by the principal, and
tier keys are wrapped to it. This is the OpenPGP encryption-subkey and
Signal signed-prekey split. Because the two secrets are separate files, a
process can hold a member's read without its signing authority, and the
signing key can sit behind a keychain or token while reads go on. The
encryption key rotates by a new signed entry; the principal's identity does
not change.

**Recovery phrase.** `lit2 admin init` sets up the keys silently and prints
one recovery phrase, with one sentence saying what losing it costs. The
phrase restores both keys, each derived from the phrase's seed under its
own domain-separation label.

**Delegated keys.** A principal can delegate a signing key. The delegation
is a signed record naming the delegate's public key, a capability set and
an expiry. The capability set is a subset of the delegator's own
`(verb, glob, binding)` triples. It is an ordinary write by the delegator
under `/members/<its id>/delegations`, and since it grants nothing the
delegator lacks, it needs no approval.

- An event signed by a delegate cites its delegation. Replay applies it
  only if it falls inside both the delegation's scope and the delegator's
  capabilities at the event's position.
- Attribution is the delegator, with the delegate key recorded beside it,
  so `own` follows the delegator.
- The delegation ends at its expiry, or earlier when the delegator or a
  `member.admin` holder removes it. Neither rotates anything, because a
  delegate holds no tier keys by default. A delegate that must read gets
  its own encryption key and an ordinary read grant, which is forward-only
  like every read grant: expiry ends its writes, and only rotation ends its
  reads of new content.
- Each clone signs with a key its person's principal delegates to it; a
  checkout is told apart by its checkout id. A contributor can also be
  given a key scoped to one ticket's subtree.

Precedent: OpenSSH certificates (short-lived keys signed by a holder, with
principals and expiry) and TUF delegated roles.

**Succession.** A principal id is permanent, so key rotation and device
replacement go through a succession record linking the old principal id to
the new: `add /members/<id>/succession <new-principal>`. Own-bindings and
tier entitlements follow the link. A succession transfers everything the
old principal owned, so its authorization has two cases:

- **Old key still available:** its own signature plus one `member.admin`
  countersign. The old key's owner re-wraps every epoch key available to it to
  the new key in the same write.
- **Old key claimed lost:** the owner-set threshold. The record authorizes
  the transfer; each tier's restoration is then an ordinary grant by any
  current member of that tier, and the new principal's access to a tier is
  pending until one of them re-wraps. The signing owners need not hold the
  keys.

A succession for an owner's key always requires the threshold. The record
moves no key material itself.

## Enrollment and joining

The first policy is the **initial enrollment**, signed by the initial owner
during `lit2 admin init`. Event verification starts at this pinned event and
ignores anything ordered before it. `lit2 admin init` writes the signed
enrollment first and then applies the default workspace profile as version
one, because every event must be signed by an enrolled principal.

The clone — not the event stream — determines which initial enrollment
identifies its store. When `lit2 admin init` initializes a new store, it
writes that enrollment event's ID to `.lit/initial-enrollment` in the work
tree (to be committed to git) and pins it locally under `<git-common-dir>/lit/`.
A joining clone reads `.lit/initial-enrollment`, pins that event ID once, and
appends a signed membership request, printing instructions for an owner to
approve it. Every replay starts from the pinned initial enrollment. Any other
`policy.enroll` event (for example, from two unsynced clones initialized
independently) is rejected as `not_initial_enrollment`, and its principal
instead requests membership in the store identified by `.lit/initial-enrollment`.

An owner adds the member with `add /members '{principal, role}'`. With one owner the
threshold is one, so the proposal and its approval are one command. Once the member addition syncs, the tier's epoch keys are wrapped to the joiner and the
backlog reads in full. Key exchange, wrapping and epochs are invisible to
both.

## The policy

The policy is the member list (principal, display name, signing key,
encryption key, role, and the tier keys wrapped to that member), the role
definitions, and a monotonically increasing version. It lives in the store
as events: `policy.propose` carries the new document and `policy.approve`
cites its hash. A version activates at the causal position where the
approvals the previous version requires are all present.

Membership verbs are paths, each compiling to a proposal and, where the
writer's own signature suffices, its approval:

```
add /members '{principal, role}'
set /members/<id>/role editor
rm /members/<id>
set /policy/threshold 2
```

**What a signature covers.** The verifier decides which approvals a change
needs by diffing it, never by the signer's framing:

- A `member.admin` signature alone covers changes to non-owner rows.
- Any diff to the set of principals holding the owner role (add, remove,
  promote, demote) needs the owner-set threshold. A policy update that adds
  an owner under an ordinary signature is invalid.
- Any change that widens a role's capability bundle needs the threshold,
  because role definitions live in the same document and widening a role
  would otherwise grant owner-equivalent control without touching the owner
  set. A `policy.admin` signature alone covers edits that widen nothing:
  narrowing a bundle, renaming, reordering.

**The owner threshold.** Owner-set changes follow TUF root rotation: the new
document carries signatures from a threshold of the old owners and of the
new. The threshold defaults to 1 while there is one owner and to a majority
of owners once there are more; `set /policy/threshold <n>` sets it
explicitly. For removal and demotion of an owner, the old-owner quorum
excludes the owner being removed or demoted, so a two-owner workspace can
shed an unresponsive or compromised owner.

**Policy version on events.** Every event carries the policy version its
writer ran under. An event citing a lower version than its writer's previous
event fails verification: a writer that has seen a newer policy cannot author
under an older one. Regardless of which version an event cites, it is authorized against the
active policy version at its causal position, ensuring demotions and removals take effect immediately.

## Capabilities and roles

A capability is a triple **(verb, path glob, binding)**:

- verb: `get`, `set`, `add` or `rm`;
- glob: the scope, a subtree, a level or a field;
- binding, currently: `own` (the principal on the create event of the node
  the path names, an item or a comment), `assignee` (the principal claiming
  the node's lane, as computed by replay,
  `specifications/lanes-and-claims.md`), `own-or-assignee`, or `all`.

The distinction between capability-based `get` denials and tier encryption keys is covered in
`strategy/authority-and-visibility.md`, "Actions".

Every mutation needs a capability:

| write | capability |
|---|---|
| filing | `add */children` |
| a transition | `set */schedule_state` |
| a comment | `add */comments` |
| re-tiering | `set */tier` |
| applying workspace configuration | `set /workspace` |
| membership | `add /members`, `set /members/*/role`, `rm /members/*` |
| the threshold | `set /policy/threshold` |
| erasure | `rm * --purge`, `rm * --destroy` |
| a rewrite of history | the rewrite event the verb mints |

A column is not a capability condition; which `schedule_state` transitions are
valid is enforced by the requirement gate
(`specifications/columns-and-requirements.md`). Closing is
a move to a terminal column, so whoever may move an item (and add a
`relates_to` entry when that column's entry requires one) may close it. A
workspace rule move computed during event replay is authorized by the active
workspace rule itself rather than by the principal whose write triggered it
(`specifications/replay.md`, "Rule replay").

**Capability check on write.** Write authorization uses the exact same check as
replay. Adding or removing a `relates_to` relationship checks `add` or `rm` on
`relates_to` against both endpoint items. Before appending, a command replays
its candidate events onto the writer's
current state; if replay rejects any candidate event as unauthorized,
the command writes nothing and reports each missing
capability. Bulk forms fan out to the per-path check, so a selector or a
`--json` list grants nothing a single write does not, and refusal of any path
refuses the whole command.

**Default roles.** Roles are named bundles of capabilities, spelled as path
globs in the default profile. A workspace may change any of them.

| Role | Capabilities beyond the previous row |
|---|---|
| observer | `get`, holding the tier keys granted to them; no write verbs |
| contributor | `add */children`; `set */schedule_state` bound `all`; `add own/*`; `set own/*`; `add */comments`; `rm own/*/*`; `rm own/*` at level 1 |
| editor | `set */*` and `rm */*` bound `all` at level 1 and above; `set */rank`; `add */relates_to`, `rm */relates_to/*`; `set */tier` |
| owner | everything, including `set /workspace`, `rm * --purge`, `rm * --destroy`, `member.admin`, `policy.admin`, `set /policy/*` |

A contributor's `set */schedule_state` is bound `all` because pulling the top
of the shared queue regardless of creator is the agent workflow. A contributor
cannot delete another's ticket (`own` on `rm`) or an epic, even its own (the
level-1 glob).

Per-subtree delegation is a glob rooted at a node, TUF's delegated-paths
primitive. The default profile ships none.

## Verification

The rule, for each event in total order:

1. Check the signature against its principal's key (or its delegation, as
   above).
2. Check the intent against the active policy at the event's causal
   position.

An event that fails verification is retained in the log as rejected and counted
on `/integrity` with its writer. Every receiver runs this check on a writer's
published segments before accepting them, and a write command runs it on its
own events before appending them. Forged or unauthorized events are
rejected without mutating state, so two clones with the same events
replay to identical state while preserving local logs intact. If a modified client appends
a refused event anyway, every receiver rejects the published segment and
`/integrity` reports the writer and the event.

A remote serving a writer's history older than, or diverging from, the one
already verified is refused, not adopted.

**Removal and offline work.** After `rm /members/<id>`, the removed
principal's events after the removal's causal position fail verification. A
principal that stays offline from its removal can mint events whose
positions sort before it; replay applies them like any offline
work created prior to removal, and lists them with their `recorded-at` timestamp
for an owner to review and rewrite if needed.

## Tiers and envelopes

**Granularity.** The unit of policy is the tier on an item or comment; the
unit of encryption is the text field.

- Every item carries `tier`, a structural field. It governs the item's text
  fields: `title`, `description`, every declared field of kind `text`, every
  checklist entry's `body`, and every `--reason` recorded on a write event.
- Every comment carries its own `tier`, defaulting to its item's, and sealing
  its `body`, so a single comment can be restricted, as Jira restricted
  comments and GitLab internal notes do.
- Structural fields (ids, `schedule_state`, level, rank, lane, timestamps,
  `relates_to`, labels, and declared `number`, `date`, `enum` and `pattern`
  fields) stay plaintext: every member sees that an item exists, where it ranks
  and how it relates.

Claims, rank, and lane sequencing read structural fields (`schedule_state`,
`relates_to`, labels) and whole member and child sets, so they work the same for
every reader. The backlog
currently lists every item and redacts what the reader cannot open; one
renderer produces every view and applies that redaction. A reader without
the key sees the skeleton: id, column, lane, labels, `relates_to`, and an
envelope where the encrypted text is.

**The envelope.** Every text field is wrapped in `{suite, tier, epoch, nonce,
ciphertext, commitment}` from its first event, sealed and opened at the
verb layer, so replay, the store, the snapshot cache, and sync see only opaque bytes
(`INV:opaque-envelope`). `@` references are normalized before the envelope
seals. The nonce is fresh per encryption. The encryption key is the item's
or comment's **content key**, independent randomness generated at creation
and stored wrapped under the tier's epoch key named by `epoch`; the wrapped
copy rides the item or comment, not each envelope.

**The commitment** is a deterministic keyed hash of the plaintext, keyed by
an HKDF subkey of the active epoch key at write time. It makes content
equality checkable without decryption: replay compares commitments rather than
envelope bytes, because fresh nonces make two encryptions of identical text differ
byte-for-byte. Equal commitments represent one value; concurrent writes with
different commitments produce a text conflict, resolved by a write from a
principal holding the tier. A checkout that cannot read the tier reports
which tier is needed and leaves the conflict for a keyholder.

Chosen: an epoch-keyed commitment. Considered: a stable per-tier commitment
key, which survives rotation. The stable key would give every removed member
a permanent oracle for testing guesses against future content; the
epoch-keyed one only loses equality detection across a rotation, so an edit
pair straddling a membership change can show a spurious text conflict that
a keyholder confirms. The remaining cost, that anyone can see two same-epoch
encrypted values are equal, is the trade git-crypt makes for diffability,
paid here only for whole field values.

**Reading without the key.** A replica lacking a tier key replays the exact
same state as one holding it, and never treats undecryptable text as empty. A
selector atom matching a text field by content evaluates to `unknown (tier <name>)`
(`specifications/columns-and-requirements.md`, "Selector atoms"). Full-text
search checks what the reader can decrypt and reports how many envelopes could
not be opened.

## Keys, grants, rotation and erasure

**Epoch keys.** Per tier, a symmetric epoch key. Every epoch's key, current
and historical, is wrapped to each entitled member's encryption key in the
policy, the SOPS recipient pattern.

**Grant.** Granting read wraps all of the tier's epoch keys to the new
member, so a joiner reads the tier's whole existing backlog.

**Removal** rotates every tier the removed member had access to into a new epoch
wrapped to the survivors only, the Megolm and Signal sender-keys pattern. Old epochs are not
re-encrypted. The output says the removed member keeps what they could
already read.

**Destroy.** `rm x --destroy` crypto-shreds content keys. Content keys are
independent randomness, never derived from the epoch key, because a derived
key is a function of a secret every tier member still holds and destroying
it destroys nothing. Each encrypted item and each of its comments carries its
own content key, because comments tier independently of their item; destroying
an item shreds its key and all of its comments' keys, whatever their tiers.
Destroy is a rewrite that drops the wrapped copies on every replica that
syncs, and no holder of any epoch key can reconstruct them.

**Default tier.** Every workspace has a default tier that all members hold.
A new workspace starts with one tier, encrypted, all members entitled. A
project that wants its backlog world-readable, as lit's own repo does, sets
the default tier to plaintext.

## Changing a tier

`set x/tier <tier>`, on an item or a comment. Members of the tier see nothing
different; others see the skeleton.

- **Narrowing** restricts only the future: existing history stays under the
  old tier.
- **Widening** mints a fresh content key for the item, re-encrypts its
  current field values under it, and wraps it to the destination tier's
  epoch key. The old content key and the history it encrypts stay under the
  old tier, because re-wrapping the old key would expose the history too.
  The widening write is performed by a principal holding both tiers.

## Documented limits

- **Destroy removes recovery, not confirmation of a guess.** The commitment
  outlives the shred and its key is an epoch subkey members still hold, so a
  tier member can test a guessed plaintext against a destroyed field.
- **A lost signing key without a succession** leaves own-scoped rights on the
  old principal until an owner reassigns them.
- **Key loss is data loss.** Every tier key is wrapped to all of its members,
  so any surviving member can re-wrap for a recovered member; the fatal case is
  a sole member losing both key and phrase, which the printed phrase exists to
  prevent.

## Undecided: policy growth

The policy is O(members × epochs ever minted), with wrapped keys for every
historical epoch carried by every replica. Its form must state a bound or a
compaction strategy, or show why churn keeps it small.
