package app

import (
	"strings"
	"testing"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/core"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// TestCloseWaitsForTheCheck covers the close dialog answered by git within
// closeWait: nothing is drawn until then, keys typed ahead are dropped, and
// then the whole dialog comes at once.
func TestCloseWaitsForTheCheck(t *testing.T) {
	m := testModel(t)
	tb := m.Cur()
	m.openCloseFor(tb) // the check itself, git and gh, is not run here
	c := m.dialog.(*closeTab)
	if v := ansi.Strip(m.View().Content); strings.Contains(v, "Close tab") {
		t.Fatalf("drawn before the check or closeWait:\n%s", v)
	}
	for _, k := range []string{"y", "n", "b"} {
		m.Update(keyMsg(k))
		if m.dialog != c || m.home().Core.TabIndex(tb) < 0 {
			t.Fatalf("%s typed ahead acted on a dialog not yet drawn", k)
		}
	}
	m.Update(core.Reply{Ev: core.CloseInfoMsg{T: m.home().Core.Ref(tb)}})
	v := ansi.Strip(m.View().Content)
	for _, want := range []string{"Close tab", "branch login", "y delete the worktree",
		"k keep the worktree and the branch", "n cancel, the tab stays open"} {
		if !strings.Contains(v, want) {
			t.Fatalf("%q missing:\n%s", want, v)
		}
	}
	if strings.Contains(v, "checking") || strings.Contains(v, "delete the worktree and") {
		t.Fatalf("checked, and where the branch points not known:\n%s", v)
	}
	m.Update(closeShowMsg{c}) // closeWait passing after the answer changes nothing
	clickOn(t, m, "keep the worktree", tea.MouseLeft)
	if m.dialog != nil || m.home().Core.TabIndex(tb) >= 0 {
		t.Fatal("n should close the tab")
	}
}

// TestCloseShowsTheCheckWhenSlow covers a check that takes longer than
// closeWait (gh on a slow network): the dialog says it is checking, y still
// waits for it, and then deletes the branch too, merged on GitHub.
func TestCloseShowsTheCheckWhenSlow(t *testing.T) {
	m := testModel(t)
	tb := m.Cur()
	m.openCloseFor(tb)
	c := m.dialog.(*closeTab)
	m.Update(closeShowMsg{c})
	v := ansi.Strip(m.View().Content)
	if !strings.Contains(v, "checking for unsaved work") || strings.Contains(v, "y delete") {
		t.Fatalf("shown while checking:\n%s", v)
	}
	m.Update(keyMsg("y"))
	if m.dialog != c || m.home().Core.TabIndex(tb) < 0 {
		t.Fatal("y before the check is done could lose work")
	}
	path := tb.Worktrees[0].Path
	m.Update(core.Reply{Ev: core.CloseInfoMsg{T: m.home().Core.Ref(tb), MergedHeads: map[string]string{path: "abc"}, Heads: map[string]string{path: "abc"}}})
	v = ansi.Strip(m.View().Content)
	if !strings.Contains(v, "y delete the worktree and the branch — merged") ||
		!strings.Contains(v, "w delete the worktree, keep the branch") ||
		strings.Index(v, "y delete") > strings.Index(v, "w delete") {
		t.Fatalf("merged:\n%s", v)
	}
}

// TestCloseCancelsWhileWaiting covers esc, and a click, before the dialog is
// drawn, and a closeWait from a dialog already gone.
func TestCloseCancelsWhileWaiting(t *testing.T) {
	m := testModel(t)
	tb := m.Cur()
	m.openCloseFor(tb)
	old := m.dialog.(*closeTab)
	m.Update(keyMsg("esc"))
	if m.dialog != nil || m.home().Core.TabIndex(tb) < 0 {
		t.Fatal("esc should cancel and keep the tab")
	}

	m.openCloseFor(tb)
	m.Update(closeShowMsg{old})
	if c := m.dialog.(*closeTab); c.shown {
		t.Fatal("the first dialog's closeWait showed the second")
	}
	m.Update(tea.MouseClickMsg{X: 5, Y: 10, Button: tea.MouseLeft})
	if m.dialog != nil || m.home().Core.TabIndex(tb) < 0 {
		t.Fatal("a click while waiting should cancel and keep the tab")
	}
}

// TestCloseDeletesAnUnmergedBranch covers y on a branch with no merged pull
// request: offered, and asked again with Y when commits are not pushed;
// enter keeps it.
func TestCloseDeletesAnUnmergedBranch(t *testing.T) {
	m := testModel(t)
	tb := m.Cur()
	path := tb.Worktrees[0].Path
	m.openCloseFor(tb)
	c := m.dialog.(*closeTab)
	m.Update(core.Reply{Ev: core.CloseInfoMsg{T: m.home().Core.Ref(tb), Unpushed: []string{"login"}, Heads: map[string]string{path: "abc"}}})
	v := ansi.Strip(m.View().Content)
	if !strings.Contains(v, "y delete the worktree and the branch — not merged, commits not pushed") {
		t.Fatalf("not merged:\n%s", v)
	}
	if !strings.Contains(v, "keep the branch (enter)") {
		t.Fatalf("enter should keep a branch not merged:\n%s", v)
	}
	m.Update(keyMsg("y"))
	v = ansi.Strip(m.View().Content)
	if m.dialog != c || !strings.Contains(v, "The commits not pushed will be lost") {
		t.Fatalf("y with unpushed commits should ask first:\n%s", v)
	}
	m.Update(keyMsg("n"))
	if m.dialog != c || c.ask != "" || m.home().Core.TabIndex(tb) < 0 {
		t.Fatal("n should go back to the dialog")
	}
	m.Update(keyMsg("y"))
	m.Update(keyMsg("Y"))
	if m.dialog != nil || m.home().Core.TabIndex(tb) >= 0 {
		t.Fatal("Y should close the tab")
	}
}

// TestEnterInTheCloseDialog: enter deletes the branch only when its pull
// request is merged with the head it has; otherwise the worktree alone,
// the branch kept.
func TestEnterInTheCloseDialog(t *testing.T) {
	for _, merged := range []bool{false, true} {
		m := testModel(t)
		tb := m.Cur()
		path := tb.Worktrees[0].Path
		m.openCloseFor(tb)
		info := core.CloseInfoMsg{T: m.home().Core.Ref(tb), Heads: map[string]string{path: "abc"}, Dirty: []string{"login"}}
		if merged {
			info.MergedHeads = map[string]string{path: "abc"}
		}
		m.Update(core.Reply{Ev: info})
		c := m.dialog.(*closeTab)
		want := "keep the branch (enter)"
		if merged {
			want = "— merged (enter)"
		}
		if v := ansi.Strip(m.View().Content); !strings.Contains(v, want) {
			t.Fatalf("merged %v: no %q:\n%s", merged, want, v)
		}
		// Uncommitted changes make it ask first, which says what enter
		// was taken for.
		m.Update(keyMsg("enter"))
		wantAsk := askWorktree
		if merged {
			wantAsk = askBranch
		}
		if c.ask != wantAsk {
			t.Fatalf("merged %v: enter asked about %q, want %q", merged, c.ask, wantAsk)
		}
	}
}

// TestCloseSaysWhatStillRuns: the close dialog names what closing the tab
// stops: agents at work, terminals running a command, and what runs in
// the background, the rest counted.
func TestCloseSaysWhatStillRuns(t *testing.T) {
	m := testModel(t)
	tb := m.Cur()
	m.openCloseFor(tb)
	bg := []string{"astro dev --port 20050", "a", "b", "c", "d", "e"}
	m.Update(core.Reply{Ev: core.CloseInfoMsg{T: m.home().Core.Ref(tb),
		Running: []string{"claude is working"}, Background: bg}})
	v := ansi.Strip(m.View().Content)
	for _, want := range []string{"Still running; closing the tab stops it:", "claude is working",
		"astro dev --port 20050 (in the background)", "and 2 more in the background"} {
		if !strings.Contains(v, want) {
			t.Fatalf("%q missing:\n%s", want, v)
		}
	}
	m.dialog = nil
	m.openCloseFor(tb)
	m.Update(core.Reply{Ev: core.CloseInfoMsg{T: m.home().Core.Ref(tb)}})
	if v := ansi.Strip(m.View().Content); strings.Contains(v, "Still running") {
		t.Fatalf("nothing runs:\n%s", v)
	}
}

// TestCloseMergedWithAnUntouchedRepository: in a tab of two repositories,
// one with a merged pull request and nothing done in the other, the dialog
// says merged and enter deletes both branches; not when the other's head
// is not the one found untouched.
func TestCloseMergedWithAnUntouchedRepository(t *testing.T) {
	for _, moved := range []bool{false, true} {
		m := testModel(t)
		tb := m.Cur()
		tb.Worktrees = append(tb.Worktrees, tb.Worktrees[0])
		tb.Worktrees[1].Path += "-api"
		a, b := tb.Worktrees[0].Path, tb.Worktrees[1].Path
		m.openCloseFor(tb)
		info := core.CloseInfoMsg{T: m.home().Core.Ref(tb),
			Heads:       map[string]string{a: "abc", b: "def"},
			MergedHeads: map[string]string{a: "abc"},
			Untouched:   map[string]string{b: "def"}}
		if moved {
			info.Untouched[b] = "old"
		}
		m.Update(core.Reply{Ev: info})
		v := ansi.Strip(m.View().Content)
		want := "y delete the worktrees and the branches — merged (enter)"
		if moved {
			want = "y delete the worktrees and the branches — not merged"
		}
		if !strings.Contains(v, want) {
			t.Fatalf("moved %v: no %q:\n%s", moved, want, v)
		}
	}
}

// TestAgentLeftAsksToCloseTheTab: the only agent of the tab in front left
// with /exit brings up the close dialog; not with another pane in the tab,
// while its scrollback is read, nor over a dialog already open.
func TestAgentLeftAsksToCloseTheTab(t *testing.T) {
	m := paneModel(t)
	tb := m.Cur()
	left := core.AgentLeftMsg{T: m.home().Core.Ref(tb)}
	m.Tell(left)
	c, ok := m.dialog.(*closeTab)
	if !ok || c.t != tb {
		t.Fatalf("no close dialog: %T", m.dialog)
	}
	m.Tell(left)
	if m.dialog != c {
		t.Fatal("the open dialog was replaced")
	}
	m.dialog = nil
	m.scrolling = true
	m.Tell(left)
	if m.dialog != nil {
		t.Fatal("asked while the scrollback is read, whose keys would answer")
	}
	m.scrolling = false
	fakeAgent(m, agents.Codex)
	m.home().Core.NewAgent(tb, agents.Codex)
	m.focusPane(tb, tb.OwnPane())
	m.Tell(left)
	if m.dialog != nil {
		t.Fatal("asked with another agent in the tab")
	}
}
