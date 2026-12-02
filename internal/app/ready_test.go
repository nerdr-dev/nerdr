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
	if tb.Review == nil || len(tb.Review.Seats) != 2 || !tb.Review.Asked || tb.Review.Rounds != 1 {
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
