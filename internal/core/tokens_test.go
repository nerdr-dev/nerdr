package core

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/state"
	"github.com/nerdr-dev/nerdr/internal/usage"
)

func TestSumTokens(t *testing.T) {
	cl, cx, g := agents.Claude, agents.Codex, agents.Gemini
	for _, c := range []struct {
		name    string
		kinds   []agents.Kind
		tokens  []agents.Tokens
		counted []bool
		want    TabTokens
	}{
		{"all known", []agents.Kind{cx, cl}, []agents.Tokens{{Input: 1, Output: 2}, {Input: 10, CacheRead: 5}}, []bool{true, true},
			TabTokens{Tokens: agents.Tokens{Input: 11, CacheRead: 5, Output: 2}, Known: 2, Kinds: []agents.Kind{cl, cx}}},
		{"some unknown", []agents.Kind{cl, g}, []agents.Tokens{{Output: 3}, {}}, []bool{true, false},
			TabTokens{Tokens: agents.Tokens{Output: 3}, Known: 1, Unknown: 1, Kinds: []agents.Kind{cl}}},
		{"all unknown", []agents.Kind{g, g}, []agents.Tokens{{}, {}}, []bool{false, false}, TabTokens{Unknown: 2}},
		{"none", nil, nil, nil, TabTokens{}},
	} {
		if got := sumTokens(c.kinds, c.tokens, c.counted); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// claudeLog writes a claude log for conversation id with out output
// tokens.
func claudeLog(t *testing.T, home, id string, out int) {
	t.Helper()
	path := filepath.Join(home, "projects", "-w", id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"assistant","requestId":"r","message":{"id":"m","usage":{"output_tokens":` + strconv.Itoa(out) + `}}}` + "\n"
	if err := os.WriteFile(path, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
}

// lookNow runs the look at the tabs' tokens, as the tick would.
func lookNow(t *testing.T, m *Core) {
	t.Helper()
	m.tokensAt = time.Time{}
	cmd := m.lookAtTokens(time.Now())
	if cmd == nil {
		t.Fatal("no look at the tokens")
	}
	m.onTokens(cmd().(tokensMsg))
}

func TestTabTokensCountAllAgentsClosedOnesToo(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", home)
	const (
		own      = "c0000000-0000-4000-8000-000000000001"
		beside   = "c0000000-0000-4000-8000-000000000002"
		reviewer = "c0000000-0000-4000-8000-000000000003"
	)
	claudeLog(t, home, own, 1)
	claudeLog(t, home, beside, 2)
	claudeLog(t, home, reviewer, 4)

	tb := &Tab{AgentState: Agent{Tab: state.Tab{ID: "a", Agent: agents.Claude, SessionID: own}}}
	b := &Tab{AgentState: Agent{Tab: state.Tab{ID: "b", Agent: agents.Claude, SessionID: beside}}, PartOf: tb}
	r := &Tab{AgentState: Agent{Tab: state.Tab{ID: "r", Agent: agents.Claude, SessionID: reviewer}}, ReviewOf: tb}
	// One that keeps no token counts, given work.
	g := &Tab{AgentState: Agent{Tab: state.Tab{ID: "g", Agent: agents.Gemini, Last: "fix it"}}, PartOf: tb}
	// One just started, that has done nothing: not counted at all.
	idle := &Tab{AgentState: Agent{Tab: state.Tab{ID: "i", Agent: agents.Copilot}}, PartOf: tb}
	tb.PaneList = []*PaneTab{{Kind: PaneAgent, A: tb}, {Kind: PaneAgent, A: b}, {Kind: PaneReview, A: r, Of: tb},
		{Kind: PaneAgent, A: g}, {Kind: PaneAgent, A: idle}}
	m := &Core{Client: NoClient{}, Tabs: []*Tab{tb}}

	lookNow(t, m)
	if c := tb.Tokens; c.Output != 7 || c.Known != 3 || c.Unknown != 1 {
		t.Fatalf("tokens = %+v, want 7 out from 3, 1 unknown", c)
	}

	// The reviewer and the agent beside it close: what they used stays.
	m.DropPane(tb, tb.PaneList[2])
	m.DropPane(tb, tb.PaneList[1])
	if len(tb.Past) != 2 {
		t.Fatalf("past = %+v, want the two closed conversations", tb.Past)
	}
	lookNow(t, m)
	if c := tb.Tokens; c.Output != 7 || c.Known != 3 {
		t.Fatalf("after closing two: %+v, want 7 out from 3 still", c)
	}

	// The own agent's conversation is cleared for a new one, and the
	// closed reviewer's log is gone, say moved with the tab: what it had
	// used when it closed is kept.
	m.SetSession(tb, "c0000000-0000-4000-8000-000000000004")
	if err := os.Remove(filepath.Join(home, "projects", "-w", reviewer+".jsonl")); err != nil {
		t.Fatal(err)
	}
	lookNow(t, m)
	// The new conversation has no log yet: unknown, beside the gemini one.
	if c := tb.Tokens; c.Output != 7 || c.Known != 3 || c.Unknown != 2 {
		t.Fatalf("after a new conversation: %+v, want 7 out from 3, 2 unknown", c)
	}
}

func TestTabTokensWithNothingCounted(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	tb := &Tab{AgentState: Agent{Tab: state.Tab{ID: "a", Agent: agents.Copilot, SessionID: "x"}}}
	m := &Core{Client: NoClient{}, Tabs: []*Tab{tb}}
	lookNow(t, m)
	if c := tb.Tokens; c.Known != 0 || c.Unknown != 1 || c.Tokens != (agents.Tokens{}) {
		t.Fatalf("tokens = %+v, want none known, 1 unknown", c)
	}
}

func TestCodexLimitsFromTheTabsLogs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	const id = "01a22d93-0000-7000-8000-000000000009"
	path := filepath.Join(home, "sessions", "2026", "11", "30", "rollout-2026-11-30T18-49-27-"+id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	log := `{"timestamp":"2026-11-30T17:49:41.000Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15},"last_token_usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}},"rate_limits":{"primary":{"used_percent":30,"window_minutes":300,"resets_at":1796585800}}}}` + "\n"
	if err := os.WriteFile(path, []byte(log), 0o644); err != nil {
		t.Fatal(err)
	}
	tb := &Tab{AgentState: Agent{Tab: state.Tab{ID: "a", Agent: agents.Codex, SessionID: id}}}
	m := &Core{Client: NoClient{}, Tabs: []*Tab{tb}}
	lookNow(t, m)
	if l := m.CodexLimits; l == nil || l.Session == nil || l.Session.Used != 30 {
		t.Fatalf("codex limits = %+v, want 30%% of 5 hours", l)
	}
	if !reflect.DeepEqual(tb.Tokens.Kinds, []agents.Kind{agents.Codex}) {
		t.Fatalf("kinds = %v, want codex", tb.Tokens.Kinds)
	}
}

func TestModelNameFromTheLog(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".copilot", "session-state", "c1", "events.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"type":"assistant.message","data":{"model":"gpt-6\u001b[31m-luna"}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tb := &Tab{AgentState: Agent{Tab: state.Tab{ID: "a", Agent: agents.Copilot, SessionID: "c1", Model: "auto"}}}
	m := &Core{Client: NoClient{}, Tabs: []*Tab{tb}}
	if got := tb.ModelName(); got != "auto" {
		t.Fatalf("before the log is read: %q, want the one it was started with", got)
	}
	lookNow(t, m)
	if got := tb.ModelName(); got != "gpt-6[31m-luna" {
		t.Fatalf("model = %q, want the log's, without control characters", got)
	}
	tb.SessionID = "c2"
	if got := tb.ModelName(); got != "auto" {
		t.Fatalf("in a new conversation: %q, want the one it was started with", got)
	}
	tb.Agent, tb.Usage = agents.Claude, &usage.Report{Model: "Opus 5.6"}
	if got := tb.ModelName(); got != "Opus 5.6" {
		t.Fatalf("claude: %q, want its status line's", got)
	}
	tb.Usage.Model = "Opus\n5.6\x1b[31m"
	if got := tb.ModelName(); got != "Opus 5.6[31m" {
		t.Fatalf("claude: %q, want one line without control characters", got)
	}
	tb.Usage, tb.Model = nil, "gpt\r\n6\x1b]0;x\a"
	if got := tb.ModelName(); got != "gpt  6]0;x" {
		t.Fatalf("as started: %q, want one line without control characters", got)
	}
}
