package command

import (
	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/replay"
)

// PolicyFacts is the policy a run's store was replayed under and what the
// replay ruled on each event the run minted `[LAW:nothing-unseen]`: InitialEnrollment
// is the initial enrollment the run's clone named when it ended, and Under is nil
// until a store is replayed, both nil then; Bootstrap is admin init's step
// and empty on every other run; and Outcomes is empty on a run that minted
// nothing.
type PolicyFacts struct {
	InitialEnrollment replay.InitialEnrollment
	Under             replay.PolicyState
	Bootstrap         string
	Outcomes          []PolicyOutcome
}

// PolicyOutcome is the replay's outcome on one minted event.
type PolicyOutcome struct {
	Event   events.EventID
	Outcome replay.Outcome
}

// PolicyOutcomes pairs each minted event with its outcome, in the order
// the replay ruled them.
func PolicyOutcomes(minted []events.Event, outcomes []replay.Outcome) []PolicyOutcome {
	out := make([]PolicyOutcome, len(minted))
	for i, e := range minted {
		out[i] = PolicyOutcome{Event: e.ID(), Outcome: outcomes[i]}
	}
	return out
}

type (
	policyLine struct {
		InitialEnrollment string              `json:"initial_enrollment"`
		Under             underLine           `json:"under"`
		Bootstrap         string              `json:"bootstrap,omitempty"`
		Outcomes          []policyOutcomeLine `json:"outcomes"`
	}
	underLine struct {
		State   string `json:"state"`
		Version uint64 `json:"version,omitempty"`
	}
	policyOutcomeLine struct {
		Event            string     `json:"event"`
		Outcome          string     `json:"outcome"`
		Under            uint64     `json:"under,omitempty"`
		Grant            string     `json:"grant,omitempty"`
		Reason           string     `json:"reason,omitempty"`
		MembershipStatus string     `json:"membership_status,omitempty"`
		Misses           []missLine `json:"misses,omitempty"`
	}
	missLine struct {
		Capability string   `json:"capability"`
		Failed     []string `json:"failed"`
	}
)

// policyBlock is the facts as the line's policy block, absent when no
// store was replayed. An unenrolled store is its own state, never version 0.
func policyBlock(p PolicyFacts) *policyLine {
	if p.Under == nil {
		return nil
	}
	l := &policyLine{InitialEnrollment: "none", Bootstrap: p.Bootstrap, Outcomes: []policyOutcomeLine{}}
	if f, hasPin := p.InitialEnrollment.(replay.PinnedEnrollment); hasPin {
		l.InitialEnrollment = f.Enrollment.String()
	}
	switch u := p.Under.(type) {
	case replay.Unenrolled:
		l.Under = underLine{State: "unenrolled"}
	case replay.InitialEnrollmentMissing:
		l.Under = underLine{State: "initial_enrollment_missing"}
	case replay.InitialEnrollmentUnreadable:
		l.Under = underLine{State: "initial_enrollment_unreadable"}
	case replay.InitialEnrollmentRejected:
		l.Under = underLine{State: "initial_enrollment_rejected"}
	case replay.ActivePolicy:
		l.Under = underLine{State: "active", Version: uint64(u.Policy.Version())}
	}
	for _, v := range p.Outcomes {
		l.Outcomes = append(l.Outcomes, policyOutcomeOf(v))
	}
	return l
}

func policyOutcomeOf(v PolicyOutcome) policyOutcomeLine {
	l := policyOutcomeLine{Event: v.Event.String()}
	switch o := v.Outcome.(type) {
	case replay.Applied:
		l.Outcome, l.Under, l.Grant = "applied", uint64(o.Under), grantName(o.Grant)
	case replay.RejectedFor:
		l.Outcome, l.Reason = "rejected", replay.ReasonName(o.Why)
		if u, ok := o.Why.(replay.Unauthorized); ok {
			l.MembershipStatus = membershipStatusName(u.Refused.As)
			for _, m := range u.Refused.Misses {
				l.Misses = append(l.Misses, missOf(m))
			}
		}
	case replay.UnappliedFor:
		l.Outcome, l.Reason = "unapplied", replay.WhyName(o.Why)
	}
	return l
}

func grantName(g replay.Grant) string {
	switch g := g.(type) {
	case replay.OwnerSurface:
		return "owner"
	case replay.ByCapability:
		return g.Capability.String()
	case replay.ByPolicyRule:
		return "policy_rule"
	}
	panic("command: a grant with no name")
}

func membershipStatusName(s replay.MembershipStatus) string {
	switch s := s.(type) {
	case replay.AsRole:
		return s.Role.String()
	case replay.NotAMember:
		return "not_a_member"
	}
	panic("command: unknown membership status")
}

func missOf(m replay.Miss) missLine {
	l := missLine{Capability: m.Capability.String(), Failed: []string{}}
	for _, f := range m.Failed {
		switch f.(type) {
		case replay.PathOutside:
			l.Failed = append(l.Failed, "path_outside")
		case replay.BindingUnmet:
			l.Failed = append(l.Failed, "binding_unmet")
		case replay.ConditionUnmet:
			l.Failed = append(l.Failed, "condition_unmet")
		}
	}
	return l
}
