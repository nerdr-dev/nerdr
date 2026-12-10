package app

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/codereview"
	"github.com/nerdr-dev/nerdr/internal/config"
	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/hooks"
	"github.com/nerdr-dev/nerdr/internal/state"
	"github.com/nerdr-dev/nerdr/internal/term"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// TestReviewPaneOffersAgents: a review pane opened from the agent's lists
// the agents to review with, the config's choice first, and starts one;
// esc closes it, the keyboard back with the agent.
func TestReviewPaneOffersAgents(t *testing.T) {
	m := testModel(t)
	tb := m.Cur()
	m.runCommand("t r")
	p := m.focused(tb)
	if p.Kind != core.PaneReview || p.Of != tb || m.focus != core.FocusAgent {
		t.Fatalf("t r should open a review pane with the keyboard: %+v", p)
	}
	view := ansi.Strip(m.View().Content)
	first := string(m.reviewKinds(tb)[0])
	if first == "" || !strings.Contains(view, "Review claude's work") || !strings.Contains(view, "1  "+first) {
		t.Fatalf("the pane should list the agents, %s first:\n%s", first, view)
	}
	if m.handleKey(keyMsg("1")) == nil {
		t.Fatal("1 should start a review with the first agent")
	}
	m.handleKey(keyMsg("esc"))
	if len(tb.Panes()) != 1 || m.focused(tb).A != tb {
		t.Fatal("esc should close the pane, the keyboard back with the agent")
	}
}

// TestReviewPaneSaysNothingToReview: a review pane opened with no changes
// says so before a reviewer is picked, until a look finds some.
func TestReviewPaneSaysNothingToReview(t *testing.T) {
	m := testModel(t)
	tb := m.Cur()
	tb.Dir, tb.Worktrees = testRepo(t), nil
	m.runCommand("t r")
	p := m.focused(tb)
	look := func() string {
		m.home().Core.OnTree(m.home().Core.LookAtTree(tb, core.TreePane, core.Reviewer{})().(core.TreeMsg))
		return ansi.Strip(strings.Join(m.reviewPaneLines(tb, p, 100, 30), "\n"))
	}
	if v := look(); !strings.Contains(v, "Nothing to review") || tb.Review != nil {
		t.Fatalf("should say there is nothing to review:\n%s", v)
	}
	writeRepoFile(t, tb.Dir, "a.txt", "two\n")
	if v := look(); strings.Contains(v, "Nothing to review") || tb.Review != nil {
		t.Fatalf("there is something to review now:\n%s", v)
	}
}

// TestReviewPaneNeedsAnAgent: a review is of an agent's work: from a
// terminal there is none to review.
func TestReviewPaneNeedsAnAgent(t *testing.T) {
	m := testModel(t)
	tb := m.Cur()
	m.home().Core.AddPane(tb, &core.PaneTab{Kind: core.PaneShell}, false)
	m.runCommand("t r")
	if len(tb.Panes()) != 2 || !strings.Contains(m.toastText, "agent's pane") {
		t.Fatalf("no review pane from a terminal: %d panes, toast %q", len(tb.Panes()), m.toastText)
	}
}

// TestReviewPaneShowsTheReviewer: while a review goes on its pane shows
// the reviewer below how it stands, gives it the keyboard, sizes it to
// fit, + reviewer opens another pane to pick one more, and its button
// stops the review.
func TestReviewPaneShowsTheReviewer(t *testing.T) {
	m := testModel(t)
	tb := m.Cur()
	pane, err := term.Start([]string{"sh", "-c", "echo looking-at-the-diff; cat"}, t.TempDir(), nil, 40, 10, func() {})
	if err != nil {
		t.Fatal(err)
	}
	r := &core.Tab{AgentState: core.Agent{Tab: state.Tab{ID: tb.ID + "-review", Name: tb.Name + " · review", Agent: "codex"}, Pane: pane}, ReviewOf: tb}
	tb.Review = &core.ReviewRun{Seats: []*core.Seat{{R: r}}, Round: 1, Rounds: 2}
	p := m.home().Core.ReviewPaneFor(tb, r)
	if m.focused(tb) == p {
		t.Fatal("a review that started by itself should leave the keyboard where it was")
	}
	m.goToPane(tb, p)
	if m.keyPane() != pane {
		t.Fatal("the reviewer's pane should give it the keyboard")
	}
	w, h := m.tabSize(r)
	if _, _, pw, ph := m.paneRect(tb, p); w != pw || h != ph {
		t.Fatalf("the reviewer is sized %d×%d, its pane has room for %d×%d", w, h, pw, ph)
	}
	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(ansi.Strip(m.View().Content), "looking-at-the-diff") {
		if time.Now().After(deadline) {
			t.Fatalf("the reviewer's screen is not shown:\n%s", ansi.Strip(m.View().Content))
		}
		time.Sleep(20 * time.Millisecond)
	}
	clickOn(t, m, "+ reviewer", tea.MouseLeft)
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "beside code") || strings.Contains(view, "  codex ·") || m.keyPane() != nil {
		t.Fatalf("+ reviewer should list the other agents, with the keyboard:\n%s", view)
	}
	m.handleKey(keyMsg("esc"))
	if m.keyPane() != pane {
		t.Fatal("esc should go back to the reviewer")
	}
	clickOn(t, m, "stop the review", tea.MouseLeft)
	if tb.Review != nil || len(tb.Panes()) != 1 {
		t.Fatalf("the button should stop the review and close its pane: %d panes", len(tb.Panes()))
	}
}

// TestReviewersSideBySide: with two reviewers, a round ends when both
// have sent their review; the findings go to the agent in one message, the
// one that approved is let go, and the other looks again at the fixes.
func TestReviewersSideBySide(t *testing.T) {
	m := testModel(t)
	tb := m.Cur()
	reviewer := func(k agents.Kind) *core.Tab {
		r := &core.Tab{AgentState: core.Agent{Tab: state.Tab{ID: tb.ID + "-review-" + string(k), Agent: k}}, ReviewOf: tb}
		r.HookKey()
		return r
	}
	codex, gemini := reviewer("codex"), reviewer("gemini")
	tb.Review = &core.ReviewRun{Seats: []*core.Seat{{R: codex}, {R: gemini}}, Round: 1, Rounds: 2, Tree: "t1"}
	held := len(tb.Messages)

	m.home().Core.OnReview(hooks.Report{Pane: codex.HookID, Review: &codereview.Result{Verdict: codereview.Changes, Summary: "c",
		Findings: []codereview.Finding{{File: "a.go", Severity: codereview.High, Text: "wrong"}}}})
	if tb.Review.Phase != core.Reviewing || len(tb.Messages) != held {
		t.Fatal("the round should wait for gemini's review")
	}
	if line := m.reviewLine(tb); !strings.Contains(line, "codex: 1 finding") || !strings.Contains(line, "gemini") {
		t.Fatalf("the line should say how each stands: %s", line)
	}
	queued := tb.Messages
	tb.Messages = nil
	if line := m.reviewLine(tb); strings.Contains(line, "wait for the review") {
		t.Fatalf("with no messages, none wait: %s", line)
	}
	tb.Messages = []state.Message{{Text: "later"}}
	if line := m.reviewLine(tb); !strings.Contains(line, "messages in "+m.screenKey(3)+" wait for the review") {
		t.Fatalf("the line should say the messages wait for the review: %s", line)
	}
	tb.Messages = queued

	m.home().Core.OnReview(hooks.Report{Pane: gemini.HookID, Review: &codereview.Result{Verdict: codereview.Approve, Summary: "fine"}})
	run := tb.Review
	if run == nil || run.Phase != core.Fixing || len(run.Seats) != 1 || run.Seats[0].R != codex {
		t.Fatalf("codex's findings should be with the agent, and gemini let go: %+v", run)
	}
	if len(tb.Messages) != held+1 || !strings.Contains(tb.Messages[0].Text, "codex reviewed your change") {
		t.Fatalf("one message with codex's findings should go to the agent: %+v", tb.Messages)
	}
	if line := m.reviewLine(tb); !strings.Contains(line, "gemini: approved") {
		t.Fatalf("the line should keep gemini's approval: %s", line)
	}

	tb.Messages = tb.Messages[1:] // sent
	m.home().Core.OnTree(core.TreeMsg{T: tb, Why: core.TreeFixed, Tree: "t2"})
	if run.Round != 2 || run.Phase != core.Reviewing || len(codex.Messages) != 1 || len(gemini.Messages) != 0 {
		t.Fatalf("only codex should review again, in round 2: round %d, %d, %d", run.Round, len(codex.Messages), len(gemini.Messages))
	}
}

// TestReviewerLeavesTheRound: a reviewer that stops before it sends a
// review leaves the others to end the round.
func TestReviewerLeavesTheRound(t *testing.T) {
	m := testModel(t)
	tb := m.Cur()
	codex := &core.Tab{AgentState: core.Agent{Tab: state.Tab{ID: "x-codex", Agent: "codex"}}, ReviewOf: tb}
	gemini := &core.Tab{AgentState: core.Agent{Tab: state.Tab{ID: "x-gemini", Agent: "gemini"}}, ReviewOf: tb}
	ok := &codereview.Result{Verdict: codereview.Approve, Summary: "fine"}
	tb.Review = &core.ReviewRun{Seats: []*core.Seat{{R: codex, Res: ok}, {R: gemini}}, Round: 1, Rounds: 2}
	m.home().Core.DropReviewer(tb, gemini, "gemini stopped", false)
	if tb.Review != nil || !strings.Contains(tb.ReviewBrief, "codex: approved") {
		t.Fatalf("with gemini gone codex's approval should end the review: %+v, %q", tb.Review, tb.ReviewBrief)
	}
}

// TestRoundsInAReviewPane covers choosing the rounds in a review pane: -
// and + change them, in the config file too, from 1 to maxRounds, and a
// review going on never below the round it is in.
func TestRoundsInAReviewPane(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := testModel(t)
	m.home().Core.Cfg.Review.Rounds = 2
	tb := m.Cur()
	m.runCommand("t r")
	p := m.focused(tb)
	settle(m, m.handleKey(keyMsg("+")))
	if m.home().Core.Cfg.Review.Rounds != 3 {
		t.Fatalf("+ gives %d rounds", m.home().Core.Cfg.Review.Rounds)
	}
	if c, err := config.Load(); err != nil || c.Review.Rounds != 3 {
		t.Fatalf("saved %d rounds (%v)", c.Review.Rounds, err)
	}
	if v := ansi.Strip(strings.Join(m.reviewPaneLines(tb, p, 100, 30), "\n")); !strings.Contains(v, "Rounds:  −  3  + ") {
		t.Fatalf("the pane shows the rounds: %q", v)
	}
	for range 20 {
		m.handleKey(keyMsg("-"))
	}
	if m.home().Core.Cfg.Review.Rounds != 1 {
		t.Fatalf("down to %d rounds", m.home().Core.Cfg.Review.Rounds)
	}
	for range 20 {
		m.handleKey(keyMsg("right"))
	}
	if m.home().Core.Cfg.Review.Rounds != maxRounds {
		t.Fatalf("up to %d rounds", m.home().Core.Cfg.Review.Rounds)
	}

	tb.Review = &core.ReviewRun{Round: 2, Rounds: 3}
	m.setRounds(tb, -1)
	m.setRounds(tb, -1)
	if tb.Review.Rounds != 2 {
		t.Fatalf("a review in round 2 has %d rounds", tb.Review.Rounds)
	}
}

// TestReviewDoneAsks: a review that ends a round with findings for the user
// to send asks, in the tab, whether to send them now or keep them in F3 —
// at once in the tab shown, and in another tab when the user comes back to
// it.
func TestReviewDoneAsks(t *testing.T) {
	m := testModel(t)
	tb := m.Cur()
	other := &core.Tab{AgentState: core.Agent{Tab: state.Tab{ID: "other", Name: "other", Agent: agents.Claude}}}
	m.home().Core.Tabs = append(m.home().Core.Tabs, other)
	codex := &core.Tab{AgentState: core.Agent{Tab: state.Tab{ID: tb.ID + "-review-codex", Agent: "codex"}}, ReviewOf: tb}
	codex.HookKey()
	changes := &codereview.Result{Verdict: codereview.Changes, Summary: "c",
		Findings: []codereview.Finding{{File: "a.go", Severity: codereview.High, Text: "wrong"}}}

	m.Active = m.home().Core.TabIndex(other)
	tb.Review = &core.ReviewRun{Seats: []*core.Seat{{R: codex}}, Round: 1, Rounds: 2, Tree: "t1"}
	m.home().Core.OnReview(hooks.Report{Pane: codex.HookID, Review: changes})
	m.askReviewDone()
	if m.dialog != nil {
		t.Fatal("the review of a tab not shown should not ask yet")
	}
	m.Active = m.home().Core.TabIndex(tb)
	m.askReviewDone()
	rd, ok := m.dialog.(*reviewDoneDialog)
	if !ok || !rd.asks() {
		t.Fatalf("coming back to the tab should ask: %#v", m.dialog)
	}
	if v := ansi.Strip(rd.view(m, 120, 40)); !strings.Contains(v, "Review of") || !strings.Contains(v, "codex 1 finding (1 high)") {
		t.Fatalf("the dialog should say what the reviewer found:\n%s", v)
	}
	rd.key(m, keyMsg("1"))
	run := tb.Review
	if i := tb.FindMessage(run.FixMsg); i < 0 || !tb.Messages[i].Auto {
		t.Fatalf("1 should send the findings, as the review still knows them: %+v", tb.Messages)
	}
	if line := m.reviewLine(tb); !strings.Contains(line, "is on it") {
		t.Fatalf("the line should say the agent has them: %s", line)
	}
	m.dialog = nil
	m.askReviewDone()
	if m.dialog != nil {
		t.Fatal("asked once only")
	}

	// The last round's findings wait in F3 with the review over; the brief
	// it leaves does not say they are there, since they will not stay.
	tb.Messages = nil
	m.home().Core.OnTree(core.TreeMsg{T: tb, Why: core.TreeFixed, Tree: "t2"})
	m.home().Core.OnReview(hooks.Report{Pane: codex.HookID, Review: changes})
	if tb.Review != nil || strings.Contains(tb.ReviewBrief, "F3") {
		t.Fatalf("the review should be over, its brief not pointing at F3: %q", tb.ReviewBrief)
	}
	m.askReviewDone()
	rd, ok = m.dialog.(*reviewDoneDialog)
	if !ok {
		t.Fatal("the last round should ask too")
	}
	rd.key(m, keyMsg("2"))
	if len(tb.Messages) != 1 || tb.Messages[0].Auto {
		t.Fatalf("2 should keep the findings in F3: %+v", tb.Messages)
	}
}

// TestReviewDoneWaitsForTheWalk: walking the tabs with the prefix, the
// tab of a review that is done is only passed, and the enter that ends
// the walk there does not answer the question unseen: it is asked once
// the walk is over. The review of a tab's second agent asks too.
func TestReviewDoneWaitsForTheWalk(t *testing.T) {
	m := testModel(t)
	tb := m.Cur()
	other := &core.Tab{AgentState: core.Agent{Tab: tb.Tab}} // in the same repository, so a number walks to tb
	other.ID, other.Name, other.Messages = "other", "other", nil
	m.home().Core.Tabs = append(m.home().Core.Tabs, other)
	codex := &core.Tab{AgentState: core.Agent{Tab: state.Tab{ID: tb.ID + "-review-codex", Agent: "codex"}}, ReviewOf: tb}
	codex.HookKey()
	remarks := &codereview.Result{Verdict: codereview.Approve, Summary: "ok",
		Findings: []codereview.Finding{{File: "a.go", Severity: codereview.Low, Text: "nit"}}}

	m.Active = m.home().Core.TabIndex(other)
	tb.Review = &core.ReviewRun{Seats: []*core.Seat{{R: codex}}, Round: 1, Rounds: 1, Tree: "t1"}
	m.home().Core.OnReview(hooks.Report{Pane: codex.HookID, Review: remarks})
	if tb.Review != nil || tb.ReviewDone == nil {
		t.Fatalf("approval with remarks should end the review and leave them to ask about")
	}
	m.Active = m.home().Core.TabIndex(tb)
	n := slices.Index(m.home().Core.GroupTabs(m.curGroup()), m.Active) + 1
	m.Active = m.home().Core.TabIndex(other)
	m.startPrefix()
	m.Update(keyMsg(strconv.Itoa(n)))
	if m.Cur() != tb || !m.prefix {
		t.Fatalf("walked to tab %d, prefix %v", m.Active, m.prefix)
	}
	if m.dialog != nil {
		t.Fatal("asked while walking")
	}
	if v := ansi.Strip(m.draw()); !strings.Contains(v, "Review of "+tb.Name+" done") || !strings.Contains(v, "enter: open") {
		t.Fatalf("the walk should show the review it passes, without asking:\n%s", v)
	}
	if !strings.Contains(ansi.Strip(m.tabBar()), "✓") {
		t.Fatalf("the tab's entry should be marked: %s", ansi.Strip(m.tabBar()))
	}
	m.sideBar = true
	if v := ansi.Strip(m.draw()); !strings.Contains(v, "Review of "+tb.Name+" done") || !strings.Contains(strings.Join(m.tabList(30, 10, false), "\n"), "✓") {
		t.Fatalf("with the sidebar too, the walk should show the review and mark its entry:\n%s", v)
	}
	if !strings.Contains(ansi.Strip(strings.Join(m.tabList(railW, 10, true), "\n")), "✓") {
		t.Fatal("the small sidebar should mark the entry too")
	}
	m.sideBar = false
	m.Update(keyMsg("enter"))
	if _, ok := m.dialog.(*reviewDoneDialog); !ok {
		t.Fatalf("the walk over, it should ask: %#v", m.dialog)
	}
	if len(tb.Messages) != 1 || tb.Messages[0].Auto {
		t.Fatalf("the enter that ended the walk sent the remarks: %+v", tb.Messages)
	}
	if strings.Contains(ansi.Strip(m.tabBar()), "✓") {
		t.Fatal("the mark should go once the review is told of")
	}

	m.dialog = nil
	second := &core.Tab{AgentState: core.Agent{Tab: state.Tab{ID: "second", Name: tb.Name, Agent: "codex"}}}
	tb.PaneList = append(tb.Panes(), &core.PaneTab{Kind: core.PaneAgent, A: second})
	second.ReviewDone = &state.ReviewDone{Brief: "b", Msg: state.Message{Text: "fix"}}
	second.Messages = []state.Message{{Text: "fix"}}
	// The first agent's review, its findings gone from F3, does not hide
	// the second's.
	tb.ReviewDone = &state.ReviewDone{Brief: "a", Msg: state.Message{Text: "gone"}}
	if a, _ := tb.ReviewToTell(); a != second || !strings.Contains(ansi.Strip(m.tabBar()), "⚑") {
		t.Fatalf("the second agent's review should be shown and marked, not %v", a)
	}
	m.askReviewDone()
	if rd, ok := m.dialog.(*reviewDoneDialog); !ok || !strings.Contains(ansi.Strip(rd.view(m, 120, 40)), "Send them to codex") {
		t.Fatalf("the second agent's review should ask: %#v", m.dialog)
	}
	if tb.ReviewDone != nil {
		t.Fatal("the first agent's review, its findings gone, should be dropped")
	}
}

// TestReviewLineSaysF4WhileTheFindingsWait: once a review is over, rev:
// says the findings are in F3 only while they are, a brief kept by an
// older nerdr that says so included.
func TestReviewLineSaysF4WhileTheFindingsWait(t *testing.T) {
	m := testModel(t)
	tb := m.Cur()
	tb.ReviewBrief = "codex: 3 findings after 2 rounds · findings in F3"
	fix := codereview.FixPrompt([]codereview.Review{{Agent: "codex", Result: codereview.Result{Summary: "s"}}}, 2, 2)
	tb.Messages = []state.Message{{Text: fix}}
	if line := m.reviewLine(tb); !strings.Contains(line, "findings in") || strings.Count(line, "findings in") != 1 {
		t.Fatalf("the findings wait: %q", line)
	}
	tb.Messages = nil // sent before nerdr kept that it was
	if line := m.reviewLine(tb); line != "codex: 3 findings after 2 rounds" {
		t.Fatalf("the findings are sent: %q", line)
	}
}

// TestReviewLineGoesWhenTheFindingsAreDone: findings sent from F3 are
// said to be, and the brief goes once the agent's turn on them ends.
func TestReviewLineGoesWhenTheFindingsAreDone(t *testing.T) {
	m := testModel(t)
	tb := m.Cur()
	tb.ReviewBrief = "codex: 3 findings after 1 round"
	fix := codereview.FixPrompt([]codereview.Review{{Agent: "codex", Result: codereview.Result{Summary: "s"}}}, 1, 1)
	tb.Messages = []state.Message{{Text: fix, Auto: true}}
	if line := m.reviewLine(tb); line != "codex: 3 findings after 1 round · sent to claude" {
		t.Fatalf("set to go: %q", line)
	}
	m.home().Core.FindingsDone(tb)
	if tb.ReviewBrief == "" {
		t.Fatal("the brief stays while the findings have not gone in")
	}
	tb.Messages, tb.FindingsSent = nil, true // typed in: see deliverQueue
	if line := m.reviewLine(tb); !strings.HasSuffix(line, " · sent to claude") {
		t.Fatalf("being worked on: %q", line)
	}
	m.home().Core.FindingsDone(tb)
	if tb.ReviewBrief != "" || tb.FindingsSent || m.reviewLine(tb) != "" {
		t.Fatalf("after the turn on them: %q, sent %v", tb.ReviewBrief, tb.FindingsSent)
	}
}

// TestTabLightCountsItsReviewers: a tab's light in the bars is its
// agent's raised by its reviewers': red over yellow over green.
func TestTabLightCountsItsReviewers(t *testing.T) {
	tb := &core.Tab{AgentState: core.Agent{Light: core.StDone}}
	a, b := &core.Tab{AgentState: core.Agent{Light: core.StIdle}, ReviewOf: tb}, &core.Tab{AgentState: core.Agent{Light: core.StIdle}, ReviewOf: tb}
	tb.Review = &core.ReviewRun{Seats: []*core.Seat{{R: a}, {R: b}}}
	for _, c := range []struct {
		own, a, b, want core.Status
	}{
		{core.StDone, core.StIdle, core.StIdle, core.StDone},
		{core.StDone, core.StWorking, core.StIdle, core.StWorking},
		{core.StIdle, core.StIdle, core.StWorking, core.StWorking},
		{core.StWorking, core.StBlocked, core.StIdle, core.StBlocked},
		{core.StBlocked, core.StWorking, core.StIdle, core.StBlocked},
		{core.StDone, core.StBackground, core.StIdle, core.StBackground},
		{core.StIdle, core.StIdle, core.StBackground, core.StBackground},
		{core.StBackground, core.StIdle, core.StIdle, core.StBackground},
		{core.StWorking, core.StBackground, core.StIdle, core.StWorking},
		{core.StIdle, core.StWorking, core.StBackground, core.StWorking},
		{core.StIdle, core.StBackground, core.StWorking, core.StWorking},
		{core.StBackground, core.StBlocked, core.StIdle, core.StBlocked},
		{core.StIdle, core.StBackground, core.StBlocked, core.StBlocked},
		{core.StBlocked, core.StBackground, core.StIdle, core.StBlocked},
	} {
		tb.Light, a.Light, b.Light = c.own, c.a, c.b
		if got := tb.Lit(); got != c.want {
			t.Errorf("agent %s, reviewers %s and %s: light %s, want %s", c.own.Label(), c.a.Label(), c.b.Label(), got.Label(), c.want.Label())
		}
	}
	tb.Review = nil
	if tb.Light = core.StDone; tb.Lit() != core.StDone {
		t.Error("with no review the light is the agent's")
	}
}

// TestCodexHooksGoBeforeItsPrompt: a codex reviewer has its task on the
// command line after "--"; nerdr's hooks go before it, or codex takes them
// for words of the task and stops at once.
func TestCodexHooksGoBeforeItsPrompt(t *testing.T) {
	argv := append([]string{"codex", "--no-daemon"}, agents.StartPrompt(agents.Codex, "review this")...)
	got := core.BeforePrompt(argv, hooks.CodexArgs(), 1)
	dash := slices.Index(got, "--")
	if dash < 0 || slices.Index(got, "-c") > dash || !slices.Equal(got[dash:], []string{"--", "review this"}) {
		t.Fatalf("hooks after the prompt: %q", got)
	}
	if got := core.BeforePrompt([]string{"codex"}, []string{"-c", "x"}, 1); !slices.Equal(got, []string{"codex", "-c", "x"}) {
		t.Fatalf("no prompt: %q", got)
	}
}

func TestCodexHooksStayInsideWrapper(t *testing.T) {
	command := []string{"outer", "--", "sandbox", "--", "codex"}
	for _, tail := range [][]string{
		{"--no-daemon"},
		{"--no-daemon", "--", "review this"},
		{"resume", "--no-daemon", "session-id"},
		{"--no-daemon", "--", "--"},
	} {
		argv := slices.Concat(command, tail)
		got := core.BeforePrompt(argv, []string{"-c", "hooks=true"}, len(command))
		at := slices.Index(tail, "--")
		if at < 0 {
			at = len(tail)
		}
		want := slices.Concat(command, tail[:at], []string{"-c", "hooks=true"}, tail[at:])
		if !slices.Equal(got, want) {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}
