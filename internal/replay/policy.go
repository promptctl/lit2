package replay

import (
	"fmt"
	"slices"

	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/store"
)

// InitialEnrollment is the enrollment a replay is seeded with, the one that initializes
// its store: the checkout names it, never the events, since any writer
// can mint an enrollment that sorts first in total order (§3.17).
//
//sumtype:decl
type InitialEnrollment interface{ isInitialEnrollment() }

// NoInitialEnrollment is a replay whose checkout has initialized or joined no store.
type NoInitialEnrollment struct{}

// PinnedEnrollment is a replay of the store initialized by Enrollment.
type PinnedEnrollment struct{ Enrollment events.EventID }

func (NoInitialEnrollment) isInitialEnrollment() {}
func (PinnedEnrollment) isInitialEnrollment()    {}

// PolicyState is the policy the replay reached: none with no initial enrollment
// named; none while the initial enrollment is not in the store, is there and this
// release cannot read it, or is there and rejected; and after an initial enrollment
// it reads, the version whose approvals arrived last.
//
//sumtype:decl
type PolicyState interface{ isPolicyState() }

// Unenrolled is a replay seeded with NoInitialEnrollment.
type Unenrolled struct{}

// InitialEnrollmentMissing is a store initialized by Enrollment, which the store does
// not hold yet.
type InitialEnrollmentMissing struct{ Enrollment events.EventID }

// InitialEnrollmentUnreadable is a store initialized by Enrollment, which this release
// cannot read, so no policy it can evaluate by is active; a release that
// reads it does.
type InitialEnrollmentUnreadable struct{ Enrollment events.EventID }

// InitialEnrollmentRejected is a store initialized by Enrollment, which it holds and the
// replay rejected, Why: a signature that does not verify, a suite this
// release lacks, or an event that is no enrollment.
type InitialEnrollmentRejected struct {
	Enrollment events.EventID
	Why        Reason
}

// ActivePolicy is the policy active, Since the event that activated it.
type ActivePolicy struct {
	Policy events.Policy
	Since  Stamp
}

func (Unenrolled) isPolicyState()                  {}
func (InitialEnrollmentMissing) isPolicyState()    {}
func (InitialEnrollmentUnreadable) isPolicyState() {}
func (InitialEnrollmentRejected) isPolicyState()   {}
func (ActivePolicy) isPolicyState()                {}

// policyState is the policy replayed so far: the initial enrollment it was seeded
// with, the version active, every proposal with its approvals,
// every membership request, and the version each writer last cited. The
// replay walks the total order, so the version active when an event is
// evaluated is the one replayed before it (§3.20).
type policyState struct {
	// initial enrollment is the enrollment the replay was seeded with, nil for
	// NoInitialEnrollment, so the zero state is a replay of no store
	enrollment *events.EventID
	// active is the version active; nil before the initial enrollment, and on a
	// replica that cannot read it.
	active   *ActivePolicy
	pending  table[events.Digest, pendingRec, byDigest]
	requests table[events.PrincipalID, requestRec, byPrincipal]
	cited    table[store.CheckoutID, citedRec, byCheckout]
}

type pendingRec struct {
	digest    events.Digest
	propose   events.Propose
	base      events.Policy
	next      events.Policy
	need      Requirement
	approvals []events.PrincipalID
	by        Stamp
	activated bool
}

// requestRec is a principal's request, accepted once a version lists them.
type requestRec struct {
	principal events.PrincipalID
	stamp     Stamp
	added     bool
}

type citedRec struct {
	checkout store.CheckoutID
	version  events.PolicyVersion
}

func (r pendingRec) key() events.Digest      { return r.digest }
func (r requestRec) key() events.PrincipalID { return r.principal }
func (r citedRec) key() store.CheckoutID     { return r.checkout }

// The policy kinds, by the kind each payload names.
var (
	enrollKind = events.Enroll{}.Kind()
)

// version is the version active, and 1 before the enrollment: the
// version the enrollment initializes and cites.
func (p policyState) version() events.PolicyVersion {
	if p.active == nil {
		return 1
	}
	return p.active.Policy.Version()
}

// allows is why the event id with header h cannot be evaluated, from its
// header alone, or nil: an enrollment is evaluated only when it is the
// initial enrollment, verification seeds there and never walks before it, and a
// writer cites neither a version not yet active nor one older than it
// last cited.
func (p policyState) checkHeader(id events.EventID, h events.Header) Reason {
	enrolling := h.Kind() == enrollKind
	switch {
	case enrolling && (p.enrollment == nil || *p.enrollment != id):
		return NotInitialEnrollment{}
	case !enrolling && p.active == nil:
		return NoActivePolicy{}
	case h.Policy() > p.version():
		return CitesFutureVersion{Cited: h.Policy(), Active: p.version()}
	}
	if last, ok := p.cited.get(h.Attribution().Checkout); ok && h.Policy() < last.version {
		return VersionRegressed{Cited: h.Policy(), Previous: last.version}
	}
	return nil
}

// cites is p with the version h cites recorded as its writer's last.
func (p policyState) cites(h events.Header) policyState {
	w := h.Attribution().Checkout
	if last, ok := p.cited.get(w); ok && last.version >= h.Policy() {
		return p
	}
	p.cited = p.cited.set(citedRec{checkout: w, version: h.Policy()})
	return p
}

// evaluate is the policy rule's decision on act, made by st, or nil when
// it applies: a proposal needs the version active as its base, a policy
// NewPolicy accepts that differs from it, a writer granted every path its
// diff writes, and a requirement its approvers can meet; an approval, a
// proposal pending on the version active and an approver its
// requirement names; a request, a writer no version lists. An enrollment
// certifies itself.
func (s State) validatePolicyAction(st Stamp, act PolicyAct) Reason {
	p := s.policy.active
	who := st.By.Principal
	switch ch := act.(type) {
	case EnrollPolicy:
		return nil
	case RequestMembership:
		if _, listed := p.Policy.Role(who); listed {
			return InvalidPolicy{Why: "its writer is a member"}
		}
		return nil
	case ProposePolicy:
		if ch.Propose.Base != p.Policy.Digest() {
			return InvalidPolicy{Why: fmt.Sprintf("it modifies a policy other than active version %d", p.Policy.Version())}
		}
		next, err := p.Policy.Next(ch.Propose.Members, ch.Propose.Threshold)
		if err != nil {
			return InvalidPolicy{Why: err.Error()}
		}
		diff := Diff(p.Policy, next)
		if len(diff) == 0 {
			return InvalidPolicy{Why: "it changes nothing"}
		}
		for _, w := range diff {
			if r, refused := s.authorize(p.Policy, who, w).(Refused); refused {
				return Unauthorized{Intent: w, Refused: r}
			}
		}
		if q, ok := Require(p.Policy, next).(OwnerQuorum); ok && q.Need > len(q.Eligible) {
			return InvalidPolicy{Why: fmt.Sprintf("it needs %d owners' approvals and keeps %d owners to give them; strip one owner at a time", q.Need, len(q.Eligible))}
		}
		return nil
	case ApprovePolicy:
		rec, ok := s.policy.pending.get(ch.Proposal)
		if !ok {
			return UnknownProposal(ch)
		}
		if rec.propose.Base != p.Policy.Digest() {
			return InvalidPolicy{Why: fmt.Sprintf("it approves a change to version %d; active version is %d", rec.base.Version(), p.Policy.Version())}
		}
		if !s.approves(p.Policy, rec.need, who) {
			return NotAnApprover(ch)
		}
		return nil
	}
	panic(fmt.Sprintf("replay: %T is not a PolicyAct", act))
}

// approves is whether who may approve toward r under prev: an eligible or
// incoming owner for a quorum, a member prev grants every target for one
// holder.
func (s State) approves(prev events.Policy, r Requirement, who events.PrincipalID) bool {
	switch r := r.(type) {
	case OwnerQuorum:
		return slices.Contains(r.Eligible, who) || slices.Contains(r.Incoming, who)
	case OneHolder:
		return s.holdsEvery(prev, who, r.Targets)
	}
	panic(fmt.Sprintf("replay: %T is not a Requirement", r))
}

func (s State) holdsEvery(prev events.Policy, who events.PrincipalID, targets []PathWrite) bool {
	for _, w := range targets {
		if _, ok := s.authorize(prev, who, w).(Granted); !ok {
			return false
		}
	}
	return true
}

// applyPolicy is s with the evaluated policy act, made by st, replayed:
// the enrollment seeds version one; a proposal waits for its approvals;
// an approval that completes its proposal's requirement activates the next
// version, admitting each request of a member it lists; a request waits,
// replacing one its writer made before a removal.
func (s State) applyPolicy(st Stamp, act PolicyAct) State {
	p := s.policy
	switch ch := act.(type) {
	case EnrollPolicy:
		p.active = &ActivePolicy{Policy: ch.Enroll.Policy(st.By.Principal), Since: st}
	case ProposePolicy:
		d := ch.Propose.Digest()
		if _, ok := p.pending.get(d); ok {
			break
		}
		// evaluate accepted it, so it is a policy
		next, _ := p.active.Policy.Next(ch.Propose.Members, ch.Propose.Threshold)
		p.pending = p.pending.set(pendingRec{digest: d, propose: ch.Propose, base: p.active.Policy, next: next, need: Require(p.active.Policy, next), by: st})
	case ApprovePolicy:
		rec, _ := p.pending.get(ch.Proposal)
		if !slices.Contains(rec.approvals, st.By.Principal) {
			rec.approvals = append(slices.Clone(rec.approvals), st.By.Principal)
			p.pending = p.pending.set(rec)
		}
		if s.satisfied(p.active.Policy, rec.need, rec.approvals) {
			p.active = &ActivePolicy{Policy: rec.next, Since: st}
			rec.activated = true
			p.pending = p.pending.set(rec)
			for _, m := range rec.next.Members() {
				if r, ok := p.requests.get(m.Principal); ok {
					r.added = true
					p.requests = p.requests.set(r)
				}
			}
		}
	case RequestMembership:
		if r, ok := p.requests.get(st.By.Principal); !ok || r.added {
			p.requests = p.requests.set(requestRec{principal: st.By.Principal, stamp: st})
		}
	default:
		panic(fmt.Sprintf("replay: %T is not a PolicyAct", act))
	}
	s.policy = p
	return s
}

// Requirement is the approvals a change to the policy needs, of the
// version it replaces.
//
//sumtype:decl
type Requirement interface{ requirement() }

// OwnerQuorum is Need approvals among Eligible, and every Incoming owner's
// own: a change to the owner set or the threshold.
type OwnerQuorum struct {
	Eligible []events.PrincipalID
	Incoming []events.PrincipalID
	Need     int
}

// OneHolder is one approver granted every path of Targets: any other
// change.
type OneHolder struct{ Targets []PathWrite }

// Tally is approvers counted toward q: how many eligible owners are among
// them, and each incoming owner who is not.
func (q OwnerQuorum) Tally(approvers []events.PrincipalID) (int, []events.PrincipalID) {
	have := 0
	for _, o := range q.Eligible {
		if slices.Contains(approvers, o) {
			have++
		}
	}
	var missing []events.PrincipalID
	for _, o := range q.Incoming {
		if !slices.Contains(approvers, o) {
			missing = append(missing, o)
		}
	}
	return have, missing
}

func (OwnerQuorum) requirement() {}
func (OneHolder) requirement()   {}

// Diff is every path the change from prev to next writes, in principal
// order: a member added, removed or moved to another role, and the
// threshold. It is read from the two policies, never from the command that
// proposed the change (§3.17).
func Diff(prev, next events.Policy) []PathWrite {
	var out []PathWrite
	was, is := prev.MemberMap(), next.MemberMap()
	everyone := append(prev.Members(), next.Members()...)
	slices.SortFunc(everyone, func(a, b events.Membership) int { return events.ComparePrincipals(a.Principal, b.Principal) })
	everyone = slices.CompactFunc(everyone, func(a, b events.Membership) bool { return a.Principal == b.Principal })
	for _, m := range everyone {
		before, had := was[m.Principal]
		after, has := is[m.Principal]
		id := m.Principal.String()
		switch {
		case !had:
			out = append(out, PathWrite{Verb: events.Add, At: OfRoot{}, Field: []string{"members"}})
		case !has:
			out = append(out, PathWrite{Verb: events.Rm, At: OfRoot{}, Field: []string{"members", id}})
		case before != after:
			out = append(out, PathWrite{Verb: events.Set, At: OfRoot{}, Field: []string{"members", id, "role"}})
		}
	}
	if prev.Threshold() != next.Threshold() {
		out = append(out, PathWrite{Verb: events.Set, At: OfRoot{}, Field: []string{"policy", "threshold"}})
	}
	return out
}

// Require is what the change from prev to next needs: the owner quorum
// when the owner set or the threshold differs, by comparing the two
// policies; one holder of every path the diff writes otherwise. The quorum
// is prev's threshold of prev's owners, counted one fewer when the change
// removes or demotes any: the owner being removed is not in the quorum
// that removes them (§3.17), and stripping several at once lowers the
// count by that one alone. The owners the change keeps approve, or prev's
// when it keeps none, so a sole owner hands over by signing.
func Require(prev, next events.Policy) Requirement {
	was, is := prev.Owners(), next.Owners()
	if slices.Equal(was, is) && prev.Threshold() == next.Threshold() {
		return OneHolder{Targets: Diff(prev, next)}
	}
	var kept, incoming []events.PrincipalID
	for _, o := range was {
		if slices.Contains(is, o) {
			kept = append(kept, o)
		}
	}
	for _, o := range is {
		if !slices.Contains(was, o) {
			incoming = append(incoming, o)
		}
	}
	counted, eligible := len(was), kept
	if len(kept) < len(was) {
		counted--
	}
	if len(kept) == 0 {
		eligible = was
	}
	need := counted/2 + 1
	if f, ok := prev.Threshold().(events.Fixed); ok {
		need = max(1, min(int(f.N), counted))
	}
	return OwnerQuorum{Eligible: eligible, Incoming: incoming, Need: need}
}

// Satisfied is whether approvers meet r under prev.
func (s State) satisfied(prev events.Policy, r Requirement, approvers []events.PrincipalID) bool {
	switch r := r.(type) {
	case OwnerQuorum:
		have, missing := r.Tally(approvers)
		return have >= r.Need && len(missing) == 0
	case OneHolder:
		for _, a := range approvers {
			if s.holdsEvery(prev, a, r.Targets) {
				return true
			}
		}
		return false
	}
	panic(fmt.Sprintf("replay: %T is not a Requirement", r))
}

// Approves is whether who's approval counts toward the change from the
// policy active to next: what a writer asks before it approves its own
// proposal.
func (s State) Approves(next events.Policy, who events.PrincipalID) bool {
	in := s.policy.active.Policy
	return s.approves(in, Require(in, next), who)
}

// Policy is the policy active, and with none, what the replay did with
// the initial enrollment: the integrity tables record every event it did not apply.
func (s State) Policy() PolicyState {
	switch p := s.policy; {
	case p.enrollment == nil:
		return Unenrolled{}
	case p.active != nil:
		return *p.active
	}
	f := *s.policy.enrollment
	if _, unread := s.integrity.unapplied.get(f); unread {
		return InitialEnrollmentUnreadable{Enrollment: f}
	}
	if c, rejected := s.integrity.rejected.get(f); rejected {
		return InitialEnrollmentRejected{Enrollment: f, Why: c.rejected.Reason}
	}
	return InitialEnrollmentMissing{Enrollment: f}
}

// Seed is the state of a replay of no events, initialized by f.
func Seed(f InitialEnrollment) State {
	switch f := f.(type) {
	case NoInitialEnrollment:
		return State{}
	case PinnedEnrollment:
		return State{policy: policyState{enrollment: &f.Enrollment}}
	}
	panic(fmt.Sprintf("replay: %T is not a InitialEnrollment", f))
}

// Cites is the policy version a writer cites: the version active, and 1
// before the enrollment, the enrollment's own.
func (s State) Cites() events.PolicyVersion { return s.policy.version() }

// Proposal is one proposal replayed: the policy it changes and what it
// proposes, what it still needs, who approved it, and whether its base is
// no longer active.
type Proposal struct {
	Digest    events.Digest
	Base      events.Policy
	Next      events.Policy
	Need      Requirement
	Approvals []events.PrincipalID
	By        Stamp
	Stale     bool
}

// Proposals is every proposal not yet activated, in total order: those
// waiting on approvals, and those whose base another activation passed.
func (s State) Proposals() []Proposal {
	var out []Proposal
	for _, r := range s.policy.pending.sorted(func(a, b pendingRec) int { return events.Compare(a.by.Order, b.by.Order) }) {
		if !r.activated {
			out = append(out, Proposal{Digest: r.digest, Base: r.base, Next: r.next, Need: r.need,
				Approvals: slices.Clone(r.approvals), By: r.by, Stale: r.propose.Base != s.policy.active.Policy.Digest()})
		}
	}
	return out
}

// Request is a principal requesting to be a member, and its request.
type Request struct {
	Principal events.PrincipalID
	Stamp     Stamp
}

// Requests is every request no version has accepted, in total order.
func (s State) Requests() []Request {
	var out []Request
	for _, r := range s.policy.requests.sorted(func(a, b requestRec) int { return events.Compare(a.stamp.Order, b.stamp.Order) }) {
		if !r.added {
			out = append(out, Request{Principal: r.principal, Stamp: r.stamp})
		}
	}
	return out
}
