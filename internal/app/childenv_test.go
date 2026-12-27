package app

import (
	"slices"
	"testing"

	"github.com/nerdr-dev/nerdr/internal/core"
)

// A tab's agent does not inherit what names the agent or terminal nerdr
// was started from, and is told it runs in nerdr.
func TestChildEnvLeavesOutTheHost(t *testing.T) {
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "abc")
	t.Setenv("CLAUDE_CODE_MESSAGING_SOCKET", "/tmp/s")
	t.Setenv("CLAUDE_PID", "12")
	t.Setenv("CLAUDE_EFFORT", "medium")
	t.Setenv("AI_AGENT", "claude-code")
	t.Setenv("GIT_EDITOR", "true")
	t.Setenv("CLAUDE_CODE_USE_BEDROCK", "1") // the user's own setting
	t.Setenv("TMUX", "/tmp/tmux-1000/default,1,0")
	t.Setenv("KITTY_WINDOW_ID", "3")
	t.Setenv("TERM_PROGRAM", "ghostty")
	t.Setenv("NERDR_TEST_KEPT", "yes")
	env := core.ChildEnv(&core.Tab{})
	for _, kv := range []string{"CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=abc", "CLAUDE_CODE_MESSAGING_SOCKET=/tmp/s",
		"CLAUDE_PID=12", "CLAUDE_EFFORT=medium", "AI_AGENT=claude-code", "GIT_EDITOR=true",
		"TMUX=/tmp/tmux-1000/default,1,0", "KITTY_WINDOW_ID=3", "TERM_PROGRAM=ghostty"} {
		if slices.Contains(env, kv) {
			t.Errorf("%s inherited", kv)
		}
	}
	for _, kv := range []string{"TERM_PROGRAM=nerdr", "NERDR_TEST_KEPT=yes", "CLAUDE_CODE_USE_BEDROCK=1"} {
		if !slices.Contains(env, kv) {
			t.Errorf("%s missing", kv)
		}
	}
	// Outside Claude it is the user's own.
	if env := core.ChildEnvFrom([]string{"GIT_EDITOR=true"}, &core.Tab{}); !slices.Contains(env, "GIT_EDITOR=true") {
		t.Error("the user's GIT_EDITOR left out")
	}
}
