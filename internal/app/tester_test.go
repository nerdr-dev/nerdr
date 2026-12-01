package app

import (
	"os"
	"path/filepath"
	"strconv"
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
	// The stand-in in the config file too: core reads the file again once
	// the model is saved, and would start the real codex otherwise, which
	// CI does not have.
	var cmd []string
	for _, a := range m.home().Core.Cfg.Agents[agents.Codex].Command {
		cmd = append(cmd, strconv.Quote(a))
	}
	if err := os.MkdirAll(filepath.Dir(config.Path()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.Path(), []byte("[agents.codex]\ncommand = ["+strings.Join(cmd, ", ")+"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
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
	// Started with it, in a pane of its own.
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

// TestModelPickStaysInItsPane: a model picked in the tester's pane is
// that pane's alone: a review pane beside it lists its reviewers, and its
// keys pick one, rather than the tester's model; a new review drops it.
func TestModelPickStaysInItsPane(t *testing.T) {
	m := testModel(t)
	argvAgent(t, m)
	tb := reviewOn(t, m)
	m.runCommand("t e")
	tp := m.focused(tb)
	m.reviewerCursor = 0
	m.handleKey(keyMsg("m"))
	if !m.pickingIn(tp) {
		t.Fatal("m picks a model in the tester's pane")
	}
	rp := &core.PaneTab{Kind: core.PaneReview, Of: tb}
	if m.pickingIn(rp) {
		t.Fatal("the pick is every pane's")
	}
	view := ansi.Strip(strings.Join(m.reviewPaneLines(tb, rp, 120, 30), "\n"))
	if strings.Contains(view, "with the model:") || !strings.Contains(view, "Review ") {
		t.Fatalf("the review pane shows the tester's pick:\n%s", view)
	}
	m.runCommand("t r")
	if m.reviewPick != nil {
		t.Fatal("a new review pane kept the tester's pick")
	}
}
