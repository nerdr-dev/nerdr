package app

import (
	"strings"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/codereview"
	"github.com/nerdr-dev/nerdr/internal/config"
	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/hooks"
	"github.com/nerdr-dev/nerdr/internal/state"
)

// TestReviewWaitsForReady: with when = "ready" a turn that changed the
// worktree starts no review until the agent says its work is ready; then
// one starts at the end of its turn, told what the agent wants looked at.
// An agent without the skill is reviewed after every such turn instead.
func TestReviewWaitsForReady(t *testing.T) {
	m := testModel(t)
	m.home().Core.Cfg.Install = config.InstallHome
	m.home().Core.Cfg.Review = config.Review{Auto: true, When: config.WhenReady, Agent: "codex", Rounds: 2}
	// cat stands in for codex, which CI does not have.
	m.home().Core.Cfg.Agents = map[agents.Kind]agents.Spec{agents.Codex: {Command: []string{"cat"}}}
	tb := m.Cur()
	tb.Dir = t.TempDir()
	tb.Light = core.StIdle

	if m.home().Core.AfterTurn(tb) != nil {
		t.Fatal("a turn the agent did not call ready in started a review")
	}
	tb.Light = core.StWorking
	if m.home().Core.OnReady(hooks.Report{Method: hooks.RequestReview, Pane: tb.HookKey(), Focus: "the locking"}) != nil {
		t.Fatal("ready mid-turn should wait for the turn to end")
	}
	if tb.ReviewAsk == nil || tb.ReviewAsk.Focus != "the locking" {
		t.Fatalf("ready not kept: %v", tb.ReviewAsk)
	}
	tb.Light = core.StDone
	if m.home().Core.AfterTurn(tb) == nil {
		t.Fatal("the end of the turn ready was said in should look at the worktree")
	}
	// The agent is done, and the review not started: the look that starts
	// it is on its way, and the work in the tab goes on.
	if !tb.WorkGoesOn() {
		t.Fatal("work over while the look that starts the review is on its way")
	}
	m.home().Core.OnTree(core.TreeMsg{T: tb, Why: core.TreeAuto, Changed: true, Tree: "t1"})
	t.Cleanup(func() { m.home().Core.EndReview(tb, "done", false) })
	if tb.Review == nil || tb.Review.Focus != "the locking" || tb.ReviewAsk != nil || tb.ReviewLook {
		t.Fatalf("review %+v, ask %v, look %v", tb.Review, tb.ReviewAsk, tb.ReviewLook)
	}
	if !tb.WorkGoesOn() {
		t.Fatal("work over while the review goes on")
	}
	if p := tb.Review.Seats[0].R.PaneOf(); p == nil || p.Kind != core.PaneReview || m.focused(tb) == p {
		t.Fatalf("the reviewer should have a pane of its own, leaving the keyboard where it was: %+v", p)
	}
	m.home().Core.EndReview(tb, "done", false)
	if len(tb.Panes()) != 1 {
		t.Fatalf("the reviewer's pane should go with the review: %d panes", len(tb.Panes()))
	}
	if v := strings.Join(m.reviewPaneLines(tb, &core.PaneTab{Kind: core.PaneReview, Of: tb}, 120, 40), "\n"); !strings.Contains(v, "says its work is ready") {
		t.Errorf("a review pane should say when a review starts by itself:\n%s", v)
	}

	// Without the skill there is nothing to wait for.
	m.home().Core.Cfg.EnabledSkills = []string{"nerdr-explain"}
	if m.home().Core.AfterTurn(tb) == nil {
		t.Fatal("an agent without nerdr-request-review should be reviewed after a turn")
	}
}

// TestReadyWithAutoOff: with auto off, a turn starts no review, but an
// agent saying its work is ready does, the user having asked for one.
func TestReadyWithAutoOff(t *testing.T) {
	m := testModel(t)
	tb := m.Cur()
	tb.Dir = t.TempDir()
	tb.Light = core.StIdle
	if m.home().Core.AfterTurn(tb) != nil {
		t.Fatal("a turn with auto off started a review")
	}
	if m.home().Core.OnReady(hooks.Report{Method: hooks.RequestReview, Pane: tb.HookKey(), Focus: "the locking"}) == nil || tb.ReviewAsk == nil {
		t.Fatal("ready with auto off should look at the worktree for a review")
	}
	// Nothing to review: the look settles it.
	tb.Light = core.StDone
	m.home().Core.OnTree(core.TreeMsg{T: tb, Why: core.TreeAuto})
	if tb.Review != nil || tb.ReviewLook {
		t.Fatalf("review %+v, look %v with nothing to review", tb.Review, tb.ReviewLook)
	}
	// The user and the agent, which waits for findings, are both told.
	if !strings.Contains(m.toastText, "nothing to review") {
		t.Fatalf("toast %q", m.toastText)
	}
	if len(tb.Messages) != 1 || tb.Messages[0].Text != codereview.NothingPrompt || !tb.Messages[0].Auto {
		t.Fatalf("messages %+v", tb.Messages)
	}
	tb.Messages = nil
	if tb.WorkGoesOn() {
		t.Fatal("work goes on with nothing to review")
	}
}

// TestReadyAsReviewed: an agent that asks for a review of work just as the
// last review saw it is reviewed again — it was told findings would come,
// and a review started by itself at the end of a turn is not.
func TestReadyAsReviewed(t *testing.T) {
	m := testModel(t)
	// cat stands in for codex, which CI does not have.
	m.home().Core.Cfg.Agents = map[agents.Kind]agents.Spec{agents.Codex: {Command: []string{"cat"}}}
	m.home().Core.Cfg.Review = config.Review{Auto: true, When: config.WhenTurn, Agent: "codex", Rounds: 2}
	tb := m.Cur()
	tb.Dir = t.TempDir()
	tb.Light = core.StIdle
	tb.Reviewed = "t1"

	m.home().Core.OnTree(core.TreeMsg{T: tb, Why: core.TreeAuto, Changed: true, Tree: "t1"})
	if tb.Review != nil {
		t.Fatal("a turn's end reviewed work again as the last review saw it")
	}

	tb.Light = core.StWorking
	m.home().Core.OnReady(hooks.Report{Method: hooks.RequestReview, Pane: tb.HookKey(), Reviewers: []hooks.Reviewer{{Kind: "codex"}}})
	tb.Light = core.StIdle
	m.home().Core.OnTree(core.TreeMsg{T: tb, Why: core.TreeAuto, Changed: true, Tree: "t1"})
	t.Cleanup(func() { m.home().Core.EndReview(tb, "done", false) })
	if tb.Review == nil || !tb.Review.Asked || tb.ReviewAsk != nil {
		t.Fatalf("an asked-for review of work as last reviewed did not start: review %+v, ask %v", tb.Review, tb.ReviewAsk)
	}
}

// TestLastRoundsFindings: the last round's findings go where send_findings
// says, from a reviewer in a sandbox to the user; and what the agent fixes
// then starts no other review by itself, turn after turn, until it is given
// something else to do.
func TestLastRoundsFindings(t *testing.T) {
	for _, x := range []struct {
		name, send string
		sandboxed  bool
		auto       bool
	}{
		{"auto", config.FindingsAuto, false, true},
		{"ask", config.FindingsAsk, false, false},
		{"from a sandbox", config.FindingsAuto, true, false},
	} {
		t.Run(x.name, func(t *testing.T) {
			m := testModel(t)
			c := &m.home().Core
			c.Cfg.Review = config.Review{Auto: true, When: config.WhenTurn, Agent: "codex", Rounds: 2, SendFindings: x.send}
			tb := runningTab(t, m)
			tb.Messages = []state.Message{{Text: "queued task"}}
			r := &core.Tab{AgentState: core.Agent{Tab: state.Tab{ID: "r", Agent: "codex"}, InSandbox: x.sandboxed}, ReviewOf: tb}
			tb.Review = &core.ReviewRun{Seats: []*core.Seat{{R: r}}, Round: 2, Rounds: 2, Tree: "t1"}
			c.OnReview(hooks.Report{Pane: r.HookKey(), Review: &codereview.Result{Verdict: codereview.Changes, Summary: "a bug",
				Findings: []codereview.Finding{{File: "a.go", Severity: codereview.High, Text: "fix it"}}}})
			if tb.Review != nil || len(tb.Messages) != 2 {
				t.Fatalf("review %v, messages %+v", tb.Review != nil, tb.Messages)
			}
			at := 1
			if x.auto {
				at = 0 // ahead of what waited for the review
			}
			fix := tb.Messages[at]
			if !codereview.IsFixPrompt(fix.Text) || fix.Auto != x.auto || (tb.ReviewDone == nil) != x.auto {
				t.Fatalf("findings %+v, asked about %v", fix, tb.ReviewDone != nil)
			}

			// Sent, and fixed in one turn after another.
			tb.Messages = nil
			c.SetLast(tb, fix.Text)
			for range 3 {
				if c.AfterTurn(tb) != nil || tb.ReviewLook {
					t.Fatal("the fixes for the last round started another review")
				}
			}
			reply := make(chan hooks.Answer, 1)
			c.OnReady(hooks.Report{Method: hooks.RequestReview, Pane: tb.HookKey(), Reply: reply})
			if a := <-reply; !strings.Contains(a.Err, "Do not ask again") {
				t.Fatalf("the agent asked for another round: %+v", a)
			}
			c.SetLast(tb, "now something else")
			if c.AfterTurn(tb) == nil {
				t.Fatal("other work should be reviewed again")
			}
		})
	}
}

// TestRemarksStartNoReview: what the agent changes for the remarks of an
// approval is not reviewed by itself, for new remarks without end; asked
// for by the agent, such reviews count as rounds.
func TestRemarksStartNoReview(t *testing.T) {
	m := testModel(t)
	c := &m.home().Core
	c.Cfg.Review = config.Review{Auto: true, When: config.WhenTurn, Agent: "codex", Rounds: 2, SendFindings: config.FindingsAuto}
	tb := runningTab(t, m)
	approve := func(round int, asked bool) {
		t.Helper()
		r := &core.Tab{AgentState: core.Agent{Tab: state.Tab{ID: "r", Agent: "codex"}}, ReviewOf: tb}
		tb.Review = &core.ReviewRun{Seats: []*core.Seat{{R: r}}, Round: round, Rounds: 2, Asked: asked, Tree: "t1"}
		c.OnReview(hooks.Report{Pane: r.HookKey(), Review: &codereview.Result{Verdict: codereview.Approve, Summary: "fine",
			Findings: []codereview.Finding{{File: "a.go", Severity: codereview.Low, Text: "a remark"}}}})
		if tb.Review != nil || len(tb.Messages) != 1 || !tb.Messages[0].Auto {
			t.Fatalf("the remarks should go to the agent: %+v", tb.Messages)
		}
		fix := tb.Messages[0].Text
		tb.Messages = nil
		c.SetLast(tb, fix)
		if c.AfterTurn(tb) != nil || tb.ReviewLook {
			t.Fatal("the changes for the remarks started another review")
		}
	}
	approve(1, false)
	c.SetLast(tb, "now something else")
	if c.AfterTurn(tb) == nil {
		t.Fatal("other work should be reviewed")
	}
	tb.ReviewLook = false
	approve(1, true)
	approve(2, true)
	reply := make(chan hooks.Answer, 1)
	c.OnReady(hooks.Report{Method: hooks.RequestReview, Pane: tb.HookKey(), Reply: reply})
	if a := <-reply; !strings.Contains(a.Err, "Do not ask again") {
		t.Fatalf("asked for past the rounds: %+v", a)
	}
}

// TestReadyWithDevServer: an agent whose turn is over with a command left
// running, such as a dev server that never ends (StBackground), has the
// review it asked for at once; one that starts by itself still waits.
func TestReadyWithDevServer(t *testing.T) {
	m := testModel(t)
	// cat stands in for codex, which CI does not have.
	m.home().Core.Cfg.Agents = map[agents.Kind]agents.Spec{agents.Codex: {Command: []string{"cat"}}}
	m.home().Core.Cfg.Review = config.Review{Auto: true, When: config.WhenTurn, Agent: "codex", Rounds: 2}
	tb := m.Cur()
	tb.Dir = t.TempDir()
	tb.Light = core.StBackground

	m.home().Core.OnTree(core.TreeMsg{T: tb, Why: core.TreeAuto, Changed: true, Tree: "t1"})
	if tb.Review != nil {
		t.Fatal("a review that starts by itself started beside a command still running")
	}

	if m.home().Core.OnReady(hooks.Report{Method: hooks.RequestReview, Pane: tb.HookKey()}) == nil {
		t.Fatal("ready said with only a command running should look at the worktree at once")
	}
	m.home().Core.OnTree(core.TreeMsg{T: tb, Why: core.TreeAuto, Changed: true, Tree: "t1"})
	t.Cleanup(func() { m.home().Core.EndReview(tb, "done", false) })
	if tb.Review == nil || !tb.Review.Asked {
		t.Fatalf("the review asked for waited for the dev server: review %+v, ask %v", tb.Review, tb.ReviewAsk)
	}
}

// TestReadyWithTwoReviewers: an agent that names two reviewers has them
// review together, in the same round; a kind named twice, with no model
// to tell them apart, reviews once.
func TestReadyWithTwoReviewers(t *testing.T) {
	m := testModel(t)
	// cat stands in for codex and agy, which CI does not have.
	m.home().Core.Cfg.Agents = map[agents.Kind]agents.Spec{agents.Codex: {Command: []string{"cat"}}, agents.Antigravity: {Command: []string{"cat"}}}
	tb := m.Cur()
	tb.Dir = t.TempDir()
	tb.Light = core.StWorking
	m.home().Core.OnReady(hooks.Report{Method: hooks.RequestReview, Pane: tb.HookKey(), Reviewers: []hooks.Reviewer{
		{Kind: "codex"}, {Kind: "agy"}, {Kind: "codex"}}})
	if a := tb.ReviewAsk; a == nil || len(a.By) != 2 {
		t.Fatalf("ask = %+v", a)
	}
	tb.Light = core.StIdle
	m.home().Core.OnTree(core.TreeMsg{T: tb, Why: core.TreeAuto, Changed: true, Tree: "t1"})
	t.Cleanup(func() { m.home().Core.EndReview(tb, "done", false) })
	if tb.Review == nil || len(tb.Review.Seats) != 2 || !tb.Review.Asked || tb.Review.Round != 1 || tb.Review.Rounds != m.home().Core.AskedRoundsLimit() {
		t.Fatalf("review = %+v", tb.Review)
	}
	if a, b := tb.Review.Seats[0].R.Agent, tb.Review.Seats[1].R.Agent; a != agents.Codex || b != agents.Antigravity {
		t.Fatalf("reviewers %s and %s", a, b)
	}
}

// TestReadyWithTwoOfAKind: two reviewers of one kind with models of
// their own review side by side, told apart by their models; the same
// kind with the same model reviews once.
func TestReadyWithTwoOfAKind(t *testing.T) {
	m := testModel(t)
	// cat stands in for codex, which CI does not have.
	c := &m.home().Core
	c.Cfg.Agents = map[agents.Kind]agents.Spec{agents.Codex: {Command: []string{"cat"}}}
	c.AgentModels = map[agents.Kind]core.ModelList{agents.Codex: {
		Models: []agents.AgentModel{{ID: "astra-6.2"}, {ID: "gemini-neon"}}, At: time.Now()}}
	tb := m.Cur()
	tb.Dir = t.TempDir()
	tb.Light = core.StWorking
	c.OnReady(hooks.Report{Method: hooks.RequestReview, Pane: tb.HookKey(), Reviewers: []hooks.Reviewer{
		{Kind: "codex", Model: "astra-6.2"}, {Kind: "codex", Model: "gemini-neon"}, {Kind: "codex", Model: "ASTRA-6.2"}}})
	if a := tb.ReviewAsk; a == nil || len(a.By) != 2 {
		t.Fatalf("ask = %+v", a)
	}
	tb.Light = core.StIdle
	c.OnTree(core.TreeMsg{T: tb, Why: core.TreeAuto, Changed: true, Tree: "t1"})
	t.Cleanup(func() { c.EndReview(tb, "done", false) })
	run := tb.Review
	if run == nil || len(run.Seats) != 2 {
		t.Fatalf("review = %+v", run)
	}
	a, b := run.Seats[0].R, run.Seats[1].R
	if a.ID == b.ID {
		t.Fatalf("both reviewers are %s", a.ID)
	}
	if run.Name(a) != "codex (astra-6.2)" || run.Name(b) != "codex (gemini-neon)" {
		t.Fatalf("reviewers %q and %q", run.Name(a), run.Name(b))
	}
	if got := c.ReviewerNames(tb); got != "codex (astra-6.2) and codex (gemini-neon)" {
		t.Fatalf("names %q", got)
	}
}

// TestClaudeIsToldToSayReady: claude's system prompt asks it to use
// nerdr-request-review only while a review waits for it, and never a reviewer's.
func TestClaudeIsToldToSayReady(t *testing.T) {
	m := testModel(t)
	m.home().Core.Cfg.Install = config.InstallHome
	tb := m.Cur()
	has := func(tb *core.Tab) bool {
		args := m.home().Core.ClaudeNote(tb)
		return len(args) == 2 && strings.Contains(args[1], "nerdr-request-review")
	}
	if has(tb) {
		t.Fatal("told about nerdr-request-review with auto off")
	}
	m.home().Core.Cfg.Review = config.Review{Auto: true, When: config.WhenReady}
	if !has(tb) || !strings.Contains(m.home().Core.ClaudeNote(tb)[1], "nerdr-spinoff") {
		t.Fatalf("both notes expected: %q", m.home().Core.ClaudeNote(tb))
	}
	if has(&core.Tab{AgentState: core.Agent{Tab: tb.Tab}, ReviewOf: tb}) {
		t.Fatal("a reviewer was told to ask for a review")
	}
	m.home().Core.Cfg.Review.When = config.WhenTurn
	if has(tb) {
		t.Fatal("told about nerdr-request-review with when = turn")
	}
}

// TestAskedReviewsCountAsRounds: the reviews an agent asks for in a row,
// each ending in findings, count as the rounds of one review: the last
// round's findings go to the agent as the others do, and the agent asking
// again is told to stop, until the user types to it.
func TestAskedReviewsCountAsRounds(t *testing.T) {
	m := testModel(t)
	// cat stands in for codex, which CI does not have.
	m.home().Core.Cfg.Agents = map[agents.Kind]agents.Spec{agents.Codex: {Command: []string{"cat"}}}
	m.home().Core.Cfg.Review.Rounds = 2
	tb := runningTab(t, m)
	tb.Dir = t.TempDir()
	ask := func() hooks.Answer {
		t.Helper()
		reply := make(chan hooks.Answer, 1)
		tb.Light = core.StWorking
		m.home().Core.OnReady(hooks.Report{Method: hooks.RequestReview, Pane: tb.HookKey(), Reply: reply,
			Reviewers: []hooks.Reviewer{{Kind: "codex"}}})
		return <-reply
	}
	start := func(n int, tree string) *core.ReviewRun {
		t.Helper()
		if a := ask(); a.Err != "" {
			t.Fatalf("round %d refused: %s", n, a.Err)
		}
		tb.Light = core.StIdle
		m.home().Core.OnTree(core.TreeMsg{T: tb, Why: core.TreeAuto, Changed: true, Tree: tree})
		run := tb.Review
		if run == nil || !run.Asked || run.Round != n || run.Rounds != 2 {
			t.Fatalf("round %d: review %+v", n, run)
		}
		return run
	}
	finish := func(run *core.ReviewRun, tree string) {
		t.Helper()
		res := &codereview.Result{Verdict: codereview.Changes, Summary: "One bug",
			Findings: []codereview.Finding{{File: "a.go", Severity: codereview.High, Text: "fix " + tree}}}
		m.home().Core.OnReview(hooks.Report{Pane: run.Seats[0].R.HookKey(), Review: res})
		if tb.Review != nil {
			t.Fatalf("round %d: the review should end", run.Round)
		}
	}
	round := func(n int, tree string) {
		t.Helper()
		finish(start(n, tree), tree)
		if got := tb.AskedRoundsNow(); got != n {
			t.Fatalf("round %d: asked rounds %d", n, got)
		}
	}

	round(1, "t1")
	msg := tb.Messages[0]
	if !msg.Auto || !strings.Contains(msg.Text, "round 1 of 2") || !strings.Contains(msg.Text, "request-review --agent codex") {
		t.Fatalf("round 1's findings should go to the agent, with how to ask again:\n%s", msg.Text)
	}
	tb.Messages = nil

	finish(start(2, "t2"), "t2")
	msg = tb.Messages[0]
	if !msg.Auto || tb.ReviewDone != nil || !strings.Contains(msg.Text, "round 2 of 2") ||
		strings.Contains(msg.Text, "request-review") || !strings.Contains(msg.Text, "last round") {
		t.Fatalf("the last round's findings should go to the agent, with no way to ask again: auto %v, done %v\n%s", msg.Auto, tb.ReviewDone != nil, msg.Text)
	}
	tb.Messages, tb.ReviewDone = nil, nil

	if a := ask(); a.Err == "" || !strings.Contains(a.Err, "Do not ask again") || tb.ReviewAsk != nil {
		t.Fatalf("a third round in a row should be refused: %+v, ask %+v", a, tb.ReviewAsk)
	}

	// The findings taken up, as the queue sends them and as Claude's log
	// keeps them, in a paste's tag, count on; a line typed in the
	// agent's input box, not sent, is no prompt.
	c := &m.home().Core
	fix := codereview.FixPrompt([]codereview.Review{{Agent: "codex", Result: codereview.Result{Verdict: codereview.Changes, Summary: "s"}}}, 2, 2)
	c.SetLast(tb, fix)
	c.NoteLast(tb, "<pasted_content id=\"ab12\">\n"+fix+"\n</pasted_content>", time.Now())
	if n := tb.AskedRoundsNow(); n != 2 {
		t.Fatalf("the findings taken up should count on, asked rounds %d", n)
	}

	// Another prompt counts afresh: the user's, as Claude's log has it, or
	// one from the queue.
	c.NoteLast(tb, "go on with the next step", time.Now())
	if n := tb.AskedRoundsNow(); n != 0 {
		t.Fatalf("the user's prompt should count afresh, asked rounds %d", n)
	}
	round(1, "t3")
	tb.Messages = nil
	round(2, "t4")
	tb.Messages, tb.ReviewDone = nil, nil
	c.SetLast(tb, "a task from the queue")
	if n := tb.AskedRoundsNow(); n != 0 {
		t.Fatalf("a task from the queue should count afresh, asked rounds %d", n)
	}

	// A prompt taken while the reviewer looks: the round's findings come,
	// but count for nothing.
	run := start(1, "t5")
	c.SetLast(tb, "and this too")
	finish(run, "t5")
	if n := tb.AskedRoundsNow(); n != 0 {
		t.Fatalf("a round the agent took another prompt during should not count, asked rounds %d", n)
	}
}
