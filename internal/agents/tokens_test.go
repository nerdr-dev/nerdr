package agents

import (
	"os"
	"path/filepath"
	"testing"
)

const (
	tokensClaudeID = "5c1d7e2a-0000-4000-8000-000000000001"
	tokensCodexID  = "01a22d93-0000-7000-8000-000000000001"
)

// tokensHome puts the fixture logs where claude and codex keep theirs, and
// says where claude's is.
func tokensHome(t *testing.T) (claudeLog string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	claudeLog = filepath.Join(home, ".claude", "projects", "-work", tokensClaudeID+".jsonl")
	copyFixture(t, "claude.jsonl", claudeLog)
	copyFixture(t, "codex.jsonl", filepath.Join(home, ".codex", "sessions", "2026", "11", "30",
		"rollout-2026-11-30T18-49-27-"+tokensCodexID+".jsonl"))
	return claudeLog
}

func copyFixture(t *testing.T, name, to string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "tokens", name))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, to, string(b))
}

func appendFile(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(s); err != nil {
		t.Fatal(err)
	}
}

// claudeFixture is what claude.jsonl comes to: msg_1 once, though it is
// logged twice; msg_2; the <synthetic> answer, which used nothing; msg_4.
var claudeFixture = Tokens{Input: 1000 + 1_000_000, CacheWrite: 2000 + 1_000_000, CacheRead: 10_000, Output: 500 + 1_000_000}

func TestClaudeTokens(t *testing.T) {
	tokensHome(t)
	n, err := SessionTokens(Claude, tokensClaudeID)
	if err != nil {
		t.Fatal(err)
	}
	if n != claudeFixture {
		t.Fatalf("tokens = %+v, want %+v", n, claudeFixture)
	}
}

func TestClaudeTokensCountSubagents(t *testing.T) {
	log := tokensHome(t)
	sub := filepath.Join(filepath.Dir(log), tokensClaudeID, "subagents", "agent-a1.jsonl")
	writeFile(t, sub, `{"type":"assistant","requestId":"r","message":{"id":"s1","model":"claude-sonnet-5-5","usage":{"input_tokens":7,"output_tokens":1000}}}
`)
	n, err := SessionTokens(Claude, tokensClaudeID)
	if err != nil {
		t.Fatal(err)
	}
	want := claudeFixture.Add(Tokens{Input: 7, Output: 1000})
	if n != want {
		t.Fatalf("tokens = %+v, want %+v", n, want)
	}
}

func TestClaudeTokensReadOnlyWhatWasAdded(t *testing.T) {
	log := tokensHome(t)
	if _, err := SessionTokens(Claude, tokensClaudeID); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"assistant","requestId":"r9","message":{"id":"m9","model":"claude-opus-5-5","usage":{"input_tokens":0,"output_tokens":100}}}`
	// Half a line, as while claude is still writing it: not counted yet.
	appendFile(t, log, line[:40])
	if n, _ := SessionTokens(Claude, tokensClaudeID); n != claudeFixture {
		t.Fatalf("with half a line: %+v, want %+v", n, claudeFixture)
	}
	appendFile(t, log, line[40:]+"\n")
	if n, _ := SessionTokens(Claude, tokensClaudeID); n.Output != claudeFixture.Output+100 {
		t.Fatalf("with the line whole: %+v, want 100 more out", n)
	}
	// Written afresh, shorter: read again from the start.
	writeFile(t, log, line+"\n")
	if n, _ := SessionTokens(Claude, tokensClaudeID); n != (Tokens{Output: 100}) {
		t.Fatalf("after a rewrite: %+v, want 100 out", n)
	}
}

func TestCodexTokensAndLimits(t *testing.T) {
	tokensHome(t)
	n, err := SessionTokens(Codex, tokensCodexID)
	if err != nil {
		t.Fatal(err)
	}
	// The first answer: 100000 in, 60000 of it cached, 10000 out; its
	// repeat is skipped; the second, 100000 in, none cached, 10000 out.
	if want := (Tokens{Input: 40_000 + 100_000, CacheRead: 60_000, Output: 20_000}); n != want {
		t.Fatalf("tokens = %+v, want %+v", n, want)
	}
	r, at, ok := CodexLimitsIn(tokensCodexID)
	if !ok || r.Session == nil || r.Weekly == nil || r.Session.Used != 42 || r.Weekly.Used != 18 || r.Plan != "pro" {
		t.Fatalf("limits = %+v %v, want 42%% of 5 hours and 18%% of the week", r, ok)
	}
	if at.IsZero() {
		t.Error("no time for the limits")
	}
}

func TestSessionModel(t *testing.T) {
	tokensHome(t)
	if got := SessionModel(Codex, tokensCodexID); got != "gpt-6.2-astra" {
		t.Errorf("codex: %q, want the last turn's gpt-6.2-astra", got)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	log := filepath.Join(home, ".copilot", "session-state", "c1", "events.jsonl")
	writeFile(t, log, "")
	for _, c := range []struct{ line, want string }{
		{`{"type":"session.start","data":{"sessionId":"c1"}}`, ""},
		{`{"type":"session.model_change","data":{"newModel":"auto"}}`, "auto"},
		{`{"type":"session.auto_mode_resolved","data":{"chosenModel":"gpt-6-luna"}}`, "gpt-6-luna"},
		{`{"type":"assistant.message","data":{"model":"gpt-6-luna","content":"hi"}}`, "gpt-6-luna"},
		{`{"type":"session.usage_record","data":{"usage":{"model":"gpt-6-luna","modelDisplayName":"GPT-6 Luna"}}}`, "GPT-6 Luna"},
		{`{"type":"assistant.message","agentId":"sub","data":{"model":"mai-code-2-flash"}}`, "GPT-6 Luna"},
		{`{"type":"session.usage_record","agentId":"sub","data":{"usage":{"model":"mai-code-2-flash","modelDisplayName":"MAI Code 2 Flash"}}}`, "GPT-6 Luna"},
		{`{"type":"user.message","data":{"content":"x","model":"not-one"}}`, "GPT-6 Luna"},
		{`{"type":"session.model_change","data":{"previousModel":"gpt-6-luna","newModel":"mai-code-2-flash"}}`, "MAI Code 2 Flash"},
		{`{"type":"session.resume","data":{"selectedModel":"gpt-6-luna"}}`, "GPT-6 Luna"},
	} {
		appendFile(t, log, c.line+"\n")
		if got := SessionModel(Copilot, "c1"); got != c.want {
			t.Errorf("after %s: %q, want %q", c.line, got, c.want)
		}
	}
	if got := SessionModel(Copilot, "../c1"); got != "" {
		t.Errorf("a bad session id gave %q", got)
	}
}

func TestTokensOfMissingAndUncountedAgents(t *testing.T) {
	tokensHome(t)
	if _, err := SessionTokens(Claude, "5c1d7e2a-0000-4000-8000-0000000000ff"); err == nil {
		t.Error("a claude conversation with no log was counted")
	}
	if _, err := SessionTokens(Codex, "01a22d93-0000-7000-8000-0000000000ff"); err == nil {
		t.Error("a codex conversation with no log was counted")
	}
	for _, k := range []Kind{Copilot, OpenCode, Cursor, Gemini, Antigravity, Grok} {
		if _, err := SessionTokens(k, "x"); err != ErrNoTokens {
			t.Errorf("%s: err = %v, want ErrNoTokens", k, err)
		}
	}
}
