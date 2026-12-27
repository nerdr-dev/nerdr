package state_test

import (
	"encoding/json"
	"testing"

	"github.com/nerdr-dev/nerdr/internal/codereview"
	"github.com/nerdr-dev/nerdr/internal/state"
)

// TestSender: who a message is by, also for one kept by a nerdr that did
// not note it.
func TestSender(t *testing.T) {
	fix := codereview.FixPrompt(nil, 1, 2)
	for _, c := range []struct {
		name, json, want string
	}{
		{"noted", `{"text":"x","by":"agent 2 (codex)"}`, "agent 2 (codex)"},
		{"the user's, whatever it says", `{"text":"nerdr: is the name","by":"user"}`, state.ByUser},
		{"old, the user's", `{"text":"run the tests","auto":true}`, state.ByUser},
		{"old, from an agent", `{"text":"x","from":3}`, "agent 3"},
		{"old, [auto]", `{"text":"x","origin":"fix #1's failing CI"}`, state.ByNerdr},
		{"old, from a sandbox", `{"text":"x","sandboxed":true}`, "an agent"},
		{"old, a part split off", `{"text":"x","part":"p1"}`, state.BySpinoff},
		{"old, nerdr's note", `{"text":"nerdr: the repositories of this tab have changed."}`, state.ByNerdr},
		{"old, a plugin's output", `{"text":"The plugin docker-stack, which you started (run r1), printed:\n\nup","auto":true}`, "plugin docker-stack"},
		{"old, a plugin that ended", `{"text":"The plugin seed, which you started (run r1), no longer watches: it ended by itself, exit 1. Start it again only if the user wants it to go on."}`, "plugin seed"},
		{"old, a plugin refused", `{"text":"The user said no to your run of the plugin seed. Do not run it again unless they ask you to."}`, "plugin seed"},
		{"old, a plugin allowed", `{"text":"The user has now said yes to your run of the plugin seed. Run it again with the same parameters, in the same folder: they are not asked again."}`, "plugin seed"},
		{"old, a part from another machine", `{"text":"Do A.\n\n---\nThis tab was split off from the tab \"x\" by the agent there, on branch y"}`, state.BySpinoff},
		{"old, an agent started", `{"text":"Agent 2 (codex), which you started in this nerdr tab, waits for the user: it asks something"}`, state.ByNerdr},
		{"old, a repository refused", `{"text":"The user said no to adding lib to this tab. Do not ask for it again unless they ask you to."}`, state.ByNerdr},
		{"old, the user's about a plugin", `{"text":"The plugin seed is broken: fix it"}`, state.ByUser},
		{"old, a task from an agent", `{"text":"Task from agent 1 (claude) in this nerdr tab"}`, "an agent"},
	} {
		var msg state.Message
		if err := json.Unmarshal([]byte(c.json), &msg); err != nil {
			t.Fatal(err)
		}
		if got := msg.Sender(); got != c.want || msg.Mine() != (c.want == state.ByUser) {
			t.Errorf("%s: by %q, want %q", c.name, got, c.want)
		}
	}
	if got := (state.Message{Text: fix}).Sender(); got != state.ByReview {
		t.Errorf("old findings: by %q", got)
	}
}
