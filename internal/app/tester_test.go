package app

import (
	"strings"
	"testing"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/config"
	"github.com/nerdr-dev/nerdr/internal/core"

	"github.com/charmbracelet/x/ansi"
)

// TestTesterPanePicksAgentAndModel covers +tester's pane: it lists the
// agents to test with, the configured one first, each with its model;
// m picks codex's model, which is kept in [tester.models], not
// [review.models], and the tester starts with it, in place of that pane.
func TestTesterPanePicksAgentAndModel(t *testing.T) {
	m := testModel(t)
	argvAgent(t, m)
	tb := reviewOn(t, m)
	m.home().Core.Cfg.Tester.Agent = "codex"
	m.runCommand("t e")
	p := m.focused(tb)
	if p.Kind != core.PaneReview || !p.Tester || p.A != nil {
		t.Fatalf("t e opened %+v", p)
	}
	view := ansi.Strip(strings.Join(m.reviewPaneLines(tb, p, 120, 30), "\n"))
	if !strings.Contains(view, "Take over the testing of") || !strings.Contains(view, "1  codex · the config's choice") {
		t.Fatalf("the pane:\n%s", view)
	}
	m.reviewerCursor = 0
	m.handleKey(keyMsg("m"))
	if m.reviewPick == nil || m.reviewPick.kind != agents.Codex || !m.reviewPick.tester() {
		t.Fatal("m picks codex's model for the tester")
	}
	m.home().Core.OnModels(core.ModelsMsg{Kind: agents.Codex, Models: []agents.AgentModel{{ID: "gpt-6-luna"}, {ID: "gpt-6-astra"}}})
	for _, r := range "astra" {
		m.handleKey(keyMsg(string(r)))
	}
	if view := ansi.Strip(strings.Join(m.reviewPaneLines(tb, p, 120, 30), "\n")); !strings.Contains(view, "Test the tab's work with codex") {
		t.Fatalf("the model pick:\n%s", view)
	}
	settle(m, m.handleKey(keyMsg("enter")))
	if m.reviewPick != nil || m.home().Core.Cfg.Tester.Models[agents.Codex] != "gpt-6-astra" || m.home().Core.Cfg.Review.Models[agents.Codex] != "" {
		t.Fatalf("kept: tester %v, review %v", m.home().Core.Cfg.Tester.Models, m.home().Core.Cfg.Review.Models)
	}
	if cfg, err := config.Load(); err != nil || cfg.Tester.Models[agents.Codex] != "gpt-6-astra" {
		t.Fatalf("saved %v, %v", cfg.Tester.Models, err)
	}
	// Started with it, in a pane of its own; the config saved above is read
	// again, without the stand-in, so the command line is not looked at.
	ts := m.home().Core.TesterOf(tb)
	if ts == nil || ts.Agent != agents.Codex || ts.Model != "gpt-6-astra" || ts.PaneOf() == nil || ts.PaneOf().Kind != core.PaneAgent {
		t.Fatalf("no tester in a pane: %+v", ts)
	}
	for _, q := range tb.Panes() {
		if q.Tester && q.A == nil {
			t.Fatal("the pick pane is left beside the tester")
		}
	}
	t.Cleanup(func() { m.home().Core.ClosePane(tb, ts.PaneOf(), nil) })
}
