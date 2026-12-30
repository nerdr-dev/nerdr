package app

import (
	"image/color"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/term"
)

func TestWalkingTabsKeepsThePrefix(t *testing.T) {
	m := testModel(t) // login, logout in app; parse in lib
	right := tea.KeyPressMsg{Code: tea.KeyRight}

	// The arrows start on the tab row: ← → walk app's tabs, and stay in app.
	m.handleKey(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	if m.onGroups {
		t.Fatal("the arrows start on the tab row")
	}
	m.handleKey(right)
	if m.Cur().Name != "logout" || !m.prefix {
		t.Fatalf("on %s, prefix %v: → goes to the next tab and keeps the prefix", m.Cur().Name, m.prefix)
	}
	m.handleKey(right)
	if m.Cur().Name != "login" {
		t.Fatalf("on %s: → wraps round within the group", m.Cur().Name)
	}

	// ↑ to the group row: → goes to the next repository.
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyUp})
	m.handleKey(right)
	if !m.onGroups || m.Cur().Name != "parse" {
		t.Fatalf("on %s: → on the group row goes to lib", m.Cur().Name)
	}
	m.handleKey(right)
	if m.Cur().Name != "login" {
		t.Fatalf("on %s: → wraps round the groups", m.Cur().Name)
	}

	// ↓ back to the tab row, without going anywhere.
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyDown})
	if m.onGroups || m.Cur().Name != "login" {
		t.Fatalf("↓ moves to the tab row without going anywhere: on %s", m.Cur().Name)
	}
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyLeft})
	if m.Cur().Name != "logout" {
		t.Fatalf("on %s: ← goes to the previous tab", m.Cur().Name)
	}
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.prefix || m.nav || m.Cur().Name != "logout" {
		t.Fatalf("enter stays: on %s, prefix %v", m.Cur().Name, m.prefix)
	}

	// A tab alone in its repository: the arrows go to the next repository
	// at once, and from the tab row too.
	m.selectTab(2) // parse
	m.handleKey(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	if !m.onGroups {
		t.Fatal("a lone tab starts on the group row")
	}
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.handleKey(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyDown})
	m.handleKey(right)
	if m.Cur().GroupName() == "lib" || !m.onGroups {
		t.Fatalf("on %s: ← → from a lone tab go to the next repository", m.Cur().Name)
	}
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.selectTab(0)

	// A command after walking runs for the tab walked to: x asks to close
	// it, without enter and the prefix again first.
	m.handleKey(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyLeft})
	m.handleKey(keyMsg("x"))
	if m.prefix || m.nav || m.dialog == nil {
		t.Fatalf("x after walking closes the tab: prefix %v, %T", m.prefix, m.dialog)
	}
	m.dialog = nil
	m.selectTab(0)

	// So does a command in a group: i opens the group, i again the tab's
	// branches — for the tab walked to.
	m.handleKey(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyRight})
	walked := m.Cur()
	m.handleKey(keyMsg("g"))
	if !m.prefix || m.keyGroup != "g" || m.nav {
		t.Fatalf("g after walking opens the group: prefix %v, group %q, nav %v", m.prefix, m.keyGroup, m.nav)
	}
	m.handleKey(keyMsg("g"))
	if m.Cur() != walked || !m.panelBranchPR() || m.focus != core.FocusReview || m.prefix {
		t.Fatalf("g g after walking: F2 %v, focus %v, prefix %v", m.panelBranchPR(), m.focus, m.prefix)
	}
	m.dialog = nil
	m.selectTab(0)

	// esc in a group goes back to the prefix's own keys; a key the group
	// does not have ends it, and is not typed to the agent.
	m.handleKey(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	m.handleKey(keyMsg("l"))
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	if !m.prefix || m.keyGroup != "" {
		t.Fatalf("esc in a group: prefix %v, group %q", m.prefix, m.keyGroup)
	}
	m.handleKey(keyMsg("a"))
	m.handleKey(keyMsg("y"))
	if m.prefix || m.keyGroup != "" || m.dialog != nil {
		t.Fatalf("a key the group lacks: prefix %v, group %q, %T", m.prefix, m.keyGroup, m.dialog)
	}

	// Any other key ends the walk and goes to the agent.
	m.handleKey(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyLeft})
	m.handleKey(keyMsg("Z"))
	if m.prefix || m.nav || m.dialog != nil {
		t.Fatalf("typing ends the walk: prefix %v, %T", m.prefix, m.dialog)
	}

	// The wheel over the tab row goes across groups too.
	m.selectTab(1) // logout
	m.Update(tea.MouseWheelMsg{X: 5, Y: m.tabRow(), Button: tea.MouseWheelDown})
	if m.Cur().Name != "parse" {
		t.Fatalf("on %s", m.Cur().Name)
	}
}

// TestRepositoryRow covers the repository row: there with two
// repositories, gone with one, and put away and back with the prefix and z b.
func TestRepositoryRow(t *testing.T) {
	m := testModel(t) // login, logout in app; parse in lib
	bars := func() []string { return strings.Split(ansi.Strip(m.View().Content), "\n")[:2] }
	if m.barRows() != 2 || !strings.Contains(bars()[0], "lib") || !strings.Contains(bars()[1], "login") {
		t.Fatalf("two repositories, two rows: %q", bars())
	}

	m.handleKey(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	m.handleKey(keyMsg("l"))
	m.handleKey(keyMsg("b"))
	row := bars()[0]
	if m.barRows() != 1 || !strings.HasPrefix(row, " app › ") || !strings.Contains(row, "login") || !strings.Contains(row, "? commands") {
		t.Fatalf("put away: the tab row names the repository and has the messages: %q", row)
	}
	if w, h := m.agentArea(); h != m.height-1 || w != m.width-m.railCols() {
		t.Fatalf("the agent has the row: %dx%d", w, h)
	}

	m.handleKey(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	m.handleKey(keyMsg("l"))
	m.handleKey(keyMsg("b"))
	if m.barRows() != 2 {
		t.Fatal("b again brings the row back")
	}

	// With one repository there is no row to show, nor a name to give.
	m.home().Core.Tabs = m.home().Core.Tabs[:2]
	row = bars()[0]
	if m.barRows() != 1 || !strings.HasPrefix(row, " ○ 1:login") || !strings.Contains(row, "? commands") {
		t.Fatalf("one repository, one row: %q", row)
	}
}

// TestRepositoryRowBackground covers the repository row's own, darker
// background, which keeps it apart from the tab row under it.
func TestRepositoryRowBackground(t *testing.T) {
	m := testModel(t) // login, logout in app; parse in lib
	rows := strings.SplitN(m.View().Content, "\n", 3)
	repo, tabs := "48;5;"+groupBarBg, "48;5;"+tabBarBgCode
	if strings.Contains(rows[0], tabs) || !strings.Contains(rows[0], repo) {
		t.Fatalf("the repository row should be on its own background: %q", rows[0])
	}
	if !strings.Contains(rows[0], bgParams(groupActiveBg)) || !strings.Contains(rows[1], bgParams(tabActiveBg)) {
		t.Fatalf("the active repository and tab should be blue: %q", rows[:2])
	}
	if strings.Contains(rows[1], repo) {
		t.Fatalf("the tab row should keep the bars' background: %q", rows[1])
	}
}

// bgParams is the parameters of the SGR sequence that sets c as the
// background.
func bgParams(c color.Color) string {
	s := ansi.Style{}.BackgroundColor(c).String()
	return strings.TrimSuffix(strings.TrimPrefix(s, "\x1b["), "m")
}

func TestRepoListCountsTheLights(t *testing.T) {
	m := testModel(t) // login, logout in app; parse in lib
	m.home().Core.Tabs[0].Light, m.home().Core.Tabs[1].Light = core.StDone, core.StWorking
	m.home().Core.Tabs[2].Light = core.StIdle
	out := ansi.Strip(strings.Join(m.repoList(40, 8, false), "\n"))
	if !strings.Contains(out, "app (2 1)") {
		t.Fatalf("a done tab's light hides one working, so the count shows it:\n%s", out)
	}
	if !strings.Contains(out, "lib (1)") {
		t.Fatalf("an idle group has only its count:\n%s", out)
	}
}

func TestPassingATabLeavesItDone(t *testing.T) {
	m := testModel(t) // login, logout in app; parse in lib
	m.home().Core.Tabs[1].Light = core.StDone
	m.selectTab(1)
	m.selectTab(2)
	m.look()
	if m.home().Core.Tabs[1].Light != core.StDone {
		t.Fatal("a tab only passed on the way to another is not seen")
	}
	if m.dwelt() {
		t.Fatal("the tab come to is not looked at before seenAfter")
	}

	m.selectTab(1)
	m.home().Core.Tabs[1].QueuePaused = true
	m.landed = m.landed.Add(-core.SeenAfter)
	m.blurred = true
	m.look()
	if m.home().Core.Tabs[1].Light != core.StDone {
		t.Fatal("a tab is not seen while you are in another window")
	}
	m.blurred = false
	m.editor = &term.Pane{}
	m.look()
	if m.home().Core.Tabs[1].Light != core.StDone {
		t.Fatal("a tab is not seen behind an editor")
	}
	m.editor = nil
	m.look()
	if m.home().Core.Tabs[1].Light != core.StIdle || m.home().Core.Tabs[1].QueuePaused {
		t.Fatalf("a tab stayed on is seen, its queue let go: %s, paused %v", m.home().Core.Tabs[1].Light.Label(), m.home().Core.Tabs[1].QueuePaused)
	}
}

// TestPrefixAfterEscOutOfGroup: esc out of a group leaves the prefix on,
// and the prefix pressed again then starts a new command. It is not taken
// for the prefix twice, which cancels: the command's key would go to the
// agent. At the top, the prefix twice still cancels.
func TestPrefixAfterEscOutOfGroup(t *testing.T) {
	prefix := tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl}
	for _, g := range []string{"g", "a", "t", "l"} {
		m := testModel(t)
		for _, k := range []tea.KeyPressMsg{prefix, keyMsg(g), keyMsg("esc"), prefix, keyMsg("s")} {
			m.Update(k)
		}
		if _, ok := m.dialog.(*settings); !ok {
			t.Errorf("prefix %s esc, prefix s: dialog %T", g, m.dialog)
		}
	}

	m := testModel(t)
	for _, k := range []tea.KeyPressMsg{prefix, keyMsg("g"), keyMsg("esc"), prefix, prefix} {
		m.Update(k)
	}
	if m.prefix {
		t.Error("the prefix twice after the group did not cancel")
	}
}

// TestHintClosesAfterEscOutOfGroup: the hint says what closes it: the
// prefix, but after esc out of a group the prefix twice, as the first
// starts a new command.
func TestHintClosesAfterEscOutOfGroup(t *testing.T) {
	prefix := tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl}
	m := testModel(t)
	says := func(when string, twice bool) {
		t.Helper()
		m.prefixAt = m.prefixAt.Add(-hintDelay)
		v := ansi.Strip(m.View().Content)
		if !strings.Contains(v, "ctrl+q close") || strings.Contains(v, "ctrl+q ctrl+q close") != twice {
			t.Errorf("%s: want the prefix twice %v:\n%s", when, twice, v)
		}
	}
	m.Update(prefix)
	says("at the top", false)
	m.Update(keyMsg("g"))
	says("in the group", false)
	m.Update(keyMsg("esc"))
	says("after esc", true)
	m.Update(prefix)
	says("after the prefix again", false)
	m.Update(prefix)
	if m.hintShown() {
		t.Error("the prefix twice did not close the hint")
	}
}
