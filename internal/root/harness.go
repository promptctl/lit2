package root

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/promptctl/lit2/internal/assets"
	"github.com/promptctl/lit2/internal/cli"
	"github.com/promptctl/lit2/internal/command"
	"github.com/promptctl/lit2/internal/commandname"
	"github.com/promptctl/lit2/internal/config"
	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/files"
	"github.com/promptctl/lit2/internal/git"
	"github.com/promptctl/lit2/internal/replay"
	"github.com/promptctl/lit2/internal/store"
	"github.com/promptctl/lit2/internal/verbs"
)

// Harness runs lit2 in-process: Run wired to a fixed clock, seeded entropy, a
// fixed writer, and an in-memory fake store, exposing its streams,
// command log, its work tree and its code repository kept for a test to
// read and write.
type Harness struct {
	Process  Process
	Out, Err *bytes.Buffer
	Commands *command.Memory
	Tree     *files.Memory
	Code     *git.CodeMemory
}

// Primary harness checkout and its pre-minted checkout ID.
var (
	harnessCheckout = git.Checkout{WorkTree: "/harness", GitDir: "/harness/.git", CommonDir: "/harness/.git", Format: git.SHA1}
	harnessID       = store.CheckoutID{0x7a, 0x1e, 0x0f, 0x7b, 0x11, 0x2d, 0x4c, 0x88, 0x9e, 0x01, 0x5a, 0x6b, 0x3c, 0x2f, 0x40, 0x99}
)

// Peer harness checkout sharing the primary store, and its checkout ID.
var (
	peerCheckout = git.Checkout{WorkTree: "/peer", GitDir: "/peer/.git", CommonDir: "/peer/.git", Format: git.SHA1}
	peerID       = store.CheckoutID{0xbe, 0x51, 0xde}
)

// harnessKey is the primary harness principal's key, drawn from an independent seed,
// so minting it moves no trace id either.
func harnessKey() events.Key { return keyOf([32]byte{'l', 'i', 't', '2', ' ', 'k', 'e', 'y'}) }

// peerKey is the peer harness principal's key.
func peerKey() events.Key { return keyOf([32]byte{'p', 'e', 'e', 'r'}) }

func keyOf(seed [32]byte) events.Key {
	key, err := events.NewKey(rand.NewChaCha8(seed))
	if err != nil {
		panic(fmt.Sprintf("root: ChaCha8 failed a read: %v", err))
	}
	return key
}

// harnessReader is the release version the harness reports.
func harnessReader() config.ReaderVersion {
	r, err := config.ReadReaderVersion("v0.4.0")
	if err != nil {
		panic(err)
	}
	return r
}

// NewHarness returns an initialized harness after `admin init`: minted, so its
// writer is known, with the default profile in its work tree, committed,
// and applied as version one. Its streams and command log hold nothing of
// the init.
func NewHarness() Harness {
	h := NewFreshHarness()
	h.Code.Commit(map[string][]byte{verbs.WorkspacePath(): assets.DefaultWorkspace.Bytes()})
	if status := Run(h.Process, commandname.Init().Words()); status != 0 {
		panic(fmt.Sprintf("root: harness %s exited %d: %s", commandname.Init(), status, h.Err))
	}
	h.Out.Reset()
	h.Err.Reset()
	h.Commands = &command.Memory{}
	h.Process.Commands = h.Commands
	return h
}

// NewFreshHarness returns a harness whose checkout is minted and whose store, work
// tree and code repository hold nothing: a checkout before admin init
// applies version one.
func NewFreshHarness() Harness {
	return freshHarnessOver(files.NewMemory(store.LogsDir(harnessCheckout)))
}

// freshHarnessOver is NewFreshHarness whose store's logs are logs.
func freshHarnessOver(logs files.Files) Harness {
	// the store draws from its own source, so a log it creates moves no
	// trace id the harness mints
	stored := rand.NewChaCha8([32]byte{'l', 'i', 't', '2', ' ', 's', 't', 'o', 'r', 'e'})
	ports := store.RepositoryInMemory(logs, stored)
	return harnessOver(ports, harnessCheckout, harnessID, harnessKey(), [32]byte{'l', 'i', 't', '2', ' ', 'h', 'a', 'r', 'n', 'e', 's', 's'})
}

// NewPeerHarness returns a second checkout sharing h's store under a distinct principal,
// minted and prior to `admin init`: a peer clone where every event
// written by either is visible to both, and whose work tree holds h's InitialEnrollmentFile.
func NewPeerHarness(h Harness) Harness {
	peer := harnessOver(h.Process.Stores(harnessCheckout), peerCheckout, peerID, peerKey(), [32]byte{'p', 'e', 'e', 'r', ' ', 'h', 'a', 'r', 'n', 'e', 's', 's'})
	named, err := initialEnrollmentFileIn(h.Tree)
	if err != nil {
		panic(err)
	}
	if f, hasPin := named.(replay.PinnedEnrollment); hasPin {
		durably(peer.Tree.CreateOnce(initialEnrollmentFile, f.Enrollment.FileText()))
	}
	return peer
}

// harnessOver is a minted checkout c, id and key, over the store ports hold,
// its entropy drawn from seed and its work tree and code repository empty.
func harnessOver(ports store.Ports, c git.Checkout, id store.CheckoutID, key events.Key, seed [32]byte) Harness {
	out, errOut, commands := &bytes.Buffer{}, &bytes.Buffer{}, &command.Memory{}
	entropy := rand.NewChaCha8(seed)
	tree, code := files.NewMemory(litDir(c)), &git.CodeMemory{}
	// pre-populate identity files with id and key so init
	// finds them there
	shared, private, pins := files.NewMemory(command.DirOf(command.PrincipalFile{}, c)), files.NewMemory(command.DirOf(command.IDFile{}, c)), files.NewMemory(pinDir(c))
	durably(private.CreateOnce(command.NameOf(command.IDFile{}), id.FileText()))
	durably(shared.CreateOnce(command.NameOf(command.PrincipalFile{}), key.FileText()))
	return Harness{
		Process: Process{
			Clock:         &command.FixedClock{At: time.Date(2026, time.November, 11, 12, 0, 0, 0, time.UTC)},
			Entropy:       entropy,
			LitAgent:      command.Unset{},
			Locate:        func() command.Located { return command.AtCheckout{Checkout: c} },
			Stores:        storesOf(c, ports),
			WorkTree:      func(git.Checkout) files.Files { return tree },
			Code:          func(git.Checkout) git.Code { return code },
			Git:           func() []git.Spawn { return []git.Spawn{} },
			Replay:        replayEnv(2),
			Reader:        harnessReader(),
			Commands:      commands,
			IdentityFiles: func(git.Checkout) (files.Files, files.Files) { return shared, private },
			Pin:           func(git.Checkout) files.Files { return pins },
			In:            strings.NewReader(""),
			Out:           out,
			Err:           errOut,
		},
		Out:      out,
		Err:      errOut,
		Commands: commands,
		Tree:     tree,
		Code:     code,
	}
}

// storesOf is the store ports of c's clone, as Main's are of each
// checkout's, so a run that asks for another checkout's store fails as a
// wrong path through Main's would read the wrong clone.
func storesOf(c git.Checkout, ports store.Ports) func(git.Checkout) store.Ports {
	return func(at git.Checkout) store.Ports {
		if at != c {
			panic(fmt.Sprintf("root: harness holds the store of %s, not %s", c.CommonDir, at.CommonDir))
		}
		return ports
	}
}

// Forge is a modified client's write: verb on ops compiled and minted as
// lit2 mints them and appended bypassing local replay validation, producing an
// event a test hands every replica for the replay to refuse
// `[LAW:single-enforcer]`. It is invoked as every run is, through the one
// composition, and its event is kept by no log.
func (h Harness) Forge(verb verbs.Verb, ops ...verbs.Operand) error {
	var forged error
	forge := func(r body) cli.Outcome {
		return r.verb(func(v activeWorkspace) cli.Outcome {
			c := verbs.Compile(v.world(v.replayed.State), verb, ops, func() (string, error) { return "", nil })
			if no, refused := c.Refusal(); refused {
				forged = no.Err()
				return cli.Done{}
			}
			m, err := v.mint(c.Drafts, v.ref)
			if err == nil {
				err = v.append(m)
			}
			forged = err
			return cli.Done{}
		})
	}
	ended := invoke(h.Process, func() (cli.Summary, func(body) cli.Outcome) {
		// [LAW:one-source-of-truth] exception: a summary no row parsed, since
		// a forged write is no command line; its name is the reserved one no
		// row may take, so it is never read as a person's command.
		return cli.Summary{Name: commandname.Forged()}, forge
	})
	// what the forge did stands whatever came after it: a write that landed,
	// or a refusal, is returned alongside any subsequent run failure
	switch e := ended.(type) {
	case command.Recorded:
		if f, isFailed := e.Event.Outcome().(cli.Failed); isFailed {
			return errors.Join(f.Failure, forged)
		}
		return forged
	case command.Unrecorded:
		return errors.Join(e.Cause, forged)
	}
	panic("root: an Ended that is neither Recorded nor Unrecorded")
}

// Store opens and returns the harness store for direct test reads and appends.
// identity files hold, for a test to append to or read directly.
func (h Harness) Store() *store.Store { return h.writer().store }

// Principal returns the principal ID stored in the harness identity files.
func (h Harness) Principal() events.PrincipalID { return h.writer().id.Key.Principal() }

// writer opens the harness writer and store from its current checkout location,
// its place now, so a test that changed the place gets the store a run
// would open there.
func (h Harness) writer() writer {
	switch o := command.OpeningAt(placeOf(h.Process)).(type) {
	case command.Opens:
		return h.Process.writerOf(o)
	case command.NoStore:
		panic(fmt.Sprintf("root: harness place opens no store: %v", o.Why))
	}
	panic("root: an Opening that is neither Opens nor NoStore")
}

// durably panics unless p placed its file durably: harness setup uses
// in-memory fakes whose writes always succeed durably.
func durably(p files.Placing) {
	if _, ok := p.(files.Placed); !ok {
		panic(fmt.Sprintf("root: harness setup create is %#v; want Placed", p))
	}
}
