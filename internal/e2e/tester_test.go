//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestTester checks the tab's tester: picked in the pane +tester's key
// opens, it starts there, beside the agent, which is told to leave the tests to it; a turn
// of the agent's that changes the worktree is told to the tester; the
// agent stops it with nerdr tester --stop, and starts another with nerdr
// tester.
func TestTester(t *testing.T) {
	bin := build(t)
	root, scratch := setup(t)
	fake, _ := filepath.Abs("fakeagent.sh")
	cfgDir := filepath.Join(scratch, "config")
	_ = os.MkdirAll(filepath.Join(cfgDir, "nerdr"), 0o755)
	_ = os.WriteFile(filepath.Join(cfgDir, "nerdr", "config.toml"), []byte(`worktrees_dir = "worktrees"
tab_bar = "top"
install = "off"
[agents.claude]
command = ["`+fake+`"]
[agents.codex]
command = ["`+fake+`"]
detect = "claude"
[tester]
agent = "codex"
`), 0o644)
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "HERDR_") && !strings.HasPrefix(kv, "XDG_RUNTIME_DIR=") {
			env = append(env, kv)
		}
	}
	env = append(env,
		"XDG_CONFIG_HOME="+cfgDir,
		"XDG_STATE_HOME="+filepath.Join(scratch, "state"),
		"XDG_RUNTIME_DIR="+t.TempDir(),
		"FAKE_LOG="+filepath.Join(scratch, "agent.log"),
		"TERM=xterm-256color",
	)
	h := startAt(t, bin, root, env, 200, 50)
	h.waitFor("Repositories in", 10*time.Second)
	h.keys(" ")
	h.keys("\r")
	h.waitFor("branch:", 2*time.Second)
	h.keys("feat-t\r")
	h.waitFor("Agent:", 3*time.Second)
	h.keys("\r")
	h.waitFor("? for shortcuts", 15*time.Second)

	// +tester's key opens a pane to pick the tester in, the configured
	// agent first; enter starts it there, and the agent is told.
	h.keys(prefix + "t")
	h.keys("e")
	h.waitFor("Take over the testing of", 5*time.Second)
	h.waitFor("the config's choice", 2*time.Second)
	h.keys("\r")
	h.waitFor("2:codex · tester", 10*time.Second)
	h.waitGone("Take over the testing of", 5*time.Second)
	h.waitFor(`got: -\ Not\ tested:`, 10*time.Second) // its task, the end of it
	h.waitFor(`is\ now\ this`, 15*time.Second)

	// The agent changes the worktree: once its turn is over and the wait
	// after it, the tester is told which files changed.
	h.keys(prefix + "t")
	h.keys("\x1b[D") // ←
	h.keys("work\r")
	h.waitFor(`got: -\ new.txt`, 45*time.Second)

	// The agent stops it, and is answered rather than told.
	h.keys("tester-stop\r")
	h.waitFor("Stopped agent 2 (codex)", 10*time.Second)
	h.waitGone("2:codex · tester", 5*time.Second)

	// And starts another, as the user asks it to, with the number the
	// first left.
	h.keys("tester-start\r")
	h.waitFor("Started agent 2 (codex) beside you", 15*time.Second)
	h.waitFor("2:codex · tester", 5*time.Second)
}
