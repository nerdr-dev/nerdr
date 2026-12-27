package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/workspace"
)

// TestScheduledTasksDialog: ctrl+q z lists the scheduled tasks; n adds
// one in the tab's repository, refusing a time it cannot read; space
// pauses it, enter changes it, and x deletes it once confirmed.
func TestScheduledTasksDialog(t *testing.T) {
	m := testModel(t)
	c := &m.home().Core
	c.Agents, c.AgentsAt = []agents.Kind{agents.Claude, agents.Codex}, time.Now()
	press := func(keys ...string) {
		for _, k := range keys {
			m.handleKey(keyMsg(k))
		}
	}
	typeIn := func(s string) {
		for _, r := range s {
			press(string(r))
		}
	}
	shows := func(want ...string) {
		t.Helper()
		view := ansi.Strip(m.View().Content)
		for _, w := range want {
			if !strings.Contains(view, w) {
				t.Fatalf("no %q on the screen:\n%s", w, view)
			}
		}
	}
	m.runCommand("z")
	shows("Scheduled tasks", "None yet")
	press("n")
	typeIn("Update dependencies")
	press("tab")
	typeIn("onsdag 10:00")
	press("enter")
	if shows("New scheduled task", `cannot read "onsdag"`); len(c.Schedules) != 0 {
		t.Fatalf("saved %+v", c.Schedules)
	}
	// Core, not the form, says a date has been, and the form stays.
	press("esc", "n")
	typeIn("Update dependencies")
	press("tab")
	typeIn("2020-01-01 10:00")
	press("enter")
	if shows("New scheduled task", "2020-01-01 10:00 has been"); len(c.Schedules) != 0 {
		t.Fatalf("saved %+v", c.Schedules)
	}
	press("esc", "n")
	typeIn("Update dependencies")
	press("tab")
	typeIn("wed 10:00")
	press("tab", "tab", "right", "right", "enter")
	if len(c.Schedules) != 1 {
		t.Fatalf("not saved:\n%s", ansi.Strip(m.View().Content))
	}
	s := c.Schedules[0]
	if s.When != "Wed 10:00" || s.Agent != "codex" || len(s.Repos) != 1 || s.Repos[0].Path != "/r/app" {
		t.Fatalf("saved %+v", s)
	}
	shows("Update dependencies", "Wed 10:00 · app", "next Wed")
	press("space")
	if shows("paused"); !c.Schedules[0].Paused {
		t.Fatal("not paused")
	}
	press("enter")
	shows("Change scheduled task")
	typeIn("!")
	press("enter")
	if got := c.Schedules[0]; got.Task != "Update dependencies!" || got.ID != s.ID || !got.Paused {
		t.Fatalf("changed to %+v", got)
	}
	press("x", "enter")
	if len(c.Schedules) != 1 {
		t.Fatal("enter deleted it")
	}
	press("x", "y")
	if shows("None yet"); len(c.Schedules) != 0 {
		t.Fatal("not deleted")
	}
}

// TestScheduledTaskAsksOfSetup: with a .nerdr.toml not allowed yet, saving
// a task asks about it, and either answer leads to the list with the task.
func TestScheduledTaskAsksOfSetup(t *testing.T) {
	for _, answer := range []string{"y", "n"} {
		m := testModel(t)
		t.Setenv("XDG_STATE_HOME", t.TempDir())
		repo := t.TempDir()
		if err := os.WriteFile(filepath.Join(repo, workspace.RepoConfigFile), []byte(`setup = "make deps"`), 0o644); err != nil {
			t.Fatal(err)
		}
		m.Cur().Worktrees[0].Repo = repo
		c := &m.home().Core
		c.Agents, c.AgentsAt = []agents.Kind{agents.Claude}, time.Now()
		m.runCommand("z")
		m.handleKey(keyMsg("n"))
		for _, r := range "tidy" {
			m.handleKey(keyMsg(string(r)))
		}
		m.handleKey(keyMsg("tab"))
		for _, r := range "wed 10:00" {
			m.handleKey(keyMsg(string(r)))
		}
		m.handleKey(keyMsg("enter"))
		if view := ansi.Strip(m.View().Content); !strings.Contains(view, "make deps") {
			t.Fatalf("the setup is not asked about:\n%s", view)
		}
		m.handleKey(keyMsg(answer))
		if view := ansi.Strip(m.View().Content); !strings.Contains(view, "Scheduled tasks") || !strings.Contains(view, "Wed 10:00") {
			t.Fatalf("after %s:\n%s", answer, view)
		}
	}
}
