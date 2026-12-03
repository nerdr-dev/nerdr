package app

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/core"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// The tab's tester (see core's tester.go): an agent beside the tab's own
// that takes over its testing. +tester opens a pane to pick it in, as
// +review does a reviewer: the agents to test with, the configured one
// first, each with its model; once one is picked, the tester starts in
// that pane. With a tester running, +tester goes to its pane; closing that
// pane stops it.

// startTester opens the pane to pick the tab's tester in, or goes to the
// tester, or to that pane, when there is one.
func (m *Model) startTester() tea.Cmd {
	t := m.Cur()
	if t == nil {
		return nil
	}
	if why := m.commandOff("t e"); why != "" {
		m.toast(why)
		return nil
	}
	if ts := m.machineOf(t).Core.TesterOf(t); ts != nil {
		return m.goToAgent(ts)
	}
	for _, p := range t.Panes() {
		if p.Kind == core.PaneReview && p.Tester && p.A == nil {
			return m.goToPane(t, p)
		}
	}
	m.reviewerCursor = 0
	if m.reviewPick != nil && m.reviewPick.tester() {
		m.reviewPick = nil
	}
	cmds := []tea.Cmd{m.do(core.OpenTesterPane{T: m.fleet.Ref(t)})}
	for _, k := range m.testerKinds(t) {
		cmds = append(cmds, m.do(core.AskModels{Kind: k}))
	}
	return tea.Batch(cmds...)
}

// startTesterWith starts tab t's tester, agent k with model, in pane p,
// where it was picked; picked, a model of "" is the agent's own, else the
// config's.
func (m *Model) startTesterWith(t *core.Tab, p *core.PaneTab, k agents.Kind, model string, picked bool) tea.Cmd {
	return m.do(core.StartTester{T: m.fleet.Ref(t.Owner()), Kind: k, Model: model, ModelSet: picked, P: m.fleet.PaneRef(p)})
}

// testerKinds are the agents that can test t's work: the one the config
// picks first, then the others installed; only sandboxed ones for a tab
// in a sandbox.
func (m *Model) testerKinds(t *core.Tab) []agents.Kind {
	c := &m.machineOf(t).Core
	o := t.Owner()
	var kinds []agents.Kind
	for _, k := range append([]agents.Kind{c.TesterKind(o)}, c.Available()...) {
		if c.TesterConfined(o) && !c.SandboxedKind(k) {
			continue
		}
		if !slices.Contains(kinds, k) {
			kinds = append(kinds, k)
		}
	}
	return kinds
}

// testerPickKey handles a key in pane p of t's while it lists the agents
// to test with.
func (m *Model) testerPickKey(t *core.Tab, p *core.PaneTab, msg tea.KeyMsg) tea.Cmd {
	k := msg.String()
	if k == "esc" || k == "q" {
		return tea.Batch(m.do(core.DropPane{P: m.fleet.PaneRef(p)}), m.resize())
	}
	kinds := m.testerKinds(t)
	if len(kinds) == 0 {
		return nil
	}
	m.reviewerCursor = min(max(m.reviewerCursor, 0), len(kinds)-1)
	switch k {
	case "up", "k":
		m.reviewerCursor = max(m.reviewerCursor-1, 0)
	case "down", "j":
		m.reviewerCursor = min(m.reviewerCursor+1, len(kinds)-1)
	case "enter":
		return m.startTesterWith(t, p, kinds[m.reviewerCursor], "", false)
	case "m":
		return m.openModelPick(kinds[m.reviewerCursor], p)
	default:
		if n, err := strconv.Atoi(k); err == nil && n >= 1 && n <= len(kinds) {
			m.reviewerCursor = n - 1
			return m.startTesterWith(t, p, kinds[n-1], "", false)
		}
	}
	return nil
}

// testerPaneLines draws pane p of t's, w×h inside its frame, while it
// lists the agents to test with.
func (m *Model) testerPaneLines(t *core.Tab, p *core.PaneTab, w, h int) []string {
	c := &m.machineOf(t).Core
	o := t.Owner()
	lines := []string{" Take over the testing of " + o.Name + " with:",
		dim(" it checks the coverage, writes the tests and runs them; the other agents leave the tests to it"), ""}
	kinds := m.testerKinds(t)
	if len(kinds) == 0 {
		lines = append(lines, dim("   (no sandboxed agent is available to test with)"))
	}
	m.reviewerCursor = min(max(m.reviewerCursor, 0), len(kinds)-1)
	keys := m.focus == core.FocusAgent && t == m.Cur() && m.focused(t) == p
	sel := lipgloss.NewStyle().Foreground(accent).Bold(true)
	for i, k := range kinds {
		var notes []string
		if i == 0 && k == c.TesterKind(o) {
			notes = append(notes, "the config's choice")
		}
		if k == o.Agent {
			notes = append(notes, "the same kind as the tab's agent")
		}
		label := strconv.Itoa(i+1) + "  " + string(k)
		cursor := "   "
		if i == m.reviewerCursor && keys {
			cursor, label = sel.Render(" ❯ "), sel.Render(label)
		} else if i == m.reviewerCursor {
			label = lipgloss.NewStyle().Bold(true).Render(label)
		}
		if len(notes) > 0 {
			label += dim(" · " + strings.Join(notes, " · "))
		}
		row := m.onClick(cursor+label, func(m *Model) tea.Cmd {
			m.reviewerCursor = i
			return tea.Batch(m.goToPane(t, p), m.startTesterWith(t, p, k, "", false))
		})
		if agents.TakesModel(k) {
			row += "  " + m.onClick(buttonStyle.Render(" "+cmp.Or(m.tabOn().Core.TesterModel(k), "model")+" ▾ "), func(m *Model) tea.Cmd {
				m.reviewerCursor = i
				return tea.Batch(m.goToPane(t, p), m.openModelPick(k, p))
			})
		}
		lines = append(lines, row)
	}
	foot := []string{"", " " + keyHint("↑↓") + dim(" choose · ") + keyHint("enter") + dim(" start · ") + keyHint("m") + dim(" model · ") +
		keyHint("esc") + dim(" close")}
	return fitLines(append(fitLines(lines, w, max(h-len(foot), 0)), foot...), w, h)
}

// testerTip is what +tester's tooltip says for tab t.
func (m *Model) testerTip(t *core.Tab) string {
	if ts := m.machineOf(t).Core.TesterOf(t); ts != nil {
		return "Go to the tab's tester, " + m.machineOf(t).Core.AgentLabel(t, ts) + ", which writes and runs the tests; closing its pane stops it"
	}
	return "Pick an agent and model to take over the tab's testing: it checks the coverage, writes the tests and runs them, and the other agents leave the tests to it"
}
