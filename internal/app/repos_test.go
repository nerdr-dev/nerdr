package app

import (
	"strings"
	"testing"

	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/workspace"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// TestReposDialog covers picking a tab's repositories: the last one stays,
// a new one is ticked, and what git says of it is asked about before
// anything is done.
func TestReposDialog(t *testing.T) {
	m := testModel(t)
	tb := m.Cur()
	m.Update(keyMsg("ctrl+q"))
	m.Update(keyMsg("g"))
	m.Update(keyMsg("r"))
	d, ok := m.dialog.(*repoDialog)
	if !ok {
		t.Fatalf("dialog = %T", m.dialog)
	}
	if len(d.repos) != 1 || d.repos[0].Path != "/r/app" || !d.picked["/r/app"] {
		t.Fatalf("repos = %+v, picked %v", d.repos, d.picked)
	}
	m.Update(keyMsg(" "))
	if !d.picked["/r/app"] || !strings.Contains(ansi.Strip(m.View().Content), "at least one repository") {
		t.Fatalf("the last repository was let go of:\n%s", ansi.Strip(m.View().Content))
	}

	d.repos = append(d.repos, workspace.Repo{Name: "lib", Path: "/r/lib"})
	m.Update(keyMsg("down"))
	m.Update(keyMsg(" "))
	if !d.picked["/r/lib"] || !strings.Contains(ansi.Strip(m.View().Content), "lib  added") {
		t.Fatalf("lib not ticked:\n%s", ansi.Strip(m.View().Content))
	}
	m.Update(keyMsg("enter"))
	if d.busy == "" {
		t.Fatal("enter did not ask git")
	}
	lib := workspace.Repo{Name: "lib", Path: "/r/lib"}
	m.Update(core.Reply{Ev: core.RepoCheckedMsg{Job: d.job, Change: &core.RepoChange{Nest: true, Add: workspace.Plan{Branch: "login", Dir: tb.Dir,
		Items: []workspace.PlanItem{{Repo: lib, Path: "/w/login/lib", Mode: "new", Base: "main"}}}}}})
	v := ansi.Strip(m.View().Content)
	for _, want := range []string{"moves into", "lib: new branch from main", "y go ahead"} {
		if !strings.Contains(v, want) {
			t.Fatalf("%q missing:\n%s", want, v)
		}
	}
	m.Update(keyMsg("n"))
	if d.change != nil || m.dialog != d {
		t.Fatal("n did not go back to the list")
	}
}

// TestReposDirtyAsksAgain covers letting go of a worktree with
// uncommitted changes: y does not do it, Y does.
func TestReposDirtyAsksAgain(t *testing.T) {
	m := testModel(t)
	tb := m.Cur()
	d := &repoDialog{t: tb, picked: map[string]bool{}, change: &core.RepoChange{Remove: tb.Worktrees, Dirty: []string{"login"}}}
	m.dialog = d
	if v := ansi.Strip(m.View().Content); !strings.Contains(v, "will be lost") || !strings.Contains(v, "Y go ahead anyway") {
		t.Fatalf("not warned:\n%s", v)
	}
	m.Update(keyMsg("y"))
	if m.dialog != d {
		t.Fatal("y deleted uncommitted changes")
	}
}

// TestReposOneChangeAtATime covers a second change asked for while one
// runs: refused, as is closing the tab, until the first is done.
func TestReposOneChangeAtATime(t *testing.T) {
	m := testModel(t)
	tb := m.Cur()
	change := core.ChangeRepos{T: m.home().Core.Ref(tb), C: core.RepoChange{Remove: tb.Worktrees}}
	if m.do(change) == nil {
		t.Fatal("the change did not start")
	}
	if m.do(change) != nil {
		t.Fatal("a second change started while the first ran")
	}
	m.Update(keyMsg("ctrl+q"))
	m.Update(keyMsg("g"))
	m.Update(keyMsg("r"))
	if m.dialog != nil {
		t.Fatalf("the dialog opened while the change ran: %T", m.dialog)
	}
	m.closeTab(tb, true, false, nil)
	if m.home().Core.TabIndex(tb) < 0 {
		t.Fatal("the tab closed while its repositories changed")
	}
	m.Update(core.ReposChangedMsg{T: tb, Wts: tb.Worktrees})
	if tb.ReposBusy {
		t.Fatal("still held once the change was done")
	}
	m.Update(keyMsg("ctrl+q"))
	m.Update(keyMsg("g"))
	m.Update(keyMsg("r"))
	if _, ok := m.dialog.(*repoDialog); !ok {
		t.Fatalf("dialog = %T after the change", m.dialog)
	}
}

// TestAgentAsksForRepos covers the question of nerdr repo add: shown in
// the agent's tab with what would be added and what it means there, left
// for later with esc, and answered with y.
func TestAgentAsksForRepos(t *testing.T) {
	m := testModel(t)
	c := &m.home().Core
	tb := m.Cur()
	lib := workspace.Repo{Name: "lib", Path: "/r/lib"}
	answer := ""
	c.Ask(&core.Question{Kind: core.AskRepoAdd, A: c.Ref(tb), Confined: true, Change: &core.RepoChange{Nest: true,
		Add: workspace.Plan{Branch: "login", Dir: tb.Dir, Items: []workspace.PlanItem{{Repo: lib, Path: "/w/login/lib", Mode: "new", Base: "main"}}}}},
		func(a string) core.Cmd { answer = a; return nil })
	m.Update(core.RedrawMsg{})
	if m.pluginAsking == nil || m.dialog != m.pluginAsking.dialog {
		t.Fatalf("not asked: dialog %T", m.dialog)
	}
	v := ansi.Strip(m.View().Content)
	for _, want := range []string{"Add repositories to login?", "lib: new branch from main", "/r/lib", "start again", "runs in a sandbox"} {
		if !strings.Contains(v, want) {
			t.Fatalf("%q missing:\n%s", want, v)
		}
	}
	m.Update(keyMsg("esc"))
	m.Update(core.RedrawMsg{})
	if m.dialog != nil || answer != "" || len(c.Asking) != 1 {
		t.Fatalf("esc answered it: %q, dialog %T", answer, m.dialog)
	}
	m.asksAside = nil // as coming back to the tab does
	m.Update(core.RedrawMsg{})
	m.Update(keyMsg("y"))
	if answer != core.AnswerAllowed || len(c.Asking) != 0 {
		t.Fatalf("answer %q, still asking %d", answer, len(c.Asking))
	}
}

// TestAgentAsksForManyRepos covers the question in a low terminal: the
// list scrolls, and yes is not taken before its end, with what it means
// for the tab, has been shown.
func TestAgentAsksForManyRepos(t *testing.T) {
	m := testModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	c := &m.home().Core
	tb := m.Cur()
	var items []workspace.PlanItem
	for _, n := range []string{"api", "web", "lib", "docs", "infra", "auth", "jobs", "mail"} {
		items = append(items, workspace.PlanItem{Repo: workspace.Repo{Name: n, Path: "/r/" + n}, Path: "/w/login/" + n, Mode: "new", Base: "main"})
	}
	answer := ""
	c.Ask(&core.Question{Kind: core.AskRepoAdd, A: c.Ref(tb), Confined: true,
		Change: &core.RepoChange{Nest: true, Add: workspace.Plan{Branch: "login", Dir: tb.Dir, Items: items}}},
		func(a string) core.Cmd { answer = a; return nil })
	m.Update(core.RedrawMsg{})
	v := ansi.Strip(m.View().Content)
	if !strings.Contains(v, "Add repositories to login?") || strings.Contains(v, "runs in a sandbox") {
		t.Fatalf("the whole question fits, or is not shown:\n%s", v)
	}
	m.Update(keyMsg("y"))
	m.Update(keyMsg("enter"))
	if answer != "" {
		t.Fatal("yes taken before the warning was shown")
	}
	m.Update(keyMsg("end"))
	if v = ansi.Strip(m.View().Content); !strings.Contains(v, "runs in a sandbox") {
		t.Fatalf("the end is not reached:\n%s", v)
	}
	m.Update(keyMsg("y"))
	if answer != core.AnswerAllowed {
		t.Fatalf("answer %q", answer)
	}
}
