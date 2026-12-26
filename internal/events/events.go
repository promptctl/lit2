// Package events defines the event record wire format, payloads, identifiers,
// cryptographic signatures, and text envelopes.
//
// Decode parses a stored log record into an Event while preserving unknown
// wire fields (INV:preserve-unknown). Mint signs event drafts at sequential
// causal positions and assigns created identifiers. Compare defines the
// deterministic total order used by replay. Envelope wraps text values
// opaquely below the verbs layer, Suites verifies signatures against
// principals, and Key manages private key files and BIP-39 recovery phrases.
// All functions are pure; entropy and timestamps enter from package root
// `[LAW:effects-at-boundaries]`.
package events

// Agent is the label the invoking harness supplies, or its absence.
//
//sumtype:decl
type Agent interface{ agent() }

// Labeled is an agent label: an opaque string, shown beside comments and
// history, never interpreted (§3.14).
type Labeled struct{ label string }

// Unlabeled is an invocation whose harness supplied no label.
type Unlabeled struct{}

func (Labeled) agent()   {}
func (Unlabeled) agent() {}

// String is the label as the harness supplied it.
func (l Labeled) String() string { return l.label }

// AgentFrom reads the label from LIT_AGENT's value (D7): empty is Unlabeled
// and anything else is the label, kept opaque, so the read cannot fail.
func AgentFrom(env string) Agent {
	if env == "" {
		return Unlabeled{}
	}
	return Labeled{label: env}
}
