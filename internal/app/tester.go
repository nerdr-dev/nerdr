package app

import (
	"github.com/nerdr-dev/nerdr/internal/core"

	tea "github.com/charmbracelet/bubbletea"
)

// The tab's tester (see core's tester.go): an agent beside the tab's own
// that takes over its testing. +tester starts it at once, of the kind and
// model [tester] sets, in a pane of its own; with one running, it goes to
// its pane. Closing that pane stops it.

// startTester starts the tester of the tab shown, or goes to it when it
// has one.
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
	return m.do(core.StartTester{T: m.fleet.Ref(t)})
}

// testerTip is what +tester's tooltip says for tab t.
func (m *Model) testerTip(t *core.Tab) string {
	if ts := m.machineOf(t).Core.TesterOf(t); ts != nil {
		return "Go to the tab's tester, " + m.machineOf(t).Core.AgentLabel(t, ts) + ", which writes and runs the tests; closing its pane stops it"
	}
	return "A tester takes over the tab's testing: it checks the coverage, writes the tests and runs them, and the other agents leave the tests to it"
}
