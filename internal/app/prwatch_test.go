package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/forge"
	"github.com/nerdr-dev/nerdr/internal/review"
	"github.com/nerdr-dev/nerdr/internal/state"
	"github.com/nerdr-dev/nerdr/internal/workspace"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// prLook is a look at the PRs as fetchPRs makes it: the repositories in
// answered answered with prs, those in failed did not.
func prLook(answered []workspace.Repo, failed []workspace.Repo, prs ...core.PREntry) core.PRWatchMsg {
	msg := core.PRWatchMsg{PRs: prs, Answered: map[string]bool{}, Failed: map[string]string{},
		NotGitHub: map[string]bool{}, Skipped: map[string]bool{}}
	for _, r := range answered {
		msg.Answered[r.Path] = true
	}
	for _, r := range failed {
		msg.Failed[r.Path] = r.Name + ": could not connect"
	}
	return msg
}

func newsOf(m *Model) string {
	var whats []string
	for _, n := range m.home().Core.PRWatch.News {
		whats = append(whats, n.What)
	}
	return strings.Join(whats, "|")
}

// TestPRWatchTellsWhatChanged covers the watching of pull requests: the
// first look only learns how things stand; after it a check coming to
// fail and a review coming in are told, and stay marked until the list is
// opened. Your own reviews, and a repository that did not answer, are no
// news.
func TestPRWatchTellsWhatChanged(t *testing.T) {
	m := tabsModel(t)
	yes := true
	m.home().Core.Cfg.PRNotify = &yes
	app := workspace.Repo{Name: "app", Path: "/r/app"}
	lib := workspace.Repo{Name: "lib", Path: "/r/lib"}
	t0 := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	pr := forge.PR{Number: 7, Title: "Fix login", Author: "me", Head: "c1",
		Checks:  []forge.Check{{Name: "build", Status: "FAILURE"}, {Name: "test", Status: "IN_PROGRESS"}},
		Reviews: []forge.Review{{Author: "ann", State: "COMMENTED", SubmittedAt: t0}},
	}

	m.home().Core.OnPRWatch(prLook([]workspace.Repo{app}, nil, core.PREntry{Repo: app, PR: pr}))
	if len(m.home().Core.PRWatch.News) != 0 || m.prBadge() != "" {
		t.Fatalf("the first look is no news: %+v", m.home().Core.PRWatch.News)
	}

	// The test fails, ann approves, and I answer a comment (a review of
	// my own); lib answers for the first time with a failing PR.
	pr.Checks[1].Status = "FAILURE"
	pr.Reviews = []forge.Review{
		{Author: "ann", State: "APPROVED", SubmittedAt: t0.Add(time.Hour)},
		{Author: "bob", State: "CHANGES_REQUESTED", SubmittedAt: t0.Add(time.Hour)},
		{Author: "me", State: "COMMENTED", SubmittedAt: t0.Add(time.Hour)},
	}
	libPR := forge.PR{Number: 3, Author: "me", Checks: []forge.Check{{Name: "lint", Status: "FAILURE"}}}
	m.home().Core.OnPRWatch(prLook([]workspace.Repo{app, lib}, nil, core.PREntry{Repo: app, PR: pr}, core.PREntry{Repo: lib, PR: libPR}))
	if got, want := newsOf(m), "check failed: test|approved by ann|changes requested by bob"; got != want {
		t.Fatalf("news = %q, want %q", got, want)
	}
	if !strings.Contains(m.toastText, "app #7: check failed: test (and 2 more)") {
		t.Fatalf("toast = %q", m.toastText)
	}
	if !strings.Contains(m.prBadge(), "1 PR ") {
		t.Fatalf("badge = %q", m.prBadge())
	}

	// app does not answer: its PRs are still listed, and what is known of
	// it stands, so its answering again is no news.
	m.home().Core.OnPRWatch(prLook([]workspace.Repo{lib}, []workspace.Repo{app}, core.PREntry{Repo: lib, PR: libPR}))
	if len(m.home().Core.PRWatch.Entries) != 2 || len(m.home().Core.PRWatch.Errs) != 1 {
		t.Fatalf("entries %d, errs %v", len(m.home().Core.PRWatch.Entries), m.home().Core.PRWatch.Errs)
	}
	m.home().Core.OnPRWatch(prLook([]workspace.Repo{app, lib}, nil, core.PREntry{Repo: app, PR: pr}, core.PREntry{Repo: lib, PR: libPR}))
	if len(m.home().Core.PRWatch.News) != 3 || len(m.home().Core.PRWatch.Errs) != 0 {
		t.Fatalf("nothing changed, yet news %+v, errs %v", m.home().Core.PRWatch.News, m.home().Core.PRWatch.Errs)
	}

	// Opening the list shows the news on its PR, and takes the mark away.
	m.showAllPRs()
	// An approval is the review column's ✓, not words before the title.
	if view := strings.Join(m.allPRsBody(130, 30), "\n"); !strings.Contains(view, "◆ check failed: test · changes requested by bob") || strings.Contains(view, "approved by ann") {
		t.Fatalf("list view:\n%s", view)
	}
	if m.prBadge() != "" {
		t.Fatal("the mark should go once the list is opened")
	}
}

// TestPRWatchGonePR: a tab's open PR no longer among yours, merged or
// closed, has the tab asked about at once; a PR still open, or one that
// did not answer, does not.
func TestPRWatchGonePR(t *testing.T) {
	m := testModel(t)
	app := workspace.Repo{Name: "app", Path: "/r/app"}
	pr := forge.PR{Number: 7, Author: "me"}
	tb := m.home().Core.Tabs[1]
	tb.Info = core.TabInfo{At: time.Now(), Wts: []core.WtInfo{{Repo: "/r/app", HasPR: true, Pr: forge.Status{Number: 7, State: "OPEN"}}}}
	m.home().Core.OnPRWatch(prLook([]workspace.Repo{app}, nil, core.PREntry{Repo: app, PR: pr}))
	m.home().Core.OnPRWatch(prLook(nil, []workspace.Repo{app}))
	if tb.Info.StalePR {
		t.Fatal("still open, or not answered: no look asked for")
	}
	m.home().Core.OnPRWatch(prLook([]workspace.Repo{app}, nil))
	if !tb.Info.StalePR || !tb.Info.Stale {
		t.Fatal("a PR gone from the open ones should have its tab looked at")
	}
}

// TestPRWatchChecks covers which failing checks are news: the same check
// failing again after a push is; one cancelled is not.
func TestPRWatchChecks(t *testing.T) {
	m := tabsModel(t)
	yes := true
	m.home().Core.Cfg.PRNotify = &yes
	app := workspace.Repo{Name: "app", Path: "/r/app"}
	pr := forge.PR{Number: 7, Author: "me", Head: "c1", Checks: []forge.Check{{Name: "lint", Status: "FAILURE"}}}
	look := func() { m.home().Core.OnPRWatch(prLook([]workspace.Repo{app}, nil, core.PREntry{Repo: app, PR: pr})) }
	look()

	pr.Head = "c2" // pushed, and lint fails again before the next look
	look()
	if got := newsOf(m); got != "check failed: lint" {
		t.Fatalf("news = %q", got)
	}

	m.home().Core.PRWatch.News = nil
	pr.Head, pr.Checks = "c3", []forge.Check{{Name: "lint", Status: "CANCELLED"}}
	look()
	if got := newsOf(m); got != "" {
		t.Fatalf("a cancelled check is no news: %q", got)
	}
}

// TestPRWatchDropsStaleNews covers news not seen yet that no longer
// holds: a failing check that passes again, one pushed past, a PR merged
// or closed, and the news of a tab that is closed all go, the mark with
// them; a review stands, and a repository that did not answer keeps its
// news.
func TestPRWatchDropsStaleNews(t *testing.T) {
	m := tabsModel(t, state.Tab{Name: "login", Dir: t.TempDir()}, state.Tab{Name: "other", Dir: t.TempDir()})
	yes := true
	m.home().Core.Cfg.PRNotify = &yes
	app := workspace.Repo{Name: "app", Path: "/r/app"}
	pr := forge.PR{Number: 7, Author: "me", Head: "c1", Checks: []forge.Check{{Name: "lint", Status: "SUCCESS"}}}
	look := func(prs ...core.PREntry) { m.home().Core.OnPRWatch(prLook([]workspace.Repo{app}, nil, prs...)) }
	look(core.PREntry{Repo: app, PR: pr})

	pr.Checks[0].Status = "FAILURE"
	look(core.PREntry{Repo: app, PR: pr})
	m.home().Core.OnPRWatch(prLook(nil, []workspace.Repo{app}))
	if got := newsOf(m); got != "check failed: lint" {
		t.Fatalf("news = %q", got)
	}
	pr.Checks[0].Status = "SUCCESS"
	look(core.PREntry{Repo: app, PR: pr})
	if got := newsOf(m); got != "" || m.prBadge() != "" {
		t.Fatalf("a check passing again should take its news away: %q", got)
	}

	pr.Checks[0].Status = "FAILURE"
	look(core.PREntry{Repo: app, PR: pr})
	pr.Head, pr.Checks[0].Status = "c2", "IN_PROGRESS"
	pr.Reviews = []forge.Review{{Author: "ann", State: "APPROVED", SubmittedAt: time.Now()}}
	look(core.PREntry{Repo: app, PR: pr})
	if got := newsOf(m); got != "approved by ann" {
		t.Fatalf("a push past a failing check should take its news away, not a review's: %q", got)
	}

	look()
	if got := newsOf(m); got != "" {
		t.Fatalf("a PR no longer open should take its news away: %q", got)
	}

	m.home().Core.TellPRNews([]state.PRNews{{Key: core.PrKey(app.Path, 8), Repo: "app", Number: 8, What: "approved by ann", Tab: "login"},
		{Key: core.PrKey(app.Path, 9), Repo: "app", Number: 9, What: "approved by ann"}})
	m.closeTab(m.home().Core.Tabs[0], false, false, nil)
	if len(m.home().Core.PRWatch.News) != 1 || m.home().Core.PRWatch.News[0].Number != 9 {
		t.Fatalf("closing a tab should take its news away, and only its: %+v", m.home().Core.PRWatch.News)
	}
}

// TestPRWatchLeavesNonGitHubAlone covers a repository with no GitHub
// remote: it is not asked again for a while, and its error stays listed.
func TestPRWatchLeavesNonGitHubAlone(t *testing.T) {
	m := tabsModel(t)
	local := workspace.Repo{Name: "local", Path: "/r/local"}
	msg := prLook(nil, []workspace.Repo{local})
	msg.NotGitHub[local.Path] = true
	m.home().Core.OnPRWatch(msg)
	if until := m.home().Core.PRWatch.Skip[local.Path]; time.Until(until) < core.NotGitHubFor-time.Minute {
		t.Fatalf("not left alone: %v", until)
	}
	skipped := prLook(nil, nil)
	skipped.Skipped[local.Path] = true
	m.home().Core.OnPRWatch(skipped)
	if !strings.Contains(m.home().Core.PRWatch.Errs[local.Path], "local:") {
		t.Fatalf("errs = %v", m.home().Core.PRWatch.Errs)
	}
}

// TestPRWatchAcrossRestarts covers news that comes while nerdr is not
// running: how things stood is kept in the session, so the first look
// after a start tells of it; and news not seen is kept too.
func TestPRWatchAcrossRestarts(t *testing.T) {
	m := tabsModel(t)
	yes := true
	m.home().Core.Cfg.PRNotify = &yes
	app := workspace.Repo{Name: "app", Path: "/r/app"}
	pr := forge.PR{Number: 7, Author: "me", Head: "c1"}
	m.home().Core.OnPRWatch(prLook([]workspace.Repo{app}, nil, core.PREntry{Repo: app, PR: pr}))

	saved := m.home().Core.SavedPRWatch()
	m2 := tabsModel(t)
	m2.home().Core.Cfg.PRNotify = &yes
	m2.home().Core.LoadPRWatch(saved)
	pr.Reviews = []forge.Review{{Author: "ann", State: "APPROVED", SubmittedAt: time.Now()}}
	m2.home().Core.OnPRWatch(prLook([]workspace.Repo{app}, nil, core.PREntry{Repo: app, PR: pr}))
	if got := newsOf(m2); got != "approved by ann" {
		t.Fatalf("news after a restart = %q", got)
	}

	m3 := tabsModel(t)
	m3.home().Core.LoadPRWatch(m2.home().Core.SavedPRWatch())
	if m3.prBadge() == "" {
		t.Fatal("news not seen should be kept across a restart")
	}
}

// TestPRWatchOff covers pr_notify = false: GitHub is not asked while no
// list of the PRs is shown.
func TestPRWatchOff(t *testing.T) {
	m := tabsModel(t)
	no := false
	m.home().Core.Cfg.PRNotify = &no
	if m.home().Core.TickPRs(time.Now()) != nil {
		t.Fatal("watching while turned off")
	}
}

// TestAllPRsInPanel covers F2's second view: F2 again switches to all your
// PRs and tab back; news marks F2, going there shows all of them with the
// news, and the mark goes. The mark in the bar takes you there too.
func TestAllPRsInPanel(t *testing.T) {
	m := tabsModel(t, state.Tab{ID: "a", Name: "a", Dir: "/w/a"})
	m.panelDlg = true
	app := workspace.Repo{Name: "app", Path: "/r/app"}
	m.home().Core.PRWatch.At = time.Now() // known already: GitHub is not asked
	m.home().Core.PRWatch.Entries = []core.PREntry{{Repo: app, PR: forge.PR{Number: 7, Title: "Fix login"}}}

	m.handleKey(keyMsg("f2"))
	if m.review.AllPRs() {
		t.Fatal("F2 first shows the branch's PR")
	}
	m.handleKey(keyMsg("f2"))
	if !m.panelAllPRs() || m.focus != core.FocusReview {
		t.Fatal("F2 again should show all PRs, with the keyboard")
	}
	if view := strings.Join(m.panelLines(120, 30), "\n"); !strings.Contains(view, "#7") || !strings.Contains(view, "my PRs") {
		t.Fatalf("panel:\n%s", view)
	}
	m.handleKey(keyMsg("tab"))
	if m.review.AllPRs() {
		t.Fatal("tab should go back to the branch's PR")
	}

	// News while on F1: F2 is marked, and going there shows it.
	m.handleKey(keyMsg("f1"))
	m.home().Core.TellPRNews([]state.PRNews{{Key: core.PrKey(app.Path, 7), Repo: "app", Number: 7, What: "approved by ann"}})
	if menu := ansi.Strip(strings.Join(m.railLines(30), "\n")); !strings.Contains(menu, "Git/GitHub ▸◆") {
		t.Fatalf("Git/GitHub, where F2 is, not marked: %s", menu)
	}
	m.handleKey(keyMsg("f2"))
	if !m.review.AllPRs() {
		t.Fatal("F2 with news should show all PRs")
	}
	if view := strings.Join(m.panelLines(140, 30), "\n"); !strings.Contains(ansi.Strip(view), "◆  ") || strings.Contains(view, "approved by ann") || strings.Contains(strings.Split(view, "\n")[1], "◆") {
		t.Fatalf("panel:\n%s", view)
	}
	if m.prBadge() != "" {
		t.Fatal("news seen in the panel should take the mark away")
	}

	// The mark in the bar opens the same view.
	m.handleKey(keyMsg("f1"))
	m.setFocus(core.FocusAgent)
	m.showAllPRs()
	if !m.panelAllPRs() || m.focus != core.FocusReview {
		t.Fatal("the mark should show all PRs in the panel")
	}
}

// TestActingOnPRsFromPanel covers acting on a PR among all yours: f and a
// write the message for the agent of the tab on its branch into that
// tab's messages, not sent, and leave you where you are; enter goes to
// that tab with the panel on the PR. News names the tab.
func TestActingOnPRsFromPanel(t *testing.T) {
	wt := workspace.Worktree{Repo: "/r/app", Path: "/w/login", Branch: "fix/login"}
	m := tabsModel(t,
		state.Tab{ID: "a", Name: "here", Dir: "/w/here"},
		state.Tab{ID: "b", Name: "login", Dir: "/w/login", Worktrees: []workspace.Worktree{wt}},
	)
	m.Active = 0
	m.panelDlg = true
	app := workspace.Repo{Name: "app", Path: "/r/app"}
	m.home().Core.PRWatch.At = time.Now()
	m.home().Core.PRWatch.Entries = []core.PREntry{
		{Repo: app, PR: forge.PR{Number: 7, Branch: "fix/login", Title: "Fix login"}},
		{Repo: app, PR: forge.PR{Number: 9, Branch: "nowhere", Title: "Elsewhere"}},
	}
	m.showAllPRs()
	login := m.home().Core.Tabs[1]

	if m.askAboutPR(true) == nil {
		t.Fatal("f on a PR with a tab should start making the message")
	}
	if m.askAboutPR(true) != nil {
		t.Fatal("a second f while the first is being made should do nothing")
	}
	m.onPRAsk(prAskMsg{t: login, key: core.PrKey(app.Path, 7), what: "fix #7's build", text: "A CI check failed."})
	if len(login.Messages) != 1 || login.Messages[0].Auto {
		t.Fatalf("the message should wait in the tab's F3, not go by itself: %+v", login.Messages)
	}
	if m.Cur().Name != "here" || !m.panelAllPRs() {
		t.Fatal("making the message should leave you where you are")
	}
	if !strings.Contains(m.toastText, "login's F3") {
		t.Fatalf("toast = %q", m.toastText)
	}

	m.prPanel.cursor = 1
	if m.askAboutPR(false) != nil || !strings.Contains(m.toastText, "no tab works on nowhere") {
		t.Fatalf("a PR with no tab: toast %q", m.toastText)
	}

	// login was left on F3: enter still shows the PR there, not F3.
	m.selectTab(1)
	m.handleKey(keyMsg("f3"))
	m.selectTab(0)
	m.showAllPRs()
	m.prPanel.cursor = 0
	m.allPRsKey(keyMsg("enter"))
	if view := strings.Join(m.panelLines(120, 30), "\n"); !strings.Contains(view, "this branch") {
		t.Fatalf("enter should show the PR, not the screen the tab was left on:\n%s", view)
	}
	if m.Cur().Name != "login" || m.review.AllPRs() || m.focus != core.FocusReview {
		t.Fatalf("enter should go to the tab, on its PR: tab %s, all %v, focus %v", m.Cur().Name, m.review.AllPRs(), m.focus)
	}

	m.home().Core.TellPRNews([]state.PRNews{{Key: core.PrKey(app.Path, 7), Repo: "app", Number: 7, What: "approved by ann", Tab: "login"}})
	if !strings.HasPrefix(m.toastText, "login #7: approved by ann") {
		t.Fatalf("news should name the tab: %q", m.toastText)
	}
}

// TestAskRepo covers which repositories the searches let off asking:
// those on a host that answered with none of your PRs open, and those
// with no remote. One on a host whose search failed is asked.
func TestAskRepo(t *testing.T) {
	withPRs := map[string]bool{"acme/nerdr": true, "gitlab.com/grp/sub/app": true}
	searched := func(host string) bool { return host == "github.com" || host == "gitlab.com" }
	for _, c := range []struct {
		names     []string
		elsewhere bool
		want      bool
	}{
		{[]string{"acme/nerdr"}, false, true},
		{[]string{"acme/other"}, false, false},
		{[]string{"me/nerdr-fork", "acme/nerdr"}, false, true}, // a fork with upstream as a remote too
		{[]string{"acme/other"}, true, true},                   // also on a host the search does not cover
		{nil, false, false},                                    // no remote: no PRs
		{[]string{"gitlab.com/grp/sub/app"}, false, true},
		{[]string{"gitlab.com/grp/other"}, false, false},
		{[]string{"git.corp.example/grp/app"}, false, true}, // that host's search failed
	} {
		if got := core.AskRepo(c.names, c.elsewhere, withPRs, searched); got != c.want {
			t.Errorf("askRepo(%v, %v) = %v, want %v", c.names, c.elsewhere, got, c.want)
		}
	}
}

// TestBranchesOnF3: the worktree's PR on F2 has the tab panel's look at
// the branches above it, with its push keys, which work there.
func TestBranchesOnF3(t *testing.T) {
	m := testModel(t)
	m.home().Core.PRWatch.At = time.Now() // known already: GitHub is not asked
	m.handleKey(keyMsg("f2"))
	if !m.panelBranchPR() {
		t.Fatal("F2 should show the branch's PR")
	}
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"c commit", "p push", "P push + open PR"} {
		if !strings.Contains(view, want) {
			t.Fatalf("no %q on F2:\n%s", want, view)
		}
	}
	// The agent's messages are F3's, not F2's.
	for _, gone := range []string{"m message", "w F3 tasks"} {
		if strings.Contains(view, gone) {
			t.Fatalf("%q on F2:\n%s", gone, view)
		}
	}
	m.handleKey(keyMsg("m"))
	if _, ok := m.dialog.(*messageDialog); ok {
		t.Fatal("m on F2 should not open a message")
	}
}

// TestBranchLinesLeaveShownPR: F2 draws the PR of the worktree the panel
// shows below its keys, so the branches above leave it out; the others'
// PRs, and the tab panel, keep theirs.
func TestBranchLinesLeaveShownPR(t *testing.T) {
	m := testModel(t)
	tb := m.Cur()
	tb.Worktrees = []workspace.Worktree{{Repo: "/r/a", Path: "/w/a", Branch: "x"}, {Repo: "/r/b", Path: "/w/b", Branch: "x"}}
	tb.Info = core.TabInfo{At: time.Now(), Wts: []core.WtInfo{
		{HasPR: true, Pr: forge.Status{Number: 3, State: "OPEN"}},
		{HasPR: true, Pr: forge.Status{Number: 4, State: "OPEN"}},
	}}
	p := &tabPanel{t: tb}
	f2 := strings.Join(p.branchLines(m, "/w/a/"), "\n")
	if strings.Contains(f2, "PR #3") || !strings.Contains(f2, "PR #4") {
		t.Errorf("F2 should leave out only the shown worktree's PR:\n%s", f2)
	}
	all := strings.Join(p.branchLines(m, ""), "\n")
	if !strings.Contains(all, "PR #3") || !strings.Contains(all, "PR #4") {
		t.Errorf("the tab panel should show every PR:\n%s", all)
	}
}

// TestIssuesOnF3: F2's third view is the issues, which tab goes on from,
// round to the branch's PR; esc gives the agent the keyboard.
func TestIssuesOnF3(t *testing.T) {
	m := testModel(t)
	m.home().Core.PRWatch.At = time.Now() // known already: GitHub is not asked
	m.home().Core.IssueWatch.At = time.Now()
	m.handleKey(keyMsg("f2"))
	m.handleKey(keyMsg("f2"))
	if !m.review.AllPRs() {
		t.Fatal("F2 again should show all your PRs")
	}
	m.handleKey(keyMsg("tab"))
	if !m.panelIssues() {
		t.Fatal("tab should go on to the issues")
	}
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "issues assigned to me") || !strings.Contains(view, "a all open") {
		t.Fatalf("no issues on F2:\n%s", view)
	}
	m.handleKey(keyMsg("tab"))
	if !m.panelBranchPR() {
		t.Fatal("tab on the issues should go round to the branch's PR")
	}
	m.handleKey(keyMsg("shift+tab"))
	if !m.panelIssues() {
		t.Fatal("shift+tab should go back to the issues")
	}
	// The arrows switch views as tab and shift+tab do, in all three.
	m.handleKey(keyMsg("right"))
	if !m.panelBranchPR() {
		t.Fatal("→ on the issues should go round to the branch's PR")
	}
	m.handleKey(keyMsg("left"))
	if !m.panelIssues() {
		t.Fatal("← on the branch's PR should go back to the issues")
	}
	m.handleKey(keyMsg("left"))
	if !m.panelAllPRs() {
		t.Fatal("← on the issues should go back to all your PRs")
	}
	m.handleKey(keyMsg("right"))
	if !m.panelIssues() {
		t.Fatal("→ on all your PRs should go on to the issues")
	}
	m.handleKey(keyMsg("esc"))
	if m.focus != core.FocusAgent {
		t.Fatal("esc should give the agent the keyboard")
	}
}

// TestF3ListsTheReposBranches: a tab on several repositories has a row for
// each branch in F2, the one whose PR is drawn below marked. ] goes on to
// another; ↑ goes up to the list, where ↑ ↓ pick one, and ↓ past the last
// or enter go back down to the conversation.
func TestF3ListsTheReposBranches(t *testing.T) {
	m := testModel(t)
	m.home().Core.PRWatch.At = time.Now()
	m.home().Core.IssueWatch.At = time.Now()
	tb := m.Cur()
	a, b := t.TempDir(), t.TempDir()
	tb.Worktrees = []workspace.Worktree{{Repo: "/r/front", Path: a, Branch: "x"}, {Repo: "/r/back", Path: b, Branch: "y"}}
	tb.Info = core.TabInfo{At: time.Now(), Wts: []core.WtInfo{
		{HasPR: true, Pr: forge.Status{Number: 3, State: "OPEN"}},
		{},
	}}
	m.pinReview()
	m.handleKey(keyMsg("f2"))
	if !m.panelBranchPR() {
		t.Fatal("F2 should show the branch's PR")
	}
	p := m.curBranchPanel()
	list := ansi.Strip(strings.Join(p.branchList(m, a), "\n"))
	if !strings.Contains(list, "▸ front") || !strings.Contains(list, "#3 open") || !strings.Contains(list, "  back") {
		t.Fatalf("a row for each branch, the shown one marked:\n%s", list)
	}
	if m.review.PinIdx() != 0 {
		t.Fatalf("shows %d, not the first", m.review.PinIdx())
	}
	m.handleKey(keyMsg("]"))
	if m.review.PinIdx() != 1 {
		t.Fatal("] should show the next repository's PR")
	}
	m.handleKey(keyMsg("["))
	m.handleKey(keyMsg("right"))
	if !m.panelAllPRs() {
		t.Fatal("→ should go to the next view with several repositories too")
	}
	m.handleKey(keyMsg("left"))
	if !m.panelBranchPR() {
		t.Fatal("← should go back to the branch's PR")
	}
	m.handleKey(keyMsg("up"))
	if !m.review.OnRepoList() {
		t.Fatal("↑ should go up to the list of repositories")
	}
	// The arrows are the views' from the list too, and straight from the PR.
	m.handleKey(keyMsg("left"))
	if !m.panelIssues() {
		t.Fatal("← on the list of repositories should go to the issues")
	}
	m.handleKey(keyMsg("right"))
	m.handleKey(keyMsg("down"))
	m.handleKey(keyMsg("down"))
	if m.review.OnRepoList() {
		t.Fatal("↓ from the last repository should leave the list")
	}
	m.handleKey(keyMsg("left"))
	if !m.panelIssues() || m.review.OnRepoList() {
		t.Fatal("← on the PR should go to the issues, not the list of repositories")
	}
	m.handleKey(keyMsg("right"))
	m.handleKey(keyMsg("["))
	m.handleKey(keyMsg("up"))
	if v := ansi.Strip(m.View().Content); !strings.Contains(v, "↑↓ repository · enter comments") {
		t.Fatalf("no hint for the list:\n%s", v)
	}
	m.handleKey(keyMsg("down"))
	if m.review.PinIdx() != 1 || !m.review.OnRepoList() {
		t.Fatal("↓ on the list should show the next repository's PR")
	}
	m.handleKey(keyMsg("up"))
	if m.review.PinIdx() != 0 {
		t.Fatal("↑ on the list should show the previous repository's PR")
	}
	m.handleKey(keyMsg("down"))
	m.handleKey(keyMsg("down"))
	if m.review.PinIdx() != 1 || m.review.OnRepoList() {
		t.Fatal("↓ from the last repository should go down to the conversation")
	}
	m.handleKey(keyMsg("up"))
	if !m.review.OnRepoList() {
		t.Fatal("↑ from the first block should go back up to the list")
	}
	m.handleKey(keyMsg("enter"))
	if m.review.OnRepoList() || m.review.PinIdx() != 1 {
		t.Fatal("enter on the list should go down to the shown repository's conversation")
	}
}

// TestEveryonesPRsInPanel covers a among all your PRs: everyone's open
// PRs in the repositories, those your review is asked for marked and
// first, with who opened each; a again goes back to yours. A fork's PR
// shows the fork's owner, and enter offers to fetch it rather than make a
// branch of its name.
func TestEveryonesPRsInPanel(t *testing.T) {
	m := tabsModel(t, state.Tab{ID: "a", Name: "a", Dir: "/w/a"})
	m.panelDlg = true
	app := workspace.Repo{Name: "app", Path: "/r/app"}
	m.home().Core.PRWatch.At = time.Now()
	m.home().Core.PRWatch.Entries = []core.PREntry{{Repo: app, PR: forge.PR{Number: 7, Title: "Mine", Author: "me"}}}
	now := time.Now()
	m.home().Core.PRAll.Repos = map[string]core.RepoPRs{app.Path: {At: now, Names: []string{"acme/app"}, Entries: []core.PREntry{
		{Repo: app, PR: forge.PR{Number: 7, Title: "Mine", Author: "me", Branch: "mine", UpdatedAt: now}},
		{Repo: app, PR: forge.PR{Number: 8, Title: "Theirs", Author: "ann", Branch: "theirs", UpdatedAt: now.Add(-time.Hour)}},
		{Repo: app, PR: forge.PR{Number: 9, Title: "Forked", Author: "bob", Branch: "main", Fork: "bob", UpdatedAt: now.Add(-2 * time.Hour)}},
	}}}
	m.home().Core.PRAll.Asked = map[string]bool{forge.RequestKey("Acme/App", 9): true}

	m.handleKey(keyMsg("f2"))
	m.handleKey(keyMsg("f2"))
	if !m.panelAllPRs() {
		t.Fatal("F2 again should show your PRs")
	}
	m.handleKey(keyMsg("a"))
	m.home().Core.PRAll.Busy = false // as if GitHub had answered
	m.applyPRs()
	d := m.prPanel
	if !d.all || len(d.entries) != 3 || d.entries[0].PR.Number != 9 || !d.entries[0].Asked {
		t.Fatalf("everyone's, the one asking your review first: %+v", d.entries)
	}
	view := ansi.Strip(strings.Join(m.panelLines(160, 30), "\n"))
	for _, want := range []string{"all open pull requests (3, 1 asking your review)", "● review asked", "bob:main", "ann", "#8"} {
		if !strings.Contains(view, want) {
			t.Fatalf("no %q in:\n%s", want, view)
		}
	}

	d.cursor = 0
	replies(m, m.handleKey(keyMsg("enter")))
	c, ok := m.dialog.(*confirm)
	if !ok || !strings.Contains(strings.Join(c.lines, " "), "fork") || !strings.Contains(strings.Join(c.lines, " "), "pr-9-main") {
		t.Fatalf("enter on a fork's PR should offer to fetch it: %#v", m.dialog)
	}
	m.dialog = nil

	m.handleKey(keyMsg("a"))
	if d.all || len(d.entries) != 1 || d.entries[0].PR.Number != 7 {
		t.Fatalf("a again should show only yours: %+v", d.entries)
	}
}

// TestPRListSaysWhatItIs covers the line above the list: whose pull
// requests, and in how many repositories under which folders — with
// everyone's, many more than one works in.
func TestPRListSaysWhatItIs(t *testing.T) {
	m := testModel(t)
	home, _ := os.UserHomeDir()
	m.home().Core.Root = filepath.Join(home, "develop")
	m.home().Core.Cfg.RepoDirs = []string{"/srv/repos"}
	m.home().Core.PRWatch.Repos = map[string]bool{"/a": true}
	m.home().Core.PRAll.Repos = map[string]core.RepoPRs{"/a": {}, "/b": {}, "/c": {}}
	if got := ansi.Strip(m.prScope(false)); got != "Your open pull requests · in 1 repository under ~/develop, /srv/repos" {
		t.Fatalf("mine: %q", got)
	}
	if got := ansi.Strip(m.prScope(true)); got != "Everyone's open pull requests · in 3 repositories under ~/develop, /srv/repos" {
		t.Fatalf("all: %q", got)
	}
	m.showAllPRs()
	if view := ansi.Strip(strings.Join(m.allPRsBody(130, 30), "\n")); !strings.Contains(view, "Your open pull requests") {
		t.Fatalf("the list says what it is:\n%s", view)
	}
}

// esc leaves F2's branch view for the agent, as q does.
func TestEscLeavesBranchPR(t *testing.T) {
	m := testModel(t)
	m.home().Core.PRWatch.At = time.Now()
	m.handleKey(keyMsg("f2"))
	if !m.panelBranchPR() || m.focus != core.FocusReview {
		t.Fatal("F2 should show the branch's PR, with the keyboard")
	}
	rm, cmd := m.review.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.review = rm.(review.Model)
	if cmd == nil {
		t.Fatal("esc on F2's branch view did nothing")
	}
	if _, ok := cmd().(review.LeaveMsg); !ok {
		t.Fatal("esc on F2's branch view should leave it")
	}
}

// TestReviewAskedByHost: the pull requests your review is asked for are
// kept by host. A host whose search failed keeps its marks, and a look
// with no host answering keeps them all.
func TestReviewAskedByHost(t *testing.T) {
	m := tabsModel(t)
	c := &m.home().Core
	c.OnPRAll(core.PRAllMsg{Asked: map[string]bool{"acme/app#1": true, "gitlab.com/grp/app#2": true},
		AskedHosts: []string{"github.com", "gitlab.com"}})
	c.OnPRAll(core.PRAllMsg{Asked: map[string]bool{"acme/app#3": true}, AskedHosts: []string{"github.com"},
		AskedErr: "review requests: gitlab.com: glab timed out"})
	a := c.PRAll.Asked
	if a["acme/app#1"] || !a["acme/app#3"] || !a["gitlab.com/grp/app#2"] {
		t.Fatalf("asked: %v", a)
	}
	c.OnPRAll(core.PRAllMsg{AskedErr: "review requests: no host answered"})
	if len(c.PRAll.Asked) != 2 {
		t.Fatalf("a look with no answer should keep the marks: %v", c.PRAll.Asked)
	}
}

// A repository whose service does not answer keeps its rows in the list
// of everyone's pull requests, with why they are not newer; another's are
// taken as it answers.
func TestRepoPRsKeptOnFailure(t *testing.T) {
	m := tabsModel(t)
	c := &m.home().Core
	row := func(n int) []core.PREntry { return []core.PREntry{{PR: forge.PR{Number: n}}} }
	c.OnPRAll(core.PRAllMsg{Repos: map[string]core.RepoPRs{"/r/gl": {Entries: row(1)}, "/r/gh": {Entries: row(2)}}})
	c.OnPRAll(core.PRAllMsg{Repos: map[string]core.RepoPRs{"/r/gl": {Err: "app: glab timed out"}, "/r/gh": {Entries: row(3)}}})
	gl, gh := c.PRAll.Repos["/r/gl"], c.PRAll.Repos["/r/gh"]
	if len(gl.Entries) != 1 || gl.Entries[0].PR.Number != 1 || gl.Err == "" {
		t.Fatalf("the failed one: %+v", gl)
	}
	if len(gh.Entries) != 1 || gh.Entries[0].PR.Number != 3 {
		t.Fatalf("the other: %+v", gh)
	}
}

// News of a merge request names it !12, as GitLab does; news kept from
// before there was GitLab, with no kind, is GitHub's #12.
func TestPrNewsLabelByKind(t *testing.T) {
	if got := core.PrNewsLabel(state.PRNews{Repo: "lab", Number: 12, Kind: string(forge.GitLab)}); got != "lab !12" {
		t.Errorf("gitlab: %q", got)
	}
	if got := core.PrNewsLabel(state.PRNews{Tab: "fix", Number: 12}); got != "fix #12" {
		t.Errorf("github: %q", got)
	}
}
