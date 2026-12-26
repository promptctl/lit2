package root

import (
	"errors"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/promptctl/lit2/internal/address"
	"github.com/promptctl/lit2/internal/assets"
	"github.com/promptctl/lit2/internal/command"
	"github.com/promptctl/lit2/internal/config"
	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/files"
	"github.com/promptctl/lit2/internal/files/filestest"
	"github.com/promptctl/lit2/internal/git"
	"github.com/promptctl/lit2/internal/replay"
	"github.com/promptctl/lit2/internal/store/storetest"
	"github.com/promptctl/lit2/internal/verbs"
)

// freshSession is a session in a minted checkout before admin init.
func freshSession(t *testing.T) session {
	h := NewFreshHarness()
	return session{t: t, h: &h}
}

// enrolledOnly is a session whose store holds the h's enrollment, its
// initial enrollment, and no version: a store initialized by a release that applied none.
func enrolledOnly(t *testing.T) session {
	s := freshSession(t)
	m := must(events.Mint(events.Context{Writer: harnessID, Agent: events.Unlabeled{}, ConfigRef: blob(noPlan), Policy: 1, Now: s.h.Process.Clock.Now()},
		events.NewDrafts(events.Action{Target: events.Root{}, Payload: events.Enroll{Owner: verbs.Owner, Roles: verbs.DefaultRoles()}}), harnessKey().Signer(), rand.NewChaCha8([32]byte{9})))
	storetest.AppendAll(s.t, s.h.Store(), m.Batch)
	s.pins(m.Events[0].ID())
	return s
}

// pins names e the initial enrollment of the session's clone.
func (s session) pins(e events.EventID) {
	s.t.Helper()
	w := writes{stored: &command.StoreFacts{}}
	if _, err := pin(w, s.h.Process.onceFiles(harnessCheckout).pin, e); err != nil || len(unsyncedOf(*w.stored)) != 0 {
		s.t.Fatalf("pinning %s: %v, unsynced %v", e, err, unsyncedOf(*w.stored))
	}
}

// file makes b the work tree's .lit/workspace.toml, or no file when b is
// nil.
func (s session) file(b []byte) {
	s.t.Helper()
	tree := filestest.Memory()
	if b != nil {
		filestest.Create(s.t, tree, verbs.WorkspaceFile(), b)
	}
	s.h.Process.WorkTree = func(git.Checkout) files.Files { return tree }
}

// commit commits b as the file in HEAD.
func (s session) commit(b []byte) {
	s.h.Code.Commit(map[string][]byte{verbs.WorkspacePath(): b})
}

func blob(b []byte) git.ObjectID { return git.HashBlob(git.SHA1, b) }

// profile is a workspace of stories under features, its columns given.
func profile(columns string) []byte {
	return []byte("prefix = \"lit\"\nclaim_ttl = \"6h\"\n[levels.1]\nname = \"story\"\n[levels.2]\nname = \"feature\"\ndefault_parent = \"unfiled\"\n" + columns)
}

var (
	withPlan = profile("[columns.backlog]\ninitial = true\nnext = [\"plan\"]\n[columns.plan]\nnext = [\"done\"]\n[columns.done]\nterminal = true\n")
	noPlan   = profile("[columns.backlog]\ninitial = true\nnext = [\"done\"]\n[columns.done]\nterminal = true\n")
	aliased  = profile("[columns.backlog]\ninitial = true\nnext = [\"done\"]\n[columns.done]\nterminal = true\naliases = [\"plan\"]\n")
)

// TestConfigBlockRecordsActiveVersion: a verb's event names the
// version it ran under by the blob id git gives its bytes.
func TestConfigBlockRecordsActiveVersion(t *testing.T) {
	r := newSession(t).lit("get", "/")
	if want := blob(assets.DefaultWorkspace.Bytes()).String(); r.event.Config == nil || r.event.Config.Ref != want {
		t.Errorf("the config block is %+v; want the ref %s", r.event.Config, want)
	}
}

// TestWithNoEnrollmentEveryVerbIsRefusedNamingAdminInit: no active policy defines
// who may write an uninitialized store, so only admin init reads it.
func TestWithNoEnrollmentEveryVerbIsRefusedNamingAdminInit(t *testing.T) {
	s := freshSession(t)
	for _, args := range [][]string{{}, {"get", "/"}, {"add", "unfiled/children", "{title: a}"}, {"config", "commit"}, {"config", "status"}} {
		r := s.lit(args...)
		var none unenrolled
		if r.status != 78 || !errors.As(failure(t, r.event), &none) || !strings.Contains(r.err, "lit2 admin init") || appends(r.event) != 0 {
			t.Errorf("lit2 %q with no enrollment: status %d, stderr %q; want refused as the environment's, naming admin init", args, r.status, r.err)
		}
	}
	if help := s.ok("--help"); strings.Contains(help, "fields of ") || !strings.Contains(help, "fields: ") || !strings.Contains(help, "lit2 admin init") {
		t.Errorf("help with no enrollment:\n%s", help)
	}
}

// TestWithNoVersionEveryVerbIsRefusedNamingConfigCommit: nothing stands
// in for a version not applied; help msg why it has no fields.
func TestWithNoVersionEveryVerbIsRefusedNamingConfigCommit(t *testing.T) {
	s := enrolledOnly(t)
	for _, args := range [][]string{{}, {"get", "/"}, {"add", "unfiled/children", "{title: a}"}} {
		r := s.lit(args...)
		if r.status != 78 || !errors.Is(failure(t, r.event), errNoActiveVersion) || !strings.Contains(r.err, "lit2 config commit") || r.event.Config != nil {
			t.Errorf("lit2 %q with no version: status %d, stderr %q, config %+v; want refused as the environment's, naming config commit", args, r.status, r.err, r.event.Config)
		}
	}
	if help := s.ok("--help"); strings.Contains(help, "fields of ") || !strings.Contains(help, "fields: ") || !strings.Contains(help, "lit2 config commit") {
		t.Errorf("help with no version:\n%s", help)
	}
}

// TestInitAppliesTheDefaultAsVersionOne: with no file, init writes the
// default profile into the work tree and applies it; a second init, the
// store holding events, mints only identity.
func TestInitAppliesTheDefaultAsVersionOne(t *testing.T) {
	s := freshSession(t)
	def := assets.DefaultWorkspace.Bytes()
	r := s.lit("admin", "init")
	enrolled := "enrolled: policy v1, owner " + harnessKey().Principal().String() + "\n"
	if r.status != 0 || !strings.Contains(r.out, enrolled+"workspace "+blob(def).String()+" applied as version one\n") || appends(r.event) != 1 {
		t.Fatalf("admin init: status %d, out %q, %d appends; want the enrollment and version one in one frame", r.status, r.out, appends(r.event))
	}
	if got := must(read(s.h.Tree, verbs.WorkspaceFile(), func(b []byte) ([]byte, error) { return b, nil })); string(got) != string(def) {
		t.Errorf("init wrote %q; want the default profile", got)
	}
	if got := s.ok("get", "/workspace"); !strings.Contains(got, blob(def).String()[:7]+" active · .lit/workspace.toml matches") {
		t.Errorf("the board output = %q", got)
	}
	if p := r.event.Policy; p.Bootstrap != "enroll" || len(p.Outcomes) != 2 {
		t.Errorf("init's policy block is %+v; want it enrolling, both events evaluated", p)
	}
	if u, ok := r.event.Policy.Under.(replay.ActivePolicy); !ok || u.Policy.Version() != 1 {
		t.Errorf("init's policy block records that it ended under %#v; want the version one it initialized", r.event.Policy.Under)
	}
	for i, v := range r.event.Policy.Outcomes {
		if _, ok := v.Outcome.(replay.Applied); !ok {
			t.Errorf("init's event %d is %+v; want applied", i, v.Outcome)
		}
	}
	if again := s.lit("admin", "init"); again.status != 0 || appends(again.event) != 0 || strings.Contains(again.out, "applied") || strings.Contains(again.out, "enrolled") {
		t.Errorf("a second init: status %d, out %q, %d appends; want identity only", again.status, again.out, appends(again.event))
	}
}

// TestInitAppliesTheFileThereOrRefusesIt: a file in the work tree is
// version one, and one that does not parse applies nothing.
func TestInitAppliesTheFileThereOrRefusesIt(t *testing.T) {
	s := freshSession(t)
	s.file(noPlan)
	if out := s.ok("admin", "init"); !strings.Contains(out, "workspace "+blob(noPlan).String()+" applied") {
		t.Errorf("init with an existing file printed %q", out)
	}
	bad := freshSession(t)
	bad.file([]byte("prefix = \n"))
	r := bad.lit("admin", "init")
	var refused verbs.VersionRefused
	if r.status != 1 || !errors.As(failure(t, r.event), &refused) || appends(r.event) != 0 {
		t.Errorf("init over a file that does not parse: status %d, stderr %q, %d appends; want refused, nothing applied", r.status, r.err, appends(r.event))
	}
	if r := bad.lit("get", "/"); !errors.As(failure(t, r.event), new(unenrolled)) {
		t.Errorf("after a refused init get / is %q; want no enrollment, the initial enrollment written whole or not at all", r.err)
	}
}

// TestConfigCommitAppliesOnlyWhatHEADHolds: absent, untracked, not a file
// and changed since HEAD are each refused naming the step; HEAD's file
// applies once.
func TestConfigCommitAppliesOnlyWhatHEADHolds(t *testing.T) {
	s := freshSession(t)
	s.ok("admin", "init")
	next := append(assets.DefaultWorkspace.Bytes(), "# the next version\n"...)
	s.file(nil)
	if r := s.refused("workspace", "config", "commit"); !errors.Is(failure(t, r.event), errNothingToApply) || !strings.Contains(r.err, "there is no .lit/workspace.toml") {
		t.Errorf("no file: %q", r.err)
	}
	s.file(next)
	if r := s.refused("workspace", "config", "commit"); !errors.Is(failure(t, r.event), errNotInHead) || !strings.Contains(r.err, "git add .lit/workspace.toml") {
		t.Errorf("a file HEAD does not hold: %q", r.err)
	}
	code := s.h.Code
	s.h.Process.Code = func(git.Checkout) git.Code { return symlinked{Code: code} }
	if r := s.refused("workspace", "config", "commit"); !errors.Is(failure(t, r.event), errNotAFileInHead) || !strings.Contains(r.err, "HEAD holds .lit/workspace.toml as mode 120000") {
		t.Errorf("a path HEAD holds as a symlink: %q", r.err)
	}
	s.h.Process.Code = func(git.Checkout) git.Code { return code }
	s.commit(next)
	s.file(append(next, "# edited\n"...))
	if r := s.refused("workspace", "config", "commit"); !errors.Is(failure(t, r.event), errDiffersFromHead) || !strings.Contains(r.err, "git commit .lit/workspace.toml") {
		t.Errorf("a file changed since HEAD: %q", r.err)
	}
	s.file(next)
	if r := s.lit("config", "commit"); r.status != 0 || r.out != "applied "+blob(next).String()+"\n" || appends(r.event) != 1 {
		t.Fatalf("config commit: status %d, out %q, stderr %q", r.status, r.out, r.err)
	}
	if r := s.lit("get", "/"); r.event.Config.Ref != blob(next).String() {
		t.Errorf("after the commit a verb runs under %s; want %s", r.event.Config.Ref, blob(next))
	}
	if r := s.lit("config", "commit"); r.out != blob(next).String()+" is already active\n" || appends(r.event) != 0 {
		t.Errorf("committing the version active: %q, %d appends; want nothing written", r.out, appends(r.event))
	}
}

// TestAVersionThatStrandsTicketsIsRefusedWithTheAliasLine: a column still
// holding a story that the next version does not read is refused, printing
// the aliases line; with it, the version applies.
func TestAVersionThatStrandsTicketsIsRefusedWithTheAliasLine(t *testing.T) {
	s := freshSession(t)
	s.file(withPlan)
	s.ok("admin", "init")
	feature := filed(t, s.ok("add", "unfiled/children", "{title: f}"))
	story := filed(t, s.ok("add", feature+"/children", "{title: s}"))
	s.ok("set", story+"/status", "plan")
	s.file(noPlan)
	s.commit(noPlan)
	if r := s.refused("workspace", "config", "commit"); !errors.As(failure(t, r.event), new(verbs.VersionRefused)) || !strings.Contains(r.err, `aliases = ["plan"]`) {
		t.Errorf("a version stranding plan: %q; want the aliases line", r.err)
	}
	s.file(aliased)
	s.commit(aliased)
	if out := s.ok("config", "commit"); out != "applied "+blob(aliased).String()+"\n" {
		t.Errorf("the aliased version: %q", out)
	}
}

// TestConfigStatusReportsDriftAndBranchHistory: the board's line, and
// whether the version active was ever HEAD's file.
func TestConfigStatusReportsDriftAndBranchHistory(t *testing.T) {
	s := newSession(t)
	def := blob(assets.DefaultWorkspace.Bytes()).String()
	if got := s.ok("config", "status"); got != def[:7]+" active · .lit/workspace.toml matches\nin HEAD's history: yes\n" {
		t.Errorf("status of the harness:\n%s", got)
	}
	drafted := []byte("# a draft\n")
	s.file(drafted)
	if got := s.ok("config", "status"); !strings.Contains(got, "differs ("+blob(drafted).String()[:7]+")") {
		t.Errorf("status with a drafted file:\n%s", got)
	}
	other := freshSession(t)
	other.ok("admin", "init")
	if got := other.ok("config", "status"); !strings.Contains(got, "in HEAD's history: no") {
		t.Errorf("status of a version never committed:\n%s", got)
	}
	if got := enrolledOnly(t).ok("config", "status"); got != "no active workspace version: run lit2 config commit to apply one\n" {
		t.Errorf("status with no version: %q", got)
	}
}

// TestASecondReplicaRunsTheModelFromTheEventsAlone: a checkout holding
// the same events and no file runs the version they put active.
func TestASecondReplicaRunsTheModelFromTheEventsAlone(t *testing.T) {
	s := freshSession(t)
	s.file(noPlan)
	s.ok("admin", "init")
	feature := filed(t, s.ok("add", "unfiled/children", "{title: f}"))
	other := NewFreshHarness()
	other.Process.Stores = s.h.Process.Stores
	replica := session{t: t, h: &other}
	replica.pins(must(initialEnrollmentFileIn(s.h.Process.WorkTree(git.Checkout{}))).(replay.PinnedEnrollment).Enrollment)
	if got, want := replica.ok("get", feature), s.ok("get", feature); got != want {
		t.Errorf("the replica reads %s as\n%s\nwant\n%s", feature, got, want)
	}
	// the default's third level's default_parent, which this version does not declare
	replica.ok("get", "unfiled") // the control: a default_parent this version declares
	var syntax address.Syntax
	if r := replica.refused("syntax", "get", "unassigned"); !errors.As(failure(t, r.event), &syntax) || syntax.Text != "unassigned" {
		t.Errorf("the replica reads a default_parent only the default declares as %v; want unassigned rejected as syntax", failure(t, r.event))
	}
	if got := replica.ok("get", "/workspace"); !strings.Contains(got, blob(noPlan).String()[:7]+" active · .lit/workspace.toml is absent") {
		t.Errorf("the replica's board output = %q", got)
	}
}

// TestAnIDUnderAFormerPrefixStillResolves: an id typed under a prefix any
// applied version declared resolves after the prefix changes, and one no
// version declared is another project's (§3.2).
func TestAnIDUnderAFormerPrefixStillResolves(t *testing.T) {
	s := freshSession(t)
	s.file(noPlan)
	s.ok("admin", "init")
	feature := filed(t, s.ok("add", "unfiled/children", "{title: f}"))
	renamed := []byte(strings.Replace(string(noPlan), `prefix = "lit"`, `prefix = "zzz"`, 1))
	s.file(renamed)
	s.commit(renamed)
	s.ok("config", "commit")
	seg := strings.TrimPrefix(feature, "lit-")
	for _, typed := range []string{feature, "zzz-" + seg, seg} {
		if got := s.ok("get", typed+"/title"); got != "f\n" {
			t.Errorf("get %s/title = %q; want f", typed, got)
		}
	}
	if got := s.ok("get", "unfiled/children"); !strings.Contains(got, "zzz-"+seg) {
		t.Errorf("the feature renders as %q; want it under zzz", got)
	}
	if r := s.lit("get", "qqq-"+seg+"/title"); r.status == 0 || !errors.Is(failure(t, r.event), events.ErrForeignPrefix) {
		t.Errorf("an id under a prefix no version declared: status %d, %q", r.status, r.err)
	}
}

// TestInitAppliesVersionOneToAStoreWithEventsAndNoVersion: a store whose
// events predate any apply runs nothing until init applies version one.
func TestInitAppliesVersionOneToAStoreWithEventsAndNoVersion(t *testing.T) {
	s := freshSession(t)
	three(t, *s.h, 1)
	def := assets.DefaultWorkspace.Bytes()
	if r := s.lit("admin", "init"); r.status != 0 || !strings.Contains(r.out, "workspace "+blob(def).String()+" applied as version one\n") || appends(r.event) != 1 {
		t.Fatalf("admin init over events and no version: status %d, out %q, stderr %q", r.status, r.out, r.err)
	}
	if r := s.lit("get", "/"); r.status != 0 {
		t.Errorf("after init get / is %d, %q; want it run under version one", r.status, r.err)
	}
}

// TestConfigCommitRecordsTheVersionItRanUnder: the run that applies a
// later version names the one active when it wrote.
func TestConfigCommitRecordsTheVersionItRanUnder(t *testing.T) {
	s := newSession(t)
	next := append(assets.DefaultWorkspace.Bytes(), "# the next version\n"...)
	s.file(next)
	s.commit(next)
	if r := s.lit("config", "commit"); r.status != 0 || r.event.Config == nil || r.event.Config.Ref != blob(assets.DefaultWorkspace.Bytes()).String() {
		t.Errorf("config commit: status %d, config %+v; want the default's ref", r.status, r.event.Config)
	}
}

// TestUnreadableActiveVersionRefusesConfigCommit: the
// environment's, naming the release, never a lit2 bug.
func TestUnreadableActiveVersionRefusesConfigCommit(t *testing.T) {
	s := freshSession(t)
	s.file(append([]byte("min-reader-version = \"0.4.0\"\n"), noPlan...))
	s.ok("admin", "init")
	older, err := config.ReadReaderVersion("v0.3.0")
	if err != nil {
		t.Fatal(err)
	}
	s.h.Process.Reader = older
	s.file(noPlan)
	s.commit(noPlan)
	if r := s.lit("config", "commit"); r.status != 78 || !errors.As(failure(t, r.event), new(verbs.Unreadable)) || !strings.Contains(r.err, "does not read under this release") || appends(r.event) != 0 {
		t.Errorf("config commit under an unreadable version: status %d, stderr %q, %d appends", r.status, r.err, appends(r.event))
	}
}

// symlinked is a code repository whose HEAD holds every path as a symlink.
type symlinked struct{ git.Code }

func (symlinked) AtHead(string) (git.HeadBlob, error) { return git.NotAFile{Mode: "120000"}, nil }

// unreadableHistory is a code repository whose history does not read.
type unreadableHistory struct{ git.Code }

func (unreadableHistory) EverAt(string, git.ObjectID) (bool, error) {
	return false, errHistoryGone
}

var errHistoryGone = errors.New("the history is gone")

// TestConfigStatusPrintsWorkspaceBeforeHistoryFailure: only the history
// half is refused.
func TestConfigStatusPrintsWorkspaceBeforeHistoryFailure(t *testing.T) {
	s := newSession(t)
	code := s.h.Code
	s.h.Process.Code = func(git.Checkout) git.Code { return unreadableHistory{Code: code} }
	r := s.lit("config", "status")
	def := blob(assets.DefaultWorkspace.Bytes()).String()
	if r.status != 78 || !errors.Is(failure(t, r.event), errHistoryGone) || r.out != def[:7]+" active · .lit/workspace.toml matches\n" {
		t.Errorf("config status with no history: status %d, out %q, stderr %q", r.status, r.out, r.err)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// TestConfigCommitByAContributorIsRefusedNamingSetWorkspace: applying a
// version writes the root, which only an owner may; the refusal msg so
// and nothing is written.
func TestConfigCommitByAContributorIsRefusedNamingSetWorkspace(t *testing.T) {
	s := newSession(t)
	beside := NewPeerHarness(*s.h)
	joiner := session{t: t, h: &beside}
	joiner.ok("admin", "init")
	s.ok("add", "/members", "{principal: \""+peerKey().Principal().String()+"\", role: contributor}")
	next := append(assets.DefaultWorkspace.Bytes(), "# the next version\n"...)
	joiner.file(next)
	joiner.commit(next)
	r := joiner.lit("config", "commit")
	var rejected verbs.RejectedEvent
	if !errors.As(failure(t, r.event), &rejected) || !isUnauthorized(rejected.Why) || reasonOf(r.event) != "unauthorized" {
		t.Errorf("a contributor's config commit failed %v; want the replay to reject its write as unauthorized", failure(t, r.event))
	}
	if r.status == 0 || !strings.Contains(r.err, "set /workspace refused: role contributor") || appends(r.event) != 0 {
		t.Errorf("a contributor's config commit: status %d, stderr %q, %d appends; want refused naming set /workspace", r.status, r.err, appends(r.event))
	}
	if v := r.event.Policy.Outcomes; len(v) != 1 {
		t.Errorf("the refused commit's outcomes are %+v; want its one event", v)
	}
}

func isUnauthorized(why replay.Reason) bool {
	_, unauthorized := why.(replay.Unauthorized)
	return unauthorized
}
