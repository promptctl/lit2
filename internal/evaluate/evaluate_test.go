package evaluate

import (
	"testing"
	"time"

	"github.com/promptctl/lit2/internal/config"
	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/replay"
)

func TestAViewDerivesFromTheStateItIsOf(t *testing.T) {
	env, err := replay.NewEnv(replay.NewRegistry(replay.BuiltinKinds()...), events.NewSuites(events.Ed25519()), 1)
	if err != nil {
		t.Fatal(err)
	}
	s := replay.Replay(env, replay.NoInitialEnrollment{}, nil).State
	v := Of(s, config.Schema{}, time.Date(2026, time.November, 11, 12, 0, 0, 0, time.UTC))
	if !v.State().Equal(s) {
		t.Error("a view's state is not the state it is of")
	}
}
