package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/codereview"
	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/hooks"
	"github.com/nerdr-dev/nerdr/internal/spinoff"
	"github.com/nerdr-dev/nerdr/internal/state"
	"github.com/nerdr-dev/nerdr/internal/usage"
	"github.com/nerdr-dev/nerdr/internal/workspace"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// paneModel is testModel with a terminal that starts, and room for two
// panes side by side.
func paneModel(t *testing.T) *Model {
	t.Helper()
	m := testModel(t)
	m.home().Core.Cfg.Shell = "cat"
	m.home().Core.Cfg.PaneMinWidth = 50
	m.home().Core.Cfg.PaneMinHeight = 15
	m.Cur().Dir = t.TempDir()
	m.Update(tea.WindowSizeMsg{Width: 145, Height: 24})
	t.Cleanup(m.Shutdown)
	return m
}

// TestOneAgentHasNoRow: a tab with its agent alone looks as it did, with
// the buttons for new panes in the agent's frame.
func TestOneAgentHasNoRow(t *testing.T) {
	m := paneModel(t)
	tb := m.Cur()
	if m.rowShown(tb) {
		t.Fatal("no row over a lone agent")
	}
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"+terminal", "+agent", "+review"} {
		if !strings.Contains(view, want) {
			t.Fatalf("no %q on the screen:\n%s", want, view)
		}
	}
}

// TestPanesFoldTheOldestWhenNarrow: panes go side by side while they fit
// at pane_min_width; past that, the one used longest ago is minimised to
// the row, and the one with the keyboard is always shown.
func TestPanesFoldTheOldestWhenNarrow(t *testing.T) {
	m := paneModel(t)
	tb := m.Cur()
	m.runCommand("t t")
	if m.rowShown(tb) || len(tb.Panes()) != 2 || m.focused(tb).Kind != core.PaneShell {
		t.Fatal("t t should open a terminal beside the agent, with the keyboard, and no row while none is minimised")
	}
	agent := tb.Panes()[0]
	if !m.paneShown(tb, agent) {
		t.Fatal("two panes fit side by side")
	}
	m.runCommand("t t")
	first, second := tb.Panes()[1], tb.Panes()[2]
	if m.paneShown(tb, agent) || !m.paneShown(tb, first) || !m.paneShown(tb, second) {
		t.Fatal("the agent, used longest ago, should be minimised; the two terminals shown")
	}
	if v := ansi.Strip(m.View().Content); !strings.Contains(v, "claude □") {
		t.Fatalf("the row should show the agent minimised:\n%s", v)
	}
	m.goToPane(tb, agent)
	if !m.paneShown(tb, agent) || m.paneShown(tb, first) {
		t.Fatal("going to the agent shows it, the terminal used longest ago folding in its place")
	}
	// The review panel takes room: only the pane with the keyboard is left.
	m.runCommand("t c")
	if !m.paneShown(tb, agent) || m.paneShown(tb, second) {
		t.Fatal("beside the panel, the pane with the keyboard stays")
	}
}

// stackModel is paneModel with rows enough for two panes in a column.
func stackModel(t *testing.T) *Model {
	t.Helper()
	m := paneModel(t)
	m.Update(tea.WindowSizeMsg{Width: 145, Height: 50})
	return m
}

// TestPanesStackWhenNarrow: panes that do not fit side by side share a
// column, the last ones first, each program the size of its half; past two
// in each column the one used longest ago is minimised.
func TestPanesStackWhenNarrow(t *testing.T) {
	m := stackModel(t)
	tb := m.Cur()
	m.runCommand("t t")
	m.runCommand("t t")
	cols := m.paneCols(tb)
	_, w, h := m.tabArea(tb)
	if m.rowShown(tb) || len(cols) != 3 {
		t.Fatalf("three panes should fit in two columns: %+v", cols)
	}
	if cols[0].H != h || cols[1].X != cols[2].X || cols[1].H+cols[2].H != h || cols[2].Y != cols[1].H {
		t.Fatalf("the agent full height, the terminals sharing the last column: %+v", cols)
	}
	for _, c := range cols[1:] {
		if gw, gh := c.P.Shell.Size(); gw != c.W-2-core.ShellMargin || gh != c.H-2 {
			t.Fatalf("a terminal is %d×%d in a pane of %d×%d", gw, gh, c.W, c.H)
		}
	}
	lines := strings.Split(ansi.Strip(m.View().Content), "\n")
	if len(lines) != 50 {
		t.Fatalf("%d lines on a screen of 50", len(lines))
	}
	for i, l := range lines {
		if ansi.StringWidth(l) > 145 {
			t.Fatalf("line %d is too wide: %q", i, l)
		}
	}
	before := m.paneCols(tb)
	m.goToPane(tb, tb.Panes()[0])
	if !slices.Equal(before, m.paneCols(tb)) {
		t.Fatal("going to another pane should not move them")
	}
	m.runCommand("t t")
	if cols = m.paneCols(tb); len(cols) != 4 || cols[0].X != cols[1].X || cols[2].X != cols[3].X {
		t.Fatalf("four panes, two in each column: %+v", cols)
	}
	m.runCommand("t t")
	cols = m.paneCols(tb)
	if len(cols) != 4 || !m.rowShown(tb) || cols[0].H+cols[1].H != h-1 || cols[3].X+cols[3].W != w {
		t.Fatalf("the fifth folds one, the row taking a line: %+v", cols)
	}
	if v := ansi.Strip(m.View().Content); !strings.Contains(v, "1 minimised:") {
		t.Fatalf("the row should say how many it has:\n%s", v)
	}
}

// TestPaneStackOff: with pane_stack off, or too few rows, columns are
// never split: the panes that do not fit are minimised at once.
func TestPaneStackOff(t *testing.T) {
	m := stackModel(t)
	tb := m.Cur()
	off := false
	m.home().Core.Cfg.PaneStack = &off
	m.runCommand("t t")
	m.runCommand("t t")
	if cols := m.paneCols(tb); len(cols) != 2 || !m.rowShown(tb) || cols[0].X == cols[1].X {
		t.Fatalf("pane_stack off should minimise the third pane: %+v", cols)
	}
	m.home().Core.Cfg.PaneStack = nil
	if len(m.paneCols(tb)) != 3 {
		t.Fatal("on by default")
	}
	m.home().Core.Cfg.PaneMinHeight = 40
	if len(m.paneCols(tb)) != 2 {
		t.Fatal("no room for two of pane_min_height")
	}
}

// TestMouseOnStackedPanes: a click goes to the pane under the pointer, the
// edge between two panes in a column is dragged to share its height anew,
// and a right-click shares it evenly again.
func TestMouseOnStackedPanes(t *testing.T) {
	m := stackModel(t)
	tb := m.Cur()
	m.runCommand("t t")
	m.runCommand("t t")
	ax, _, _ := m.tabArea(tb)
	cols := m.paneCols(tb)
	up, low := cols[1], cols[2]
	at := func(y int, b tea.MouseButton) tea.Mouse {
		return tea.Mouse{X: ax + up.X + 30, Y: m.barRows() + y, Button: b}
	}
	m.Update(tea.MouseClickMsg(at(up.Y+4, tea.MouseLeft)))
	m.Update(tea.MouseReleaseMsg(at(up.Y+4, tea.MouseLeft)))
	if m.focused(tb) != up.P {
		t.Fatal("a click should go to the upper pane")
	}
	m.Update(tea.MouseClickMsg(at(low.Y, tea.MouseLeft)))
	if m.focused(tb) != low.P {
		t.Fatal("a click on the lower pane's edge should go to it")
	}
	m.Update(tea.MouseMotionMsg(at(low.Y-6, tea.MouseLeft)))
	m.Update(tea.MouseReleaseMsg(at(low.Y-6, tea.MouseLeft)))
	after := m.paneCols(tb)
	if after[1].H != up.H-6 || after[2].H != low.H+6 {
		t.Fatalf("heights %d and %d, want %d and %d", after[1].H, after[2].H, up.H-6, low.H+6)
	}
	if _, h := low.P.Shell.Size(); h != after[2].H-2 {
		t.Fatalf("the lower terminal is %d rows in a pane of %d", h, after[2].H)
	}
	m.Update(tea.MouseClickMsg(at(after[2].Y-1, tea.MouseRight)))
	if again := m.paneCols(tb); again[1].H != up.H {
		t.Fatal("a right-click should share the height evenly")
	}
}

// TestDragAReviewPaneToItsLowest: a review pane with its reviewer running,
// dragged as low as it goes, over another pane or under it, still has a
// row of the reviewer inside its frame.
func TestDragAReviewPaneToItsLowest(t *testing.T) {
	m := stackModel(t)
	fakeAgent(m, agents.Gemini)
	tb := m.Cur()
	m.runCommand("t t")
	m.goToPane(tb, tb.Panes()[0])
	m.runCommand("t r")
	p := m.focused(tb)
	tb.Light = core.StIdle
	m.home().Core.OnTree(core.TreeMsg{T: tb, Why: core.TreeHand, Changed: true, Tree: "t1", By: core.Reviewer{Kind: agents.Gemini}})
	if p.Kind != core.PaneReview || p.A == nil {
		t.Fatalf("no reviewer in the pane: %+v", p)
	}
	check := func(to int) {
		t.Helper()
		cols := m.paneCols(tb)
		if len(cols) != 3 || cols[1].X != cols[2].X {
			t.Fatalf("want two panes in the last column: %+v", cols)
		}
		m.dragDivider(tb, paneDiv{a: cols[1].P, b: cols[2].P, row: true}, 0, to)
		m.View()
		cols = m.paneCols(tb)
		c := cols[slices.IndexFunc(cols, func(c paneCol) bool { return c.P == p })]
		if c.H != core.PaneMinShareH {
			t.Fatalf("the review pane is %d rows, want the lowest, %d", c.H, core.PaneMinShareH)
		}
		_, y, _, h := m.paneRect(tb, p)
		bottom := m.barRows() + m.rowH(tb) + c.Y + c.H - 1
		if h < 1 || y+h > bottom {
			t.Fatalf("the reviewer, %d rows at %d, is not over its frame's edge at %d", h, y, bottom)
		}
		if n := len(m.reviewPaneLines(tb, p, c.W-2, c.H-2)); n > c.H-2 {
			t.Fatalf("%d rows drawn in a frame of %d", n, c.H-2)
		}
	}
	check(1000) // the review pane, last, is the lower one
	i := slices.Index(tb.Panes(), p)
	tb.PaneList[i], tb.PaneList[i-1] = tb.PaneList[i-1], tb.PaneList[i]
	check(-1000)
}

// TestMouseOnAStackedView: the top edge of a view pane under another pane
// is its own, a click there going to it, and the row above it drags the
// divider; also with the row of minimised panes over them.
func TestMouseOnAStackedView(t *testing.T) {
	for _, row := range []bool{false, true} {
		m := stackModel(t)
		tb := m.Cur()
		m.runCommand("t t")
		if row {
			m.runCommand("t t")
			m.runCommand("t m")
		}
		m.newView(core.ViewChanges)
		m.View()
		cols := m.paneCols(tb)
		if m.rowShown(tb) != row || len(cols) != 3 || cols[2].P.Kind != core.PaneView || cols[1].X != cols[2].X {
			t.Fatalf("want a terminal over the changes, row %v: %+v", row, cols)
		}
		up, view := cols[1], cols[2]
		ax, _, _ := m.tabArea(tb)
		at := func(y int) tea.Mouse {
			return tea.Mouse{X: ax + up.X + 30, Y: m.barRows() + m.rowH(tb) + y, Button: tea.MouseLeft}
		}
		m.goToPane(tb, up.P)
		m.Update(tea.MouseClickMsg(at(view.Y)))
		if m.focused(tb) != view.P || m.drag == dragPanes {
			t.Fatalf("row %v: a click on the view's top edge should go to it, not take the divider", row)
		}
		m.Update(tea.MouseReleaseMsg(at(view.Y)))
		m.Update(tea.MouseClickMsg(at(view.Y - 1)))
		if m.drag != dragPanes {
			t.Fatalf("row %v: the row above the view should take the divider", row)
		}
		m.Update(tea.MouseMotionMsg(at(view.Y - 5)))
		m.Update(tea.MouseReleaseMsg(at(view.Y - 5)))
		if after := m.paneCols(tb); after[1].H != up.H-4 || after[2].H != view.H+4 {
			t.Fatalf("row %v: heights %d and %d, want %d and %d", row, after[1].H, after[2].H, up.H-4, view.H+4)
		}
	}
}

// TestShowAllPanes: t M brings back every pane minimised by hand.
func TestShowAllPanes(t *testing.T) {
	m := stackModel(t)
	tb := m.Cur()
	m.runCommand("t t")
	m.runCommand("t m")
	m.runCommand("t t")
	m.runCommand("t m")
	if len(m.paneCols(tb)) != 1 {
		t.Fatal("both terminals should be minimised")
	}
	m.runCommand("t M")
	if len(m.paneCols(tb)) != 3 || m.rowShown(tb) {
		t.Fatal("t M should show them all")
	}
}

// TestMinimiseAndClose: t m folds the pane with the keyboard into the row,
// the keyboard going to the pane beside it; a click on it in the row
// brings it back; t x stops a terminal and closes its pane; the tab's own
// agent cannot be closed that way.
func TestMinimiseAndClose(t *testing.T) {
	m := paneModel(t)
	tb := m.Cur()
	m.runCommand("t t")
	sh := m.focused(tb)
	m.runCommand("t m")
	if !m.pl(sh).small || m.focused(tb) == sh || m.paneShown(tb, sh) {
		t.Fatal("t m should minimise the terminal, the keyboard going to the agent")
	}
	m.runCommand("t m")
	if m.pl(tb.Panes()[0]).small {
		t.Fatal("the last pane shown stays")
	}
	clickOn(t, m, "terminal □", tea.MouseLeft)
	if m.pl(sh).small || m.focused(tb) != sh {
		t.Fatal("a click on it in the row should bring it back, with the keyboard")
	}
	m.runCommand("t x")
	if len(tb.Panes()) != 1 || m.rowShown(tb) || m.focused(tb).A != tb {
		t.Fatal("t x should close the terminal, the keyboard back with the agent")
	}
	m.runCommand("t x")
	if len(tb.Panes()) != 1 || !strings.Contains(m.toastText, "stays as long as the tab") {
		t.Fatalf("a tab keeps an agent: %q", m.toastText)
	}
}

// TestTabCyclesThePanes: the prefix and tab go through the panes, the
// minimised ones too, and round.
func TestTabCyclesThePanes(t *testing.T) {
	m := paneModel(t)
	tb := m.Cur()
	m.runCommand("t t")
	m.goToPane(tb, tb.Panes()[0])
	m.runCommand("tab")
	if m.focused(tb) != tb.Panes()[1] || m.focus != core.FocusAgent {
		t.Fatal("tab should go to the terminal")
	}
	m.runCommand("tab")
	if m.focused(tb) != tb.Panes()[0] || m.focus != core.FocusAgent {
		t.Fatal("with the panel closed, tab from the last pane goes round to the first")
	}
	// A minimised pane is gone to as well, and shown.
	term := tb.Panes()[1]
	m.minimisePane(tb, term)
	if m.paneShown(tb, term) {
		t.Fatal("t m should minimise the terminal")
	}
	m.runCommand("tab")
	if m.focused(tb) != term || !m.paneShown(tb, term) {
		t.Fatal("tab should go to the minimised terminal too, and show it")
	}
	m.runCommand("t →")
	if m.focused(tb) != tb.Panes()[0] {
		t.Fatal("t → goes round the row")
	}
}

// fakeAgent makes kind k start as cat, so a test can run it.
func fakeAgent(m *Model, k agents.Kind) {
	if m.home().Core.Cfg.Agents == nil {
		m.home().Core.Cfg.Agents = map[agents.Kind]agents.Spec{}
	}
	m.home().Core.Cfg.Agents[k] = agents.Spec{Command: []string{"cat"}}
	askedHelp(m.home().Core.Cfg.Agents)
}

// TestAgentBesideTheTab: another agent starts in the tab's worktree, in a
// pane of its own; it reports as itself, raises the tab's light, gets the
// tasks written while its pane has the keyboard, and is kept with the tab
// and resumed with it.
func TestAgentBesideTheTab(t *testing.T) {
	m := paneModel(t)
	fakeAgent(m, agents.Codex)
	tb := m.Cur()
	tb.Light = core.StIdle
	m.home().Core.NewAgent(tb, agents.Codex)
	if len(tb.ExtraAgents()) != 1 {
		t.Fatal("no agent beside the tab's")
	}
	a := tb.ExtraAgents()[0]
	if a.PartOf != tb || a.Dir != tb.Dir || a.Pane == nil || m.focused(tb).A != a {
		t.Fatalf("the agent should run in the tab's worktree, with the keyboard: %+v", a.Tab)
	}
	if got := m.home().Core.AgentByHook(a.HookKey()); got != a {
		t.Fatal("it should report as itself")
	}
	if m.CurAgent() != a {
		t.Fatal("its pane has the keyboard: the agent keys are for it")
	}
	a.Light = core.StBlocked
	if tb.Lit() != core.StBlocked {
		t.Fatalf("the tab's light should be its most urgent agent's: %s", tb.Lit().Label())
	}
	a.Light = core.StIdle

	m.openMessage(false)
	d := m.dialog.(*messageDialog)
	d.input.SetValue("check the tests")
	d.key(m, keyMsg("enter"))
	if len(a.Messages) != 1 || len(tb.Messages) != 0 {
		t.Fatalf("the task should be for the agent whose pane has the keyboard: %d, %d", len(a.Messages), len(tb.Messages))
	}

	a.SessionID = "s-codex"
	m.home().Core.SaveSession()
	sess, err := state.Load(m.home().Core.Root)
	if err != nil || len(sess.Tabs) == 0 {
		t.Fatalf("no session: %v", err)
	}
	var kept *state.Tab
	for i := range sess.Tabs {
		if sess.Tabs[i].ID == tb.ID {
			kept = &sess.Tabs[i]
		}
	}
	if kept == nil || len(kept.Agents) != 1 || kept.Agents[0].SessionID != "s-codex" || kept.Agents[0].Agent != agents.Codex {
		t.Fatalf("the agent should be kept with its tab: %+v", kept)
	}
	m2 := New(m.home().Core.Cfg, m.home().Core.Root, nil, sess)
	var back *core.Tab
	for _, x := range m2.home().Core.Tabs {
		if x.ID == tb.ID {
			back = x
		}
	}
	if back == nil || len(back.ExtraAgents()) != 1 || back.ExtraAgents()[0].SessionID != "s-codex" || back.ExtraAgents()[0].PartOf != back {
		t.Fatal("a restart should put the agent back in its pane")
	}

	m.home().Core.ClosePane(tb, a.PaneOf(), nil)
	if len(tb.Panes()) != 1 || m.home().Core.Live(a) {
		t.Fatal("closing its pane should stop the agent")
	}
}

// TestReviewOfTheAgentBeside: a review pane opened from another agent's
// pane reviews that agent's work, and its findings go back to it.
func TestReviewOfTheAgentBeside(t *testing.T) {
	m := paneModel(t)
	fakeAgent(m, agents.Codex)
	fakeAgent(m, agents.Gemini)
	tb := m.Cur()
	m.home().Core.NewAgent(tb, agents.Codex)
	a := tb.ExtraAgents()[0]
	m.runCommand("t r")
	p := m.focused(tb)
	if p.Kind != core.PaneReview || p.Of != a {
		t.Fatalf("the review should be of the agent whose pane had the keyboard: %+v", p)
	}
	tb.Light, a.Light = core.StIdle, core.StIdle
	m.home().Core.OnTree(core.TreeMsg{T: a, Why: core.TreeHand, Changed: true, Tree: "t1", By: core.Reviewer{Kind: agents.Gemini}})
	if a.Review == nil || len(a.Review.Seats) != 1 || p.A != a.Review.Seats[0].R {
		t.Fatal("the reviewer should start in the pane it was picked in")
	}
	r := p.A
	if r.ReviewOf != a || r.Owner() != tb {
		t.Fatal("the reviewer reviews the agent beside, in its tab")
	}
	m.home().Core.OnReview(hooks.Report{Pane: r.HookKey(), Review: &codereview.Result{Verdict: codereview.Changes, Summary: "s",
		Findings: []codereview.Finding{{File: "a.go", Severity: codereview.High, Text: "wrong"}}}})
	if len(a.Messages) != 1 || len(tb.Messages) != 0 {
		t.Fatalf("the findings should go to the agent reviewed: %d, %d", len(a.Messages), len(tb.Messages))
	}
}

// TestExitClosesTheTerminal: a terminal whose shell exits goes, as a
// terminal window does, the others staying.
func TestExitClosesTheTerminal(t *testing.T) {
	m := paneModel(t)
	m.home().Core.Cfg.Shell = "sh"
	tb := m.Cur()
	m.runCommand("t t")
	m.runCommand("t t")
	second := m.focused(tb)
	second.Shell.Input([]byte("exit\r"))
	deadline := time.Now().Add(3 * time.Second)
	for len(tb.Panes()) == 3 {
		if time.Now().After(deadline) {
			t.Fatal("the terminal did not close")
		}
		time.Sleep(20 * time.Millisecond)
		m.Update(core.FrameMsg{})
	}
	if len(tb.Panes()) != 2 || tb.Panes()[1].Kind != core.PaneShell || m.focused(tb) != tb.Panes()[1] {
		t.Fatal("the other terminal should stay, with the keyboard")
	}
}

// TestAgentsAreNumbered: each agent of a tab has a number of its own, kept
// when another goes, and named in the row.
func TestAgentsAreNumbered(t *testing.T) {
	m := paneModel(t)
	fakeAgent(m, agents.Codex)
	tb := m.Cur()
	m.home().Core.NewAgent(tb, agents.Codex)
	m.home().Core.NewAgent(tb, agents.Codex)
	two, three := tb.ExtraAgents()[0], tb.ExtraAgents()[1]
	if tb.Num != 1 || two.Num != 2 || three.Num != 3 {
		t.Fatalf("numbers %d, %d, %d", tb.Num, two.Num, three.Num)
	}
	if v := ansi.Strip(m.View().Content); !strings.Contains(v, "1:claude") || !strings.Contains(v, "3:codex") {
		t.Fatalf("the row should number the agents:\n%s", v)
	}
	m.home().Core.ClosePane(tb, two.PaneOf(), nil)
	m.home().Core.NewAgent(tb, agents.Codex)
	if three.Num != 3 || tb.ExtraAgents()[1].Num != 2 {
		t.Fatal("numbers stay; a new agent gets the lowest free one")
	}
}

// TestAgentsSendEachOtherMessages: nerdr send N reaches agent N of the
// same tab as a task, saying whom it is from; a wrong number is refused
// with the agents there are.
func TestAgentsSendEachOtherMessages(t *testing.T) {
	m := paneModel(t)
	fakeAgent(m, agents.Codex)
	tb := m.Cur()
	m.home().Core.NewAgent(tb, agents.Codex)
	two := tb.ExtraAgents()[0]
	send := func(from *core.Tab, to int, text string) hooks.Answer {
		reply := make(chan hooks.Answer, 1)
		m.Update(hooks.Report{Method: hooks.Message, Pane: from.HookKey(), To: to, Text: text, Reply: reply})
		return <-reply
	}
	if a := send(tb, 2, "review parse.go"); a.Err != "" || !strings.Contains(a.Text, "Sent to agent 2") {
		t.Fatalf("answer %+v", a)
	}
	if len(two.Messages) != 1 || !two.Messages[0].Auto || two.Messages[0].By != "agent 1 (claude)" || !strings.Contains(two.Messages[0].Text, "Message from agent 1 (claude)") ||
		!strings.Contains(two.Messages[0].Text, "review parse.go") || !strings.Contains(two.Messages[0].Text, "nerdr send 1") {
		t.Fatalf("agent 2 should get it, from agent 1, with how to answer: %+v", two.Messages)
	}
	if a := send(two, 1, "done"); a.Err != "" || len(tb.Messages) != 1 {
		t.Fatalf("agent 2 answers agent 1: %+v, %d", a, len(tb.Messages))
	}
	if a := send(tb, 7, "hello"); !strings.Contains(a.Err, "no agent 7") || !strings.Contains(a.Err, "1:claude (you), 2:codex") {
		t.Fatalf("a wrong number: %+v", a)
	}
	if a := send(tb, 0, ""); !strings.Contains(a.Text, "1:claude (you), 2:codex") {
		t.Fatalf("no number lists them: %+v", a)
	}
}

// TestTheFirstAgentStays: the tab's first agent goes only with the tab,
// whatever other agents it has.
func TestTheFirstAgentStays(t *testing.T) {
	m := paneModel(t)
	fakeAgent(m, agents.Codex)
	tb := m.Cur()
	m.home().Core.NewAgent(tb, agents.Codex)
	m.goToPane(tb, tb.Panes()[0])
	m.runCommand("t x")
	if len(tb.Panes()) != 2 || tb.Agent != agents.Claude || !strings.Contains(m.toastText, "stays as long as the tab") {
		t.Fatalf("the first agent stays: %d panes, %q", len(tb.Panes()), m.toastText)
	}
}

// TestOwnConversationsOnly: an agent resumes its own conversation, never
// another's in the same worktree.
func TestOwnConversationsOnly(t *testing.T) {
	m := paneModel(t)
	fakeAgent(m, agents.Codex)
	tb := m.Cur()
	tb.SessionID = "s-one"
	m.home().Core.NewAgent(tb, agents.Codex)
	two := tb.ExtraAgents()[0]
	two.SessionID = "s-two"
	two.Sessions = map[agents.Kind]string{agents.Claude: "s-two-claude"}
	skip := m.home().Core.OthersSessions(tb)
	if !skip["s-two"] || !skip["s-two-claude"] || skip["s-one"] {
		t.Fatalf("the tab's agent passes over the other's conversations, not its own: %v", skip)
	}
	if m.home().Core.SharesKind(tb) || !m.home().Core.SharesKind(two) && two.Agent == tb.Agent {
		t.Fatal("sharesKind")
	}
	m.home().Core.NewAgent(tb, agents.Codex)
	if !m.home().Core.SharesKind(two) {
		t.Fatal("two codex agents share their kind")
	}
}

// TestSwitchTheAgentBeside: a s switches the agent whose pane has the
// keyboard, not the tab's own.
func TestSwitchTheAgentBeside(t *testing.T) {
	m := paneModel(t)
	fakeAgent(m, agents.Codex)
	fakeAgent(m, agents.Gemini)
	tb := m.Cur()
	m.home().Core.NewAgent(tb, agents.Codex)
	two := tb.ExtraAgents()[0]
	two.Light = core.StIdle
	m.home().Core.SwitchAgent(two, agents.Gemini, "")
	if two.Agent != agents.Gemini || tb.Agent != agents.Claude || two.Sessions == nil {
		t.Fatalf("the agent beside should switch: %s, %s", two.Agent, tb.Agent)
	}
	m.runCommand("a s")
	if mu, ok := m.dialog.(*menu); !ok || !strings.Contains(mu.title, "2:gemini") {
		t.Fatalf("a s should offer to switch the agent with the keyboard: %#v", m.dialog)
	}
}

// TestClaimedConversation: an agent that reports no conversation gets the
// one found for it, unless that is another agent's of the tab.
func TestClaimedConversation(t *testing.T) {
	m := paneModel(t)
	fakeAgent(m, agents.Codex)
	tb := m.Cur()
	tb.SessionID = "s-one"
	m.home().Core.NewAgent(tb, agents.Codex)
	two := tb.ExtraAgents()[0]
	if two.SessionID != "" || m.home().Core.ClaimSession(two) == nil {
		t.Fatal("codex has no id from nerdr: it is looked for after a turn")
	}
	m.Update(core.ClaimMsg{T: two, Id: "s-one", Pid: two.Pane})
	if two.SessionID != "" {
		t.Fatal("another agent's conversation is never claimed")
	}
	m.Update(core.ClaimMsg{T: two, Id: "s-two", Pid: two.Pane})
	if two.SessionID != "s-two" || m.home().Core.ClaimSession(two) != nil {
		t.Fatalf("its own is kept: %q", two.SessionID)
	}
}

// TestGivenConversationChecked: an id nerdr gave an agent that may not
// have taken it (opencode) is kept once found, or replaced by the one the
// agent is in; what nerdr typed in is noted to know it by.
func TestGivenConversationChecked(t *testing.T) {
	m := paneModel(t)
	fakeAgent(m, agents.Codex)
	tb := m.Cur()
	m.home().Core.NewAgent(tb, agents.Codex)
	two := tb.ExtraAgents()[0]
	two.SessionID, two.SessionUnsure = "ses_given", true
	if m.home().Core.ClaimSession(two) == nil {
		t.Fatal("an unsure id is checked")
	}
	m.Update(core.ClaimMsg{T: two, Id: "ses_given", Pid: two.Pane, Sure: true})
	if two.SessionUnsure || two.SessionID != "ses_given" || m.home().Core.ClaimSession(two) != nil {
		t.Fatal("found, it is sure")
	}
	two.SessionUnsure = true
	m.Update(core.ClaimMsg{T: two, Id: "ses_real", Pid: two.Pane})
	if two.SessionUnsure || two.SessionID != "ses_real" {
		t.Fatalf("not taken, the one it is in replaces it: %q", two.SessionID)
	}
	two.Messages = []state.Message{{Text: "fix the parser"}}
	two.Light = core.StIdle
	m.putIn(two, 0)
	if len(two.Said) != 1 || two.Said[0] != "fix the parser" {
		t.Fatalf("what was typed in is noted: %q", two.Said)
	}
}

// TestSwitchBackToCodexBesideAnother: switching back to codex while
// another codex works in the tab carries on its own conversation, known
// by its id; a new one, with none known, leaves no old id behind.
func TestSwitchBackToCodexBesideAnother(t *testing.T) {
	m := paneModel(t)
	fakeAgent(m, agents.Codex)
	fakeAgent(m, agents.Gemini)
	tb := m.Cur()
	m.home().Core.NewAgent(tb, agents.Codex)
	m.home().Core.NewAgent(tb, agents.Codex)
	two := tb.ExtraAgents()[0]
	two.SessionID = "codex-two"
	two.Light = core.StIdle
	l := launched(t, fromCore(m.home().Core.SwitchAgent(two, agents.Gemini, "summary")))
	m.Update(l)
	two.Light = core.StIdle
	l = launched(t, fromCore(m.home().Core.SwitchAgent(two, agents.Codex, "summary")))
	if !l.Resume || l.L.SessionID != "codex-two" || !slices.Contains(l.L.Argv, "codex-two") {
		t.Fatalf("its own codex conversation should be carried on: %+v", l.L)
	}

	three := tb.ExtraAgents()[1]
	three.SessionID = "stale"
	m.home().Core.Spawn(three, agents.NewSession(m.home().Core.Cfg.Agents, agents.Codex), false)
	if three.SessionID != "" || m.home().Core.ClaimSession(three) == nil {
		t.Fatalf("a new codex conversation leaves no old id, and is looked for: %q", three.SessionID)
	}
}

// TestPutInGoesToTheAgent: a task put in from F3 while a review pane has
// the keyboard goes to the agent it is for, and so does the keyboard.
func TestPutInGoesToTheAgent(t *testing.T) {
	m := paneModel(t)
	tb := m.Cur()
	tb.Pane = runningTab(t, m).Pane
	tb.Light = core.StIdle
	m.runCommand("t r")
	if m.focused(tb).Kind != core.PaneReview {
		t.Fatal("the review pane should have the keyboard")
	}
	tb.Messages = []state.Message{{Text: "fix it"}}
	m.handleKey(keyMsg("f3"))
	m.putIn(tb, 0)
	if m.focused(tb) != tb.Panes()[0] || m.focus != core.FocusAgent || m.keyPane() != tb.Pane {
		t.Fatal("the keyboard should go to the agent the task was put in")
	}
}

// TestNewPanesGoLastAndMove: a new pane goes last whichever has the
// keyboard; ctrl+q t shift+arrows move the pane with the keyboard, the
// group staying on for more, and not past the ends nor before the tab's
// own agent, which stays first.
func TestNewPanesGoLastAndMove(t *testing.T) {
	m := paneModel(t)
	fakeAgent(m, agents.Codex)
	tb := m.Cur()
	tb.Light = core.StIdle
	m.home().Core.NewAgent(tb, agents.Codex)
	m.runCommand("t t")
	sh := m.focused(tb)
	m.goToPane(tb, tb.OwnPane())
	m.home().Core.NewAgent(tb, agents.Codex)
	ps := slices.Clone(tb.Panes())
	if len(ps) != 4 || ps[2] != sh || ps[3] != m.focused(tb) || ps[3].A.Num != 3 {
		t.Fatal("the new agent should go last, after the terminal")
	}
	m.handleKey(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	m.handleKey(keyMsg("t"))
	for range 3 {
		m.handleKey(keyMsg("shift+left"))
	}
	m.handleKey(keyMsg("enter"))
	if !slices.Equal(tb.Panes(), []*core.PaneTab{ps[0], ps[3], ps[1], ps[2]}) || m.prefix {
		t.Fatal("t ⇧← ⇧← ⇧← should move the agent to second, after the tab's own, and enter end it")
	}
	if m.focused(tb) != ps[3] {
		t.Fatal("moving changes the order, not the keyboard")
	}
	m.goToPane(tb, ps[0])
	m.runCommand("t ⇧→")
	if tb.Panes()[0] != ps[0] || !strings.Contains(m.toastText, "stays first") {
		t.Fatal("the tab's own agent stays first")
	}
}

// TestFramesNameThePanes: with more than one pane each frame names its
// own, and the row over them is there only for the minimised ones.
func TestFramesNameThePanes(t *testing.T) {
	m := paneModel(t)
	tb := m.Cur()
	m.runCommand("t t")
	v := ansi.Strip(m.View().Content)
	if m.rowShown(tb) || !strings.Contains(v, "╭─ ") || !strings.Contains(v, "terminal") || strings.Contains(v, "□") {
		t.Fatalf("two panes shown: named in their frames, no row:\n%s", v)
	}
	m.runCommand("t m")
	v = ansi.Strip(m.View().Content)
	if !m.rowShown(tb) || !strings.Contains(v, "terminal □") || strings.Contains(v, "claude □") {
		t.Fatalf("the row should have the minimised terminal alone:\n%s", v)
	}
}

// TestShellTitle: a shell's "user@host: path" title is shortened to the
// directory, as from the worktree; another program's is kept.
func TestShellTitle(t *testing.T) {
	home, _ := os.UserHomeDir()
	wt := filepath.Join(home, "develop", "wt")
	for _, c := range []struct{ title, want string }{
		{"tor@tor-xps: ~/develop/wt", ""},
		{"tor@tor-xps: ~/develop/wt/internal/app", filepath.Join("internal", "app")},
		{"tor@tor-xps: /etc/ssh", "ssh"},
		{"tor@tor-xps:~", filepath.Base(home)},
		{"vim panes.go", "vim panes.go"},
		{"htop: 3 tasks", "htop: 3 tasks"},
		{"", ""},
	} {
		if got := core.ShellTitle(c.title, wt); got != c.want {
			t.Errorf("shellTitle(%q) = %q, want %q", c.title, got, c.want)
		}
	}
}

// TestAgentStartsAnotherAgent: nerdr agent starts another agent in the
// same tab, beside the one asking, with its task as the first message and
// how to report back; the keyboard stays where it was. A kind not there is
// refused with those there are.
func TestAgentStartsAnotherAgent(t *testing.T) {
	m := paneModel(t)
	fakeAgent(m, agents.Codex)
	tb := m.Cur()
	start := func(from *core.Tab, kind, text string) hooks.Answer {
		reply := make(chan hooks.Answer, 1)
		m.Update(hooks.Report{Method: hooks.NewAgent, Pane: from.HookKey(), Kind: kind, Text: text, Reply: reply})
		return <-reply
	}
	a := start(tb, "codex", "write the tests for parse.go")
	if a.Err != "" || !strings.Contains(a.Text, "Started agent 2 (codex)") {
		t.Fatalf("answer %+v", a)
	}
	if len(tb.ExtraAgents()) != 1 {
		t.Fatalf("agents beside: %d", len(tb.ExtraAgents()))
	}
	two := tb.ExtraAgents()[0]
	if m.focused(tb).A != tb {
		t.Fatal("the keyboard should stay with the agent it was with")
	}
	// The task is waiting for it, already typed in, or given at its start
	// (agents.StartPrompt), and then its goal.
	said := strings.Join(two.Said, "\n") + "\n" + two.Goal
	for _, msg := range two.Messages {
		said += "\n" + msg.Text
	}
	if !strings.Contains(said, "Task from agent 1 (claude)") || !strings.Contains(said, "write the tests for parse.go") ||
		!strings.Contains(said, "nerdr send 1") {
		t.Fatalf("agent 2 should get the task, from agent 1, with how to answer: %q", said)
	}
	if a := start(tb, "nosuch", "x"); !strings.Contains(a.Err, `no agent "nosuch"`) || !strings.Contains(a.Err, "codex") {
		t.Fatalf("an unknown kind: %+v", a)
	}
	if a := start(two, "codex", "and another"); a.Err != "" || !strings.Contains(a.Text, "Started agent 3") {
		t.Fatalf("an agent beside starts one too, in the same tab: %+v", a)
	}
}

// TestAgentStartsAnotherWithAModel: nerdr agent --model starts the new
// agent with that model, kept with it for its next start.
func TestAgentStartsAnotherWithAModel(t *testing.T) {
	m := paneModel(t)
	fakeAgent(m, agents.Codex)
	tb := m.Cur()
	reply := make(chan hooks.Answer, 1)
	m.Update(hooks.Report{Method: hooks.NewAgent, Pane: tb.HookKey(), Kind: "codex", Model: "gpt-5.5-mini", Text: "look", Reply: reply})
	if a := <-reply; a.Err != "" || !strings.Contains(a.Text, "model gpt-5.5-mini") {
		t.Fatalf("answer %+v", a)
	}
	two := tb.ExtraAgents()[0]
	if two.Model != "gpt-5.5-mini" {
		t.Fatalf("model %q", two.Model)
	}
	args := m.home().Core.SpecsFor(two)[agents.Codex].Args
	if strings.Join(args, " ") != "--model gpt-5.5-mini" {
		t.Fatalf("it starts with %q", args)
	}
	if m.home().Core.SpecsFor(tb)[agents.Claude].Args != nil {
		t.Fatal("the tab's own agent keeps the config's")
	}
}

// TestStarterToldOfClose: the agent that started another (nerdr agent)
// is told, once, when the user closes it or it stops, and not when it
// closes it itself; an agent the user started tells no one.
func TestStarterToldOfClose(t *testing.T) {
	m := paneModel(t)
	fakeAgent(m, agents.Codex)
	tb := m.Cur()
	c := &m.home().Core
	start := func(text string) *core.Tab {
		t.Helper()
		if a, _ := askNerdr(m, tb, hooks.Report{Method: hooks.NewAgent, Kind: "codex", Text: text}); a.Err != "" {
			t.Fatalf("answer %+v", a)
		}
		ex := tb.ExtraAgents()
		return ex[len(ex)-1]
	}
	told := func() []string {
		var out []string
		for _, msg := range tb.Messages {
			if strings.Contains(msg.Text, "which you started") {
				out = append(out, msg.Text)
			}
		}
		return out
	}

	two := start("write the tests")
	if two.StartedBy != tb.ID {
		t.Fatalf("started by %q, want %q", two.StartedBy, tb.ID)
	}
	c.ClosePane(tb, two.PaneOf(), nil)
	if got := told(); len(got) != 1 || !strings.Contains(got[0], "Agent 2 (codex)") || !strings.Contains(got[0], "closed by the user") {
		t.Fatalf("closed by the user: %q", got)
	}
	tb.Messages = nil

	three := start("look around")
	if a, _ := askNerdr(m, tb, hooks.Report{Method: hooks.Close, To: three.Num}); a.Err != "" {
		t.Fatalf("close: %+v", a)
	}
	if got := told(); len(got) != 0 {
		t.Fatalf("closed by its starter, who knows: %q", got)
	}

	four := start("and this")
	four.Pane.Close()
	deadline := time.Now().Add(5 * time.Second)
	for exited, _, _ := four.Pane.Exited(); !exited; exited, _, _ = four.Pane.Exited() {
		if time.Now().After(deadline) {
			t.Fatal("the agent did not stop")
		}
		time.Sleep(10 * time.Millisecond)
	}
	c.OnExit(four)
	c.ClosePane(tb, four.PaneOf(), nil)
	if got := told(); len(got) != 1 || !strings.Contains(got[0], "has stopped") {
		t.Fatalf("stopped, then closed: told once, of the stop: %q", got)
	}
	tb.Messages = nil

	c.NewAgent(tb, agents.Codex)
	mine := tb.ExtraAgents()[len(tb.ExtraAgents())-1]
	c.ClosePane(tb, mine.PaneOf(), nil)
	if got := told(); len(got) != 0 {
		t.Fatalf("one the user started: %q", got)
	}
}

// TestStarterToldOfWaits: the agent that started another (nerdr agent) is
// told when that one has waited a while for the user, once a wait, and
// when it ends a turn without answering the task or a message it sent it,
// but not when it answered, nor while another message of its is queued.
func TestStarterToldOfWaits(t *testing.T) {
	m := paneModel(t)
	fakeAgent(m, agents.Codex)
	tb := m.Cur()
	c := &m.home().Core
	if a, _ := askNerdr(m, tb, hooks.Report{Method: hooks.NewAgent, Kind: "codex", Text: "write the tests"}); a.Err != "" {
		t.Fatalf("answer %+v", a)
	}
	two := tb.ExtraAgents()[0]
	two.Messages = nil // as if typed in
	told := func(what string) int {
		n := 0
		for _, msg := range tb.Messages {
			if strings.Contains(msg.Text, "Agent 2 (codex), which you started") && strings.Contains(msg.Text, what) {
				n++
			}
		}
		return n
	}
	now := time.Now()

	// It asks the user something: told only once it has waited a while,
	// and only once a wait.
	two.Light, two.Changed = core.StBlocked, now
	c.WatchForStarter(two, core.StWorking, now)
	if told("waits for the user") != 0 {
		t.Fatal("told of a question the user may answer at once")
	}
	later := now.Add(core.StarterBlockedAfter)
	c.WatchForStarter(two, core.StBlocked, later)
	c.WatchForStarter(two, core.StBlocked, later.Add(time.Second))
	if n := told("waits for the user"); n != 1 {
		t.Fatalf("told %d times of the wait, want 1", n)
	}

	// Its turn ends with the task unanswered: told once.
	two.Light = core.StIdle
	c.WatchForStarter(two, core.StWorking, later)
	c.WatchForStarter(two, core.StWorking, later)
	if n := told("without answering"); n != 1 {
		t.Fatalf("told %d times of the unanswered task, want 1", n)
	}

	// A message from its starter, answered: nothing to tell.
	if a, _ := askNerdr(m, tb, hooks.Report{Method: hooks.Message, To: 2, Text: "and the error path"}); a.Err != "" {
		t.Fatalf("send: %+v", a)
	}
	if !two.OwesStarter {
		t.Fatal("a message from its starter is owed an answer")
	}
	// Still queued: the turn that ends is not the one that takes it.
	c.WatchForStarter(two, core.StWorking, later)
	if n := told("without answering"); n != 1 {
		t.Fatalf("told with the message still to come")
	}
	two.Messages = nil
	if a, _ := askNerdr(m, two, hooks.Report{Method: hooks.Message, To: 1, Text: "done"}); a.Err != "" {
		t.Fatalf("answer: %+v", a)
	}
	c.WatchForStarter(two, core.StWorking, later)
	if n := told("without answering"); n != 1 || two.OwesStarter {
		t.Fatalf("told after it answered (%d), owes %v", n, two.OwesStarter)
	}
}

// TestTerminalLeavesAColumn: a terminal pane's program is a column
// narrower than the pane, so the cursor at the end of a long line is not
// against the frame.
func TestTerminalLeavesAColumn(t *testing.T) {
	m := paneModel(t)
	tb := m.Cur()
	m.runCommand("t t")
	p := m.focused(tb)
	if p.Kind != core.PaneShell || p.Shell == nil {
		t.Fatal("t t should open a terminal")
	}
	_, _, w, _ := m.paneRect(tb, p)
	if got, _ := p.Shell.Size(); got != w-core.ShellMargin {
		t.Fatalf("the terminal is %d columns in a pane of %d", got, w)
	}
}

// TestDragTheDividerBetweenPanes: the column between an agent and a
// terminal beside it is dragged to share the room anew, both programs
// resized to it; a right-click on it shares it evenly again.
func TestDragTheDividerBetweenPanes(t *testing.T) {
	m := paneModel(t)
	tb := m.Cur()
	m.runCommand("t t")
	ax, _, _ := m.tabArea(tb)
	cols := m.paneCols(tb)
	if len(cols) != 2 {
		t.Fatalf("want the agent and the terminal side by side, got %d panes", len(cols))
	}
	gap := ax + cols[0].X + cols[0].W
	y := m.barRows() + m.rowH(tb) + 3
	mouse := func(x int, b tea.MouseButton) tea.Mouse { return tea.Mouse{X: x, Y: y, Button: b} }
	m.Update(tea.MouseClickMsg(mouse(gap, tea.MouseLeft)))
	m.Update(tea.MouseMotionMsg(mouse(gap-20, tea.MouseLeft)))
	m.Update(tea.MouseReleaseMsg(mouse(gap-20, tea.MouseLeft)))

	after := m.paneCols(tb)
	if after[0].W != cols[0].W-20 || after[1].W != cols[1].W+20 {
		t.Fatalf("widths %d and %d, want %d and %d", after[0].W, after[1].W, cols[0].W-20, cols[1].W+20)
	}
	shell := tb.Panes()[1]
	if w, _ := shell.Shell.Size(); w != after[1].W-2-core.ShellMargin {
		t.Fatalf("the terminal is %d columns in a pane of %d", w, after[1].W)
	}

	m.Update(tea.MouseClickMsg(mouse(ax+after[0].X+after[0].W, tea.MouseRight)))
	if again := m.paneCols(tb); again[0].W != cols[0].W {
		t.Fatalf("a right-click should share the room evenly: %d, want %d", again[0].W, cols[0].W)
	}
}

// TestTasksForTheTabsAgents: with one agent the task dialog asks nothing;
// with more, a task is for the agent picked, or all of them. The tasks of
// an agent whose pane closes stay in F3, inactive, even when another agent
// takes its number, until one is given to another agent.
func TestTasksForTheTabsAgents(t *testing.T) {
	m := paneModel(t)
	fakeAgent(m, agents.Codex)
	tb := m.Cur()
	tb.Light = core.StIdle

	m.openMessage(false)
	if strings.Contains(ansi.Strip(m.dialog.view(m, 120, 40)), "to whom") {
		t.Fatal("with one agent there is no one to pick")
	}
	m.dialog = nil

	m.home().Core.NewAgent(tb, agents.Codex)
	two := tb.ExtraAgents()[0]
	m.openMessage(false)
	d := m.dialog.(*messageDialog)
	if d.agent != two || !strings.Contains(ansi.Strip(d.view(m, 120, 40)), "to whom") {
		t.Fatal("the agent with the keyboard is picked to start with, and the others offered")
	}
	d.input.SetValue("rebase on main")
	d.key(m, keyMsg("ctrl+t"))
	d.key(m, keyMsg("enter"))
	if len(tb.Messages) != 1 || len(two.Messages) != 1 {
		t.Fatalf("ctrl+t past the last agent is all of them: %+v %+v", tb.Messages, two.Messages)
	}

	m.openMessage(false)
	d = m.dialog.(*messageDialog)
	d.input.SetValue("only for two")
	d.key(m, tea.KeyPressMsg{Code: '1', Mod: tea.ModAlt})
	d.key(m, tea.KeyPressMsg{Code: '2', Mod: tea.ModAlt})
	d.key(m, keyMsg("enter"))
	if len(two.Messages) != 2 || len(tb.Messages) != 1 {
		t.Fatalf("alt+2 picks agent 2: %+v", two.Messages)
	}

	m.home().Core.ClosePane(tb, two.PaneOf(), nil)
	if len(tb.Inactive) != 2 || tb.Inactive[1].Gone != 2 || tb.Inactive[1].Text != "only for two" {
		t.Fatalf("its tasks should stay, for agent 2: %+v", tb.Inactive)
	}
	m.home().Core.NewAgent(tb, agents.Codex)
	again := tb.ExtraAgents()[0]
	if again.Num != 2 || len(again.Messages) != 0 {
		t.Fatalf("a new agent 2 is not the one they were for: %d %+v", again.Num, again.Messages)
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyF3})
	if v := ansi.Strip(m.View().Content); !strings.Contains(v, "inactive") || !strings.Contains(v, "only for two") {
		t.Fatal("F3 shows the inactive tasks")
	}
	m.msgCursor = 2 // tb's one, then the two inactive: "only for two"
	m.Update(keyMsg("enter"))
	if len(tb.Inactive) != 2 {
		t.Fatal("an inactive task is not put in")
	}
	m.Update(keyMsg("e"))
	d = m.dialog.(*messageDialog)
	d.key(m, keyMsg("enter"))
	if len(tb.Inactive) != 1 || len(again.Messages) != 1 || again.Messages[0].Text != "only for two" || again.Messages[0].Gone != 0 {
		t.Fatalf("e gives it to the agent picked: %+v %+v", tb.Inactive, again.Messages)
	}

	m.home().Core.SaveSession()
	sess, err := state.Load(m.home().Core.Root)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range sess.Tabs {
		if st.ID == tb.ID && (len(st.Inactive) != 1 || st.Inactive[0].Gone != 2) {
			t.Fatalf("inactive tasks are kept: %+v", st.Inactive)
		}
	}
}

func TestCloseBusyTerminal(t *testing.T) {
	m := paneModel(t)
	m.home().Core.Cfg.Shell = "bash --norc --noprofile -i"
	m.runCommand("t t")
	tb := m.Cur()
	p := m.focused(tb)
	p.Shell.Write([]byte("sleep 60\r"))
	for end := time.Now().Add(5 * time.Second); !p.Shell.Busy(); {
		if time.Now().After(end) {
			t.Fatal("command did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, key := range []string{"enter", "esc", "n"} {
		clickOn(t, m, "×", tea.MouseLeft)
		if m.dialog == nil {
			t.Fatal("closing a busy terminal should ask first")
		}
		view := ansi.Strip(m.View().Content)
		if !strings.Contains(view, "Stop and close") || !strings.Contains(view, "Cancel") {
			t.Fatalf("missing terminal close choices: %s", view)
		}
		m.handleKey(keyMsg(key))
		if m.dialog != nil || !slices.Contains(tb.Panes(), p) || !p.Shell.Busy() {
			t.Fatalf("%s should leave the terminal and command running", key)
		}
	}
	m.runCommand("t x")
	m.handleKey(keyMsg("y"))
	if m.dialog != nil || slices.Contains(tb.Panes(), p) {
		t.Fatal("confirmation should close the terminal")
	}
}

// TestLinkedTabsSendEachOtherMessages: the agents of a tab and of one it
// made, in another repository, reach each other with nerdr send --tab,
// and --wait takes the answer from that tab's agent, not from one of the
// same number in its own; a tab not linked is not reached.
func TestLinkedTabsSendEachOtherMessages(t *testing.T) {
	m := paneModel(t)
	c := &m.home().Core
	app, other, lib := c.TabByID("1"), c.TabByID("2"), c.TabByID("3")
	c.LinkTabs(app, lib)
	if a, _ := askNerdr(m, app, hooks.Report{Method: hooks.Message, Tab: "parse", To: 1, Text: "fix the lexer too"}); a.Err != "" ||
		!strings.Contains(a.Text, "in the tab parse") || !strings.Contains(a.Text, "nerdr send --tab 1 1") {
		t.Fatalf("answer %+v", a)
	}
	if len(lib.Messages) != 1 || !lib.Messages[0].Auto || lib.Messages[0].FromTab != "1" ||
		!strings.Contains(lib.Messages[0].Text, "in the nerdr tab login, in "+app.Dir+", which is linked to yours") ||
		!strings.Contains(lib.Messages[0].Text, "fix the lexer too") || !strings.Contains(lib.Messages[0].Text, "nerdr send --tab 1 1") {
		t.Fatalf("parse's agent should get it, saying how to answer: %+v", lib.Messages)
	}
	if a, _ := askNerdr(m, lib, hooks.Report{Method: hooks.Message, Tab: "login", To: 1, Text: "done"}); a.Err != "" {
		t.Fatalf("parse answers: %+v", a)
	}
	// login's own agent 1 is itself; the answer from parse's agent 1 is
	// the one taken.
	if a, _ := askNerdr(m, app, hooks.Report{Method: hooks.Query, What: hooks.QueryReply, To: 1}); a.Text != "" {
		t.Fatalf("no reply from its own tab: %+v", a)
	}
	if a, _ := askNerdr(m, app, hooks.Report{Method: hooks.Query, What: hooks.QueryReply, Tab: "parse", To: 1}); !strings.Contains(a.Text, "done") || len(app.Messages) != 0 {
		t.Fatalf("the reply from parse: %+v, %+v", a, app.Messages)
	}
	if a, _ := askNerdr(m, app, hooks.Report{Method: hooks.Message, Tab: "logout", To: 1, Text: "hi"}); !strings.Contains(a.Err, "no tab linked to yours is called logout") || len(other.Messages) != 0 {
		t.Fatalf("a tab not linked: %+v", a)
	}
	if a, _ := askNerdr(m, other, hooks.Report{Method: hooks.Message, Tab: "parse", To: 1, Text: "hi"}); !strings.Contains(a.Err, "no tab is linked to yours") {
		t.Fatalf("from a tab with none linked: %+v", a)
	}
	if a, _ := askNerdr(m, app, hooks.Report{Method: hooks.Message}); !strings.Contains(a.Text, "Linked tabs") || !strings.Contains(a.Text, "parse, --tab 3 (in /w/parse: 1:claude)") {
		t.Fatalf("the list: %+v", a)
	}
	if !slices.Equal(app.Linked, []string{"3"}) || !slices.Equal(lib.Linked, []string{"1"}) {
		t.Fatalf("links %v %v", app.Linked, lib.Linked)
	}
}

// TestTabNewLinksTheTabs: the tab an agent has nerdr make for it is linked
// to the agent's, and the agent is told it can send to it.
func TestTabNewLinksTheTabs(t *testing.T) {
	m := paneModel(t)
	c := &m.home().Core
	tb := m.Cur()
	c.TabMade(core.TabMadeMsg{From: tb, Branch: "lib-fix", Kind: agents.Claude, Task: "fix it there too",
		Plan: workspace.Plan{Branch: "lib-fix", Dir: t.TempDir()}})
	nt := c.Tabs[len(c.Tabs)-1]
	if nt.Name != "lib-fix" || !slices.Contains(tb.Linked, nt.ID) || !slices.Contains(nt.Linked, tb.ID) {
		t.Fatalf("not linked: %v %v", tb.Linked, nt.Linked)
	}
	if len(tb.Messages) == 0 || !strings.Contains(tb.Messages[len(tb.Messages)-1].Text, "nerdr send --tab "+nt.ID+" 1") {
		t.Fatalf("the agent should be told: %+v", tb.Messages)
	}
}

// TestWaitKeepsToTheTabSentTo: nerdr send --wait, given a linked tab's
// name, waits on the tab it sent to, though that tab is renamed and
// another linked one takes its name before the answer comes.
func TestWaitKeepsToTheTabSentTo(t *testing.T) {
	m := paneModel(t)
	c := &m.home().Core
	app, other, lib := c.TabByID("1"), c.TabByID("2"), c.TabByID("3")
	c.LinkTabs(app, lib)
	c.LinkTabs(app, other)
	if a, _ := askNerdr(m, app, hooks.Report{Method: hooks.Message, Tab: "parse", To: 1, Text: "which schema?"}); a.Err != "" {
		t.Fatalf("send: %+v", a)
	}
	lib.Name, other.Name = "lexer", "parse"
	if a, _ := askNerdr(m, other, hooks.Report{Method: hooks.Message, Tab: "1", To: 1, Text: "not this one"}); a.Err != "" {
		t.Fatalf("from the other: %+v", a)
	}
	if a, _ := askNerdr(m, lib, hooks.Report{Method: hooks.Message, Tab: "1", To: 1, Text: "v2"}); a.Err != "" {
		t.Fatalf("the answer: %+v", a)
	}
	if a, _ := askNerdr(m, app, hooks.Report{Method: hooks.Query, What: hooks.QueryReply, Tab: "parse", To: 1}); !strings.Contains(a.Text, "v2") {
		t.Fatalf("the reply from the tab sent to: %+v", a)
	}
}

// TestLinkedTabNamedWithSpaces: the command a message gives for an answer
// names the tab by its ID, which a name with spaces would break.
func TestLinkedTabNamedWithSpaces(t *testing.T) {
	m := paneModel(t)
	c := &m.home().Core
	app, lib := c.TabByID("1"), c.TabByID("3")
	app.Name = "API arbeid; rm"
	c.LinkTabs(app, lib)
	if a, _ := askNerdr(m, app, hooks.Report{Method: hooks.Message, Tab: "parse", To: 1, Text: "hi"}); a.Err != "" {
		t.Fatalf("send: %+v", a)
	}
	if txt := lib.Messages[0].Text; !strings.Contains(txt, "nerdr send --tab 1 1") || strings.Contains(txt, "--tab API") {
		t.Fatalf("the command to answer: %s", txt)
	}
}

// TestSpinoffFromASecondAgentAnswersIt: a part spun off by the tab's
// agent 2 links the tabs, and the new agent is told to answer agent 2.
func TestSpinoffFromASecondAgentAnswersIt(t *testing.T) {
	m := paneModel(t)
	fakeAgent(m, agents.Codex)
	c := &m.home().Core
	tb := m.Cur()
	c.NewAgent(tb, agents.Codex)
	two := tb.ExtraAgents()[0]
	pt := spinoff.Part{Branch: "lib", Prompt: "fix it there", Summary: "lib", From: two.ID}
	tb.Spinoff = &spinoff.Pending{Next: []spinoff.Part{pt}}
	c.SpinoffMade(core.SpinoffMsg{T: tb, Kind: agents.Claude, Outcome: spinoff.Outcome{Part: pt, Branch: "lib"},
		Plan: workspace.Plan{Branch: "lib", Dir: t.TempDir()}})
	nt := c.Tabs[len(c.Tabs)-1]
	if nt.Name != "lib" || !slices.Contains(tb.Linked, nt.ID) {
		t.Fatalf("not linked: %v", tb.Linked)
	}
	var given []string
	for _, msg := range nt.Messages {
		given = append(given, msg.Text)
	}
	given = append(given, nt.Said...)
	want := fmt.Sprintf(`nerdr send --tab %s 2 "…"`, tb.ID)
	if !strings.Contains(strings.Join(given, "\n"), want) {
		t.Fatalf("the new agent should be told %s: %q", want, given)
	}
}

// TestFrameNamesTheModel: the frame says the model after the agent's name,
// cut short or left out before it takes the buttons' place.
func TestFrameNamesTheModel(t *testing.T) {
	m := paneModel(t)
	fakeAgent(m, agents.Codex)
	tb := m.Cur()
	tb.Usage = &usage.Report{Model: "Opus 5.6"}
	m.home().Core.NewAgent(tb, agents.Codex)
	two := tb.ExtraAgents()[0]
	two.Model = "gpt-6.3-astra"
	for _, c := range []struct {
		width int
		wants []string
	}{
		{145, []string{"1:claude · Opus 5.6 ", "2:codex ", "+plugins"}}, // the buttons first
		{220, []string{"1:claude · Opus 5.6 ", "2:codex · gpt-6.3-astra ", "+plugins"}},
	} {
		m.Update(tea.WindowSizeMsg{Width: c.width, Height: 24})
		v := ansi.Strip(m.View().Content)
		for _, want := range c.wants {
			if !strings.Contains(v, want) {
				t.Errorf("%d wide: no %q in the frames:\n%s", c.width, want, v)
			}
		}
	}
	p := two.PaneOf()
	for _, c := range []struct {
		title string
		room  int
		want  string
	}{
		{"2:codex", 16, "2:codex · gpt-6.3-astra"},
		{"2:codex", 12, "2:codex · gpt-6.3-…"},
		{"2:codex", 10, "2:codex"},
		{"2:codex · tester", 30, "2:codex · gpt-6.3-astra · tester"},
		{"", 30, ""},
	} {
		if got := ansi.Strip(withModel(c.title, p, c.room)); got != c.want {
			t.Errorf("%q with room for %d: %q, want %q", c.title, c.room, got, c.want)
		}
	}
}
