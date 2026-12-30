//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/schedule"
	"github.com/nerdr-dev/nerdr/internal/state"
	"github.com/nerdr-dev/nerdr/internal/workspace"
)

// TestScheduledTask: a task that came due while nerdr was not running
// makes its tab by itself once it is, with the task given to the agent;
// another is made in the dialog, and run at once.
func TestScheduledTask(t *testing.T) {
	bin := build(t)
	root, scratch := setup(t)
	root, _ = filepath.EvalSymlinks(root)
	fake, _ := filepath.Abs("fakeagent.sh")
	cfgDir := filepath.Join(scratch, "config")
	_ = os.MkdirAll(filepath.Join(cfgDir, "nerdr"), 0o755)
	_ = os.WriteFile(filepath.Join(cfgDir, "nerdr", "config.toml"),
		[]byte("worktrees_dir = \"worktrees\"\ntab_bar = \"top\"\ninstall = \"off\"\n[agents.claude]\ncommand = [\""+fake+"\"]\n"), 0o644)
	t.Setenv("XDG_STATE_HOME", filepath.Join(scratch, "state"))
	due := time.Now().Add(-time.Minute)
	if err := state.Save(state.Session{Root: root, Schedules: []schedule.Schedule{{
		ID: "a", Name: "Update deps", When: "daily " + due.Format("15:04"), Next: due, Task: "update the dependencies",
		Agent: "claude", Repos: []workspace.Repo{{Name: "repoA", Path: filepath.Join(root, "repoA")}},
	}}}); err != nil {
		t.Fatal(err)
	}
	h := start(t, bin, root, append(os.Environ(), "XDG_CONFIG_HOME="+cfgDir, "TERM=xterm-256color"))
	h.waitFor(`got: update\ the\ dependencies`, 20*time.Second)
	if made, _ := filepath.Glob(filepath.Join(root, "worktrees", "update-deps-*")); len(made) != 1 {
		t.Fatalf("worktrees made: %v", made)
	}

	h.keys("\x1b") // the new-tab dialog a nerdr with no tab opens with
	h.keys(prefix + "z")
	h.waitFor("Update deps", 5*time.Second)
	h.waitFor("last ran", time.Second)
	h.keys("n")
	h.waitFor("New scheduled task", 5*time.Second)
	h.keys("tidy the docs\twed 10:00\t")
	h.keys("\x15repoB\r") // in place of the tab's own
	h.waitFor("repos:  repoB", 5*time.Second)
	h.keys("\r")
	h.waitFor("Wed 10:00 · repoB", 5*time.Second)
	h.keys("\x1b[B")
	h.keys("r")
	h.waitTabBar("repoB (1)", 20*time.Second)
	if !strings.Contains(h.bars(), "1:update-deps") {
		t.Fatalf("the tab made took the place of the one in front:\n%s", h.bars())
	}
	h.keys("\x1b") // the list
	h.keys(prefix + "]\r")
	h.waitTabBar("1:tidy-the-docs-", 5*time.Second)
	h.waitFor(`got: tidy\ the\ docs`, 20*time.Second)
	if made, _ := filepath.Glob(filepath.Join(root, "worktrees", "tidy-the-docs-*")); len(made) != 1 {
		t.Fatalf("worktrees made: %v", made)
	}
}
