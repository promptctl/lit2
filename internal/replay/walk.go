package replay

import (
	"fmt"
	"slices"

	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/store"
)

// Env is what every replay runs with, built once at the root by NewEnv: the
// registry, the suites signatures are evaluated by, and the goroutines that
// evaluate them.
type Env struct {
	registry Registry
	suites   events.Suites
	workers  int
}

// NewEnv is the replay's environment, refusing one that verifies on no
// goroutine `[LAW:parse-dont-validate]`, so a replay never meets one.
func NewEnv(r Registry, s events.Suites, workers int) (Env, error) {
	if workers < 1 {
		return Env{}, fmt.Errorf("replay verifies on %d goroutines; it needs at least one", workers)
	}
	return Env{registry: r, suites: s, workers: workers}, nil
}

// Registry is the kinds the replay decodes and replays.
func (e Env) Registry() Registry { return e.registry }

// Suites is the suites the replay evaluates signatures by.
func (e Env) Suites() events.Suites { return e.suites }

// Result is a replay's state and the replay's facts for the command event.
type Result struct {
	State State
	Facts ReplayFacts
}

// Replay replays scans, every stream from 0, from the zero State: the one
// walk, which decodes every record, keeps one of each event, sorts by the
// total order, checks every signature, and steps each in order onto s.
func Replay(e Env, f InitialEnrollment, scans []store.Scanned) Result {
	facts := newFacts()
	s := Seed(f)
	kinds := e.registry.Kinds()
	var located []events.Event
	seen := map[events.EventID]int{}
	for _, sc := range scans {
		facts.Torn += len(sc.Scan.Torn)
		ref := sc.Range.Stream.Ref
		for _, fr := range sc.Scan.Frames {
			for n, rec := range fr.Batch.Records() {
				facts.Records++
				switch d := events.Decode(kinds, rec).(type) {
				case events.Event:
					facts.Decoded.count(d)
					i, dup := seen[d.ID()]
					switch {
					case !dup:
						seen[d.ID()] = len(located)
						located = append(located, d)
					case rank(d.Body()) > rank(located[i].Body()):
						facts.Duplicates++
						located[i] = d
					default:
						facts.Duplicates++
					}
				case events.Malformed:
					facts.Decoded.Malformed++
					s = s.malformed(Malformed{Ref: string(ref.Name()), At: fr.At, Index: n, Digest: d.Digest, Why: d.Why})
				}
			}
		}
	}
	slices.SortFunc(located, func(a, b events.Event) int { return events.Compare(a.Order(), b.Order()) })
	checked := check(e, located)
	facts.Checked = len(checked)
	for _, c := range checked {
		facts.Signatures.count(c.sigResult)
		var out Outcome
		s, out = e.registry.step(s, c)
		facts.count(out)
	}
	facts.Counts = countsOf(s)
	return Result{State: s, Facts: facts}
}

// rank orders the bodies the copies of one event can carry, by how much of
// the signed payload each keeps: the payload read; the payload committed
// but unread by this binary; a body that is not the one signed; none. The
// Replay keeps the highest, so which copy stands does not depend on which
// stream arrived first. Two copies of one rank stand alike: a committed
// payload is the one the header hashes, and the other two carry nothing
// the state records.
func rank(b events.Body) int {
	switch b.(type) {
	case events.Readable:
		return 3
	case events.Unread:
		return 2
	case events.Uncommitted:
		return 1
	case events.Erased:
		return 0
	}
	panic(fmt.Sprintf("replay: %T is not a Body", b))
}

// ReplayFacts is what one replay did, for the command event: every scalar count
// is present and zero when zero, and Rejected and Unapplied list every reason,
// so a replay of nothing reads records=0 and no replay leaves no facts
// `[LAW:nothing-unseen]`. Unread is keyed by the kinds and reasons read.
type ReplayFacts struct {
	// Records is the records read; Torn the torn spans skipped; Duplicates
	// the records of an event read twice.
	Records, Torn, Duplicates int
	Decoded                   DecodeCounts
	// Checked is the signatures verified.
	Checked    int
	Signatures SignatureCounts
	// Applied is the events whose rules applied; Rejected and Unapplied
	// count the others by reason.
	Applied             int
	Rejected, Unapplied map[string]int
	Counts              StateCounts
}

// DecodeCounts is the records by what decoding made of them; Unread is
// keyed by kind and reason.
type DecodeCounts struct {
	Readable                       int
	Unread                         map[string]int
	Erased, Uncommitted, Malformed int
}

// SignatureCounts is the signature check results of the events replayed.
type SignatureCounts struct{ Valid, Invalid, UnknownSuite int }

// StateCounts is the replayed state's size and its contradictions; Versions
// is every apply replayed, and Contending the live ones holding a blob
// other than the active version's.
type StateCounts struct {
	Items, Comments, Members, Versions                                      int
	TextConflicts, Overruled, MixedForms, Collisions, Uncreated, Contending int
	Policy                                                                  PolicyCounts
}

// PolicyCounts is the policy replayed: whether it is enrolled, the version
// active, its members, and the proposals and requests waiting. Unenrolled
// is its own fact, never version 0 `[LAW:nothing-unseen]`.
type PolicyCounts struct {
	Active                       bool
	Version                      events.PolicyVersion
	Members, Proposals, Requests int
}

func newFacts() ReplayFacts {
	f := ReplayFacts{Decoded: DecodeCounts{Unread: map[string]int{}}, Rejected: map[string]int{}, Unapplied: map[string]int{}}
	for _, r := range []Reason{BadSignature{}, UnknownSuite{}, NoActivePolicy{}, NotInitialEnrollment{}, CitesFutureVersion{},
		VersionRegressed{}, Unauthorized{}, NotAnApprover{}, UnknownProposal{}, InvalidPolicy{}, NotAMemberWrote{}} {
		f.Rejected[ReasonName(r)] = 0
	}
	for _, w := range []UnappliedWhy{Unread{}, Erased{}, Uncommitted{}, Misaddressed{}} {
		f.Unapplied[WhyName(w)] = 0
	}
	return f
}

func (d *DecodeCounts) count(e events.Event) {
	switch b := e.Body().(type) {
	case events.Readable:
		d.Readable++
	case events.Unread:
		d.Unread[string(e.Header().Kind())+":"+UnreadName(b.Why)]++
	case events.Erased:
		d.Erased++
	case events.Uncommitted:
		d.Uncommitted++
	}
}

func (v *SignatureCounts) count(res events.SignatureResult) {
	switch res {
	case events.Valid:
		v.Valid++
	case events.Invalid:
		v.Invalid++
	case events.UnknownSuite:
		v.UnknownSuite++
	}
}

func (f *ReplayFacts) count(o Outcome) {
	switch o := o.(type) {
	case Applied:
		f.Applied++
	case RejectedFor:
		f.Rejected[ReasonName(o.Why)]++
	case UnappliedFor:
		f.Unapplied[WhyName(o.Why)]++
	}
}

// ReasonName is a rejection reason's wire name.
func ReasonName(r Reason) string {
	switch r.(type) {
	case BadSignature:
		return "bad_signature"
	case UnknownSuite:
		return "unknown_suite"
	case NoActivePolicy:
		return "no_active_policy"
	case NotInitialEnrollment:
		return "not_initial_enrollment"
	case CitesFutureVersion:
		return "cites_future_version"
	case VersionRegressed:
		return "version_regressed"
	case Unauthorized:
		return "unauthorized"
	case NotAnApprover:
		return "not_an_approver"
	case UnknownProposal:
		return "unknown_proposal"
	case InvalidPolicy:
		return "invalid_policy"
	case NotAMemberWrote:
		return "not_a_member"
	}
	panic(fmt.Sprintf("replay: %T is not a Reason", r))
}

// WhyName is an unapplied reason's wire name.
func WhyName(w UnappliedWhy) string {
	switch w.(type) {
	case Unread:
		return "unread"
	case Erased:
		return "erased"
	case Uncommitted:
		return "uncommitted"
	case Misaddressed:
		return "misaddressed"
	}
	panic(fmt.Sprintf("replay: %T is not an UnappliedWhy", w))
}

// UnreadName is an unread payload's reason's wire name.
func UnreadName(w events.UnreadWhy) string {
	switch w.(type) {
	case events.UnknownKind:
		return "unknown_kind"
	case events.NewerSchema:
		return "newer_schema"
	case events.Undecodable:
		return "undecodable"
	}
	panic(fmt.Sprintf("replay: %T is not an UnreadWhy", w))
}

// countsOf is s's size and contradictions.
func countsOf(s State) StateCounts {
	var c StateCounts
	s.items.each(func(r *item) {
		if !r.creates.empty() {
			c.Items++
		}
		c.origin(r.origin())
		c.Members += r.facts.memberCount()
		c.facts(r.facts)
		r.elements.each(func(el *element) {
			o := el.origin(r.id)
			if _, uncreated := o.(Uncreated); !uncreated && el.firstCreate().in == comments {
				c.Comments++
			}
			c.origin(o)
			c.facts(el.facts)
		})
	})
	switch w := s.Workspace().(type) {
	case NoVersion:
	case ActiveVersion:
		c.Versions, c.Contending = len(w.Applied), len(w.Contending)
	}
	switch p := s.Policy().(type) {
	case Unenrolled, InitialEnrollmentMissing, InitialEnrollmentUnreadable, InitialEnrollmentRejected:
	case ActivePolicy:
		c.Policy = PolicyCounts{Active: true, Version: p.Policy.Version(), Members: len(p.Policy.Members())}
	}
	c.Policy.Proposals, c.Policy.Requests = len(s.Proposals()), len(s.Requests())
	return c
}

func (c *StateCounts) origin(o Origin) {
	switch o.(type) {
	case Created:
	case Collided:
		c.Collisions++
	case Uncreated:
		c.Uncreated++
	}
}

func (c *StateCounts) facts(f Facts) {
	for _, r := range f.registers() {
		texts := r.envelopedTexts()
		if len(texts) > 1 {
			c.TextConflicts++
		}
		switch p := r.settled().(type) {
		case Settled:
			c.Overruled += len(p.Overruled)
			if len(texts) > 0 {
				c.MixedForms++
			}
		case Unset:
		}
	}
}
