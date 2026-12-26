package verbs

import (
	"fmt"

	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/replay"
)

// Owner is the role that initializes a store and holds every path.
var Owner = events.MustName("owner")

// DefaultRoles is the default profile's roles below owner, spelled as path
// globs (access-control/design.md, Roles): observer writes nothing;
// contributor files work, moves any ticket, comments, and edits and
// removes what it created, removing only a leaf of its items; editor writes and removes every path of every item. A
// column condition the replay cannot evaluate from its own facts is no
// capability's, so contributor's status moves are bound all, and a move
// carries the fields its column's entry needs, so moving any ticket
// covers closing it.
func DefaultRoles() map[events.Name][]events.Capability {
	contributor := capabilities("add */children", "add own/*", "set own/*", "set */status", "add */comments",
		"rm own/*/*", "rm own/* (level=1)")
	return map[events.Name][]events.Capability{
		events.MustName("observer"):    nil,
		events.MustName("contributor"): contributor,
		events.MustName("editor"):      append(capabilities("set */*", "add */*", "rm */*"), contributor...),
	}
}

func capabilities(texts ...string) []events.Capability {
	cs := make([]events.Capability, len(texts))
	for i, t := range texts {
		cs[i] = events.MustCapability(t)
	}
	return cs
}

// InitStep is what admin init does with this checkout's principal, by the
// policy the store's replay holds.
//
//sumtype:decl
type InitStep interface{ initStep() }

// InitializeStore is a store no enrollment baseState: this principal enrolls it, its
// one owner.
type InitializeStore struct{ Enroll events.Enroll }

// Listed is a principal the policy active lists, in Role.
type Listed struct{ Role events.Name }

// RequestMembership indicates a principal not in the policy that has not yet
// requested membership.
type RequestMembership struct{}

// MembershipRequested indicates a principal with a pending membership request.
type MembershipRequested struct{}

// PolicyUnavailable is a store whose initial enrollment the clone names and the replay put no
// policy active, with Policy recording the reason: init can neither join it nor
// found another.
type PolicyUnavailable struct{ Policy replay.PolicyState }

func (InitializeStore) initStep()     {}
func (Listed) initStep()              {}
func (RequestMembership) initStep()   {}
func (MembershipRequested) initStep() {}
func (PolicyUnavailable) initStep()   {}

// Bootstrap is admin init's step for me over st, the local replay: a store
// whose checkout names its initial enrollment joins it, and only one that names none
// is baseState.
func Bootstrap(st replay.State, me events.PrincipalID) InitStep {
	switch p := st.Policy().(type) {
	case replay.Unenrolled:
		return InitializeStore{Enroll: events.Enroll{Owner: Owner, Roles: DefaultRoles()}}
	case replay.InitialEnrollmentMissing, replay.InitialEnrollmentUnreadable, replay.InitialEnrollmentRejected:
		return PolicyUnavailable{Policy: p}
	case replay.ActivePolicy:
		if role, ok := p.Policy.Role(me); ok {
			return Listed{Role: role}
		}
		for _, r := range st.Requests() {
			if r.Principal == me {
				return MembershipRequested{}
			}
		}
		return RequestMembership{}
	}
	panic(fmt.Sprintf("verbs: %T is not a PolicyState", st.Policy()))
}
