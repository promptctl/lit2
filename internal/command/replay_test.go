package command

import (
	"testing"

	"github.com/promptctl/lit2/internal/commandname"
	"github.com/promptctl/lit2/internal/events"
	"github.com/promptctl/lit2/internal/replay"
)

func replayBlockOf(t *testing.T, f replay.ReplayFacts) map[string]any {
	t.Helper()
	m := decode(t, Event{Invocation: inv, Command: summary(commandname.Get()), Place: here, Store: StoreFacts{Replays: []replay.ReplayFacts{f}}, Ending: Succeeded{}})
	list, _ := m["replay"].([]any)
	if len(list) != 1 {
		t.Fatalf("the line's replay block is %v; want one replay", m["replay"])
	}
	return list[0].(map[string]any)
}

var nothing = func() replay.Env {
	env, err := replay.NewEnv(replay.NewRegistry(replay.BuiltinKinds()...), events.NewSuites(events.Ed25519()), 1)
	if err != nil {
		panic(err)
	}
	return env
}()

func TestReplayOfNothingHasEveryCountZeroAndPresent(t *testing.T) {
	block := replayBlockOf(t, replay.Replay(nothing, replay.NoInitialEnrollment{}, nil).Facts)
	for _, k := range []string{"records", "torn", "duplicates", "checked", "applied"} {
		if block[k] != 0.0 {
			t.Errorf("a replay of nothing has %s %v; want 0, present", k, block[k])
		}
	}
	zeros := map[string][]string{
		"decoded":    {"readable", "erased", "uncommitted", "malformed"},
		"signatures": {"valid", "invalid", "unknown_suite"},
		"counts":     {"items", "comments", "members", "text_conflicts", "overruled", "mixed_forms", "collisions", "uncreated", "versions", "contending"},
		"rejected":   {"bad_signature", "unknown_suite"},
		"unapplied":  {"unread", "erased", "uncommitted", "misaddressed"},
	}
	for obj, keys := range zeros {
		m, ok := block[obj].(map[string]any)
		if !ok {
			t.Errorf("the replay block has no %s: %v", obj, block)
			continue
		}
		for _, k := range keys {
			if m[k] != 0.0 {
				t.Errorf("a replay of nothing has %s.%s %v; want 0, present", obj, k, m[k])
			}
		}
	}
	// unread is keyed by kind and reason, an open set: none read is an
	// empty object, present
	if unread, ok := block["decoded"].(map[string]any)["unread"].(map[string]any); !ok || len(unread) != 0 {
		t.Errorf("a replay of nothing has decoded.unread %v; want {}", block["decoded"])
	}
}

func TestEventWithoutReplayHasNoReplayBlock(t *testing.T) {
	if m := decode(t, Event{Invocation: inv, Command: summary(commandname.Help()), Place: here, Ending: Succeeded{}}); m["replay"] != nil {
		t.Errorf("an event that never reached step 3 carries %v", m["replay"])
	}
}
