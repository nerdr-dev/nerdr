package app

import (
	"strings"
	"testing"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/fleet"
	"github.com/nerdr-dev/nerdr/internal/workspace"
)

// The tab limit stops a part, and the user raises it and has the agent
// send the part again: it takes the place of the one that waits, in the
// dialog still open, and is not asked about twice. Both kept, the first
// was made, and the second failed as its folder was there already.
func TestSpinoffSentAgainTakesItsPlace(t *testing.T) {
	dir := testRepo(t)
	m := testModel(t)
	fakeAgent(m, agents.Claude)
	c, tb := &m.home().Core, m.Cur()
	tb.Worktrees = []workspace.Worktree{{Repo: dir, Path: dir, Branch: "main"}}
	m.dialog = &closeTab{t: tb}
	askCore(c, planOf(tb, "fix-a", "fix-b"))
	m.dialog = nil
	m.openSpinoff(tb)
	d := m.dialog.(*spinoffDialog)
	one := 1
	c.Cfg.MaxTabs = &one
	d.key(m, keyMsg("enter"))
	if !strings.Contains(d.err, "tab limit") {
		t.Fatalf("not stopped by the limit: %q", d.err)
	}
	many := 50
	c.Cfg.MaxTabs = &many

	old := tb.Spinoff.Next[0].ID
	if r := askCore(c, planOf(tb, "fix-a")); r.Err != "" {
		t.Fatal(r.Err)
	}
	next := tb.Spinoff.Next
	if len(next) != 2 || next[0].Branch != "fix-a" || next[0].ID == old || next[1].Branch != "fix-b" {
		t.Fatalf("waiting: %+v", next)
	}
	if m.dialog != d || d.err != "" { // filled in anew, as core told
		t.Fatalf("the dialog still says %q", d.err)
	}

	// In other repositories it is another part.
	r := planOf(tb, "fix-a")
	r.Spinoff[0].Repos = []string{"web"}
	askCore(c, r)
	if n := len(tb.Spinoff.Next); n != 3 {
		t.Fatalf("%d parts wait, want 3", n)
	}
}

// A part whose tab is being made is not replaced, nor kept twice: the
// agent is told.
func TestSpinoffSentAgainWhileMade(t *testing.T) {
	m := testModel(t)
	c, tb := &m.home().Core, m.Cur()
	m.dialog = &closeTab{t: tb}
	askCore(c, planOf(tb, "fix-a"))
	id := tb.Spinoff.Next[0].ID
	tb.SpinoffBusy = "making fix-a…"
	askCore(c, planOf(tb, "fix-a"))
	if n := tb.Spinoff.Next; len(n) != 1 || n[0].ID != id {
		t.Fatalf("waiting: %+v", n)
	}
	if len(tb.Messages) != 1 || !strings.Contains(tb.Messages[0].Text, "being made already") {
		t.Fatalf("the agent is told: %+v", tb.Messages)
	}
}

// Nor is one being made behind the dialog, while another is asked about:
// that one stays as the user has it.
func TestSpinoffSentAgainWhileMadeBehind(t *testing.T) {
	m, tb, d := spinoffWaitSetup(t)
	c := &m.home().Core
	askCore(c, planOf(tb, "fix-b"))
	mk := makeLater(c, tb, "fix-a")
	d.key(m, keyMsg("2"))
	askCore(c, planOf(tb, "fix-a", "fix-c"))
	p := tb.Spinoff
	if len(p.Next) != 3 || p.Asking() != 2 || p.Next[0].Branch != "fix-b" || p.Next[1].Branch != "fix-c" || d.branch.Value() != "fix-b2" {
		t.Fatalf("waiting: %+v, typed %q", p, d.branch.Value())
	}
	if len(tb.Messages) != 1 || !strings.Contains(tb.Messages[0].Text, "fix-a is being made already") {
		t.Fatalf("the agent is told: %+v", tb.Messages)
	}
	runNow(m, mk)
	if tabNamed(m, "fix-a") == nil || len(tb.Spinoff.Next) != 2 {
		t.Fatalf("not made: %+v", tb.Spinoff)
	}
}

// A part skipped after the tab limit stopped it is told of as such, and
// the part after it, skipped with it, is not.
func TestSpinoffSkippedAtTheLimit(t *testing.T) {
	m := testModel(t)
	fakeAgent(m, agents.Claude)
	c, tb := &m.home().Core, m.Cur()
	m.dialog = &closeTab{t: tb}
	askCore(c, planOf(tb, "fix-a", "fix-b"))
	m.dialog = nil
	m.openSpinoff(tb)
	one := 1
	c.Cfg.MaxTabs = &one
	d := m.dialog.(*spinoffDialog)
	d.key(m, keyMsg("enter"))
	d.key(m, keyMsg("esc"))
	if len(tb.Messages) != 1 {
		t.Fatalf("the agent is told: %+v", tb.Messages)
	}
	text := tb.Messages[0].Text
	if strings.Count(text, "tab limit") != 1 || !strings.Contains(text, "- fix-b: skipped by the user; no tab") {
		t.Fatalf("told: %s", text)
	}
}

// A part waiting for its prompt to be made on another machine, sent again:
// the wait was for the old one, and the new prompt makes no tab unasked.
func TestSpinoffSentAgainEndsTheWait(t *testing.T) {
	m := testModel(t)
	far := &fleet.Machine{Name: "far"}
	m.fleet.Add(far)
	c := &m.home().Core
	tb := c.Tabs[0]
	farWait(t, m, tb, far)
	m.dialog = &closeTab{t: tb} // the user is at something else
	if r := askCore(c, planOf(tb, "fix-"+tb.ID)); r.Err != "" {
		t.Fatal(r.Err)
	}
	if len(tb.Spinoff.Next) != 1 || m.parkedFor(tb) != nil {
		t.Fatalf("still parked: %+v", tb.Spinoff.Next)
	}
	if r := askCore(c, promptOf(tb, "fix-"+tb.ID)); r.Err != "" {
		t.Fatal(r.Err)
	}
	if m.spinoffRun != nil || tb.SpinoffBusy != "" || len(tb.Spinoff.Next) != 1 {
		t.Fatal("made without being asked about again")
	}
}

// Core's word of a part sent again, read once the part has been gone
// through by another client, closes the dialog.
func TestSpinoffMovedAfterTheLast(t *testing.T) {
	m := testModel(t)
	fakeAgent(m, agents.Claude)
	c, tb := &m.home().Core, m.Cur()
	m.dialog = &closeTab{t: tb}
	askCore(c, planOf(tb, "fix-a"))
	m.dialog = nil
	m.openSpinoff(tb)
	tb.Spinoff = nil
	m.Tell(core.SpinoffNextMsg{T: m.fleet.Ref(tb), Left: 1})
	if m.dialog != nil {
		t.Fatal("the dialog is still open")
	}
	m.Tell(core.SpinoffNextMsg{T: m.fleet.Ref(tb)})
}
