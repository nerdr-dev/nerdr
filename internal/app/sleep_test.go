package app

import (
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/state"
	"github.com/nerdr-dev/nerdr/internal/term"
)

// idleAgent gives tab tb a running pane, done, seen and left ago.
func idleAgent(t *testing.T, tb *core.Tab, ago time.Duration) {
	t.Helper()
	p, err := term.Start([]string{"sh", "-c", "sleep 60"}, t.TempDir(), nil, 60, 12, func() {})
	if err != nil {
		t.Skip("no sh:", err)
	}
	t.Cleanup(p.Close)
	tb.Pane, tb.Light, tb.Changed = p, core.StIdle, time.Now().Add(-ago)
	tb.LastActive = time.Now().Add(-ago) // and left then
	tb.SessionID = "s-" + tb.ID
}

// An agent done, seen and out of sight for sleep_after is stopped, and
// started again, carrying its conversation on, when its tab is visited.
func TestIdleAgentSleepsAndWakes(t *testing.T) {
	m := testModel(t)
	m.home().Core.Cfg.SleepAfter = 30
	shown, other := m.Cur(), m.home().Core.Tabs[1]
	idleAgent(t, shown, time.Hour)
	idleAgent(t, other, time.Hour)
	m.home().Core.SleepIdle(time.Now())
	if shown.Light == core.StAsleep {
		t.Fatal("the tab on screen was put to sleep")
	}
	if other.Light != core.StAsleep || other.Pane != nil {
		t.Fatalf("other: status %v, pane %v", other.Light, other.Pane)
	}
	if lightGlyph(core.StAsleep) != "z" {
		t.Errorf("asleep light %q", lightGlyph(core.StAsleep))
	}
	// The screen is not read for an agent with no process: it stays
	// asleep rather than turning exited.
	m.home().Core.DetectAgent(other, false, time.Now())
	if other.Light != core.StAsleep {
		t.Fatalf("asleep agent read as %v", other.Light)
	}
	m.home().Core.WakeTab(other)
	if other.Light != core.StStarting {
		t.Fatalf("woken agent is %v", other.Light)
	}
}

// An agent is left running while it has something to do, or could not
// carry its conversation on.
func TestAgentStaysAwake(t *testing.T) {
	m := testModel(t)
	m.home().Core.Cfg.SleepAfter = 30
	tb := m.home().Core.Tabs[1]
	idleAgent(t, tb, time.Hour)
	tb.Messages = []state.Message{{Text: "next", Auto: true}}
	if m.home().Core.CanSleep(tb, time.Now()) {
		t.Error("asleep with a task waiting")
	}
	tb.Messages = nil
	tb.Changed = time.Now().Add(-time.Minute)
	if m.home().Core.CanSleep(tb, time.Now()) {
		t.Error("asleep before sleep_after")
	}
	tb.Changed = time.Now().Add(-time.Hour)
	tb.Agent, tb.SessionID = "copilot", ""
	if m.home().Core.CanSleep(tb, time.Now()) {
		t.Error("asleep with no conversation to carry on")
	}
	m.home().Core.Cfg.SleepAfter = 0
	tb.Agent, tb.SessionID = "claude", "s"
	if m.home().Core.CanSleep(tb, time.Now()) {
		t.Error("asleep with sleep_after 0")
	}
}

// A tab gone cold is not started with nerdr, but asleep until visited;
// the others are started, the one on screen first.
func TestColdTabSleepsFromTheStart(t *testing.T) {
	m := testModel(t)
	days := 5
	m.home().Core.Cfg.ColdDays = &days
	cold := m.home().Core.Tabs[2]
	cold.LastActive = time.Now().Add(-10 * 24 * time.Hour)
	m.home().Core.Tabs[1].LastActive = time.Now()
	m.restoreStarts()
	if cold.Light != core.StAsleep {
		t.Fatalf("cold tab is %v", cold.Light)
	}
	if m.home().Core.Tabs[1].Light == core.StAsleep {
		t.Fatal("a tab in use was not started")
	}
}

// beside gives tab o another agent, in a pane of its own.
func beside(o *core.Tab) *core.Tab {
	a := &core.Tab{AgentState: core.Agent{Tab: state.Tab{ID: o.ID + "-2", Agent: "claude", Dir: o.Dir}}, PartOf: o}
	o.PaneList = append(o.Panes(), &core.PaneTab{Kind: core.PaneAgent, A: a, Opened: time.Now()})
	return a
}

// A tab's agents sleep together, so what keeps one awake keeps them all:
// a task waiting for the agent beside the tab's own, or a review of it;
// and a cold tab with such a task is started with nerdr.
func TestBesideAgentKeepsTheTabAwake(t *testing.T) {
	m := testModel(t)
	m.home().Core.Cfg.SleepAfter = 30
	tb := m.home().Core.Tabs[1]
	idleAgent(t, tb, time.Hour)
	a := beside(tb)
	idleAgent(t, a, time.Hour)
	if !m.home().Core.CanSleep(tb, time.Now()) {
		t.Fatal("the tab cannot sleep to begin with")
	}
	a.Messages = []state.Message{{Text: "next", Auto: true}}
	if m.home().Core.CanSleep(tb, time.Now()) {
		t.Error("asleep with a task waiting for the agent beside")
	}
	a.Messages = nil
	a.Review = &core.ReviewRun{}
	if m.home().Core.CanSleep(tb, time.Now()) {
		t.Error("asleep with the agent beside under review")
	}
	a.Review = nil

	days := 5
	m.home().Core.Cfg.ColdDays = &days
	cold := m.home().Core.Tabs[2]
	cold.LastActive = time.Now().Add(-10 * 24 * time.Hour)
	beside(cold).Messages = []state.Message{{Text: "next", Auto: true}}
	m.restoreStarts()
	if cold.Light == core.StAsleep {
		t.Error("a cold tab with a task waiting was not started")
	}
}

// A tab is out of sight for sleep_after before its agents sleep, however
// long they have been idle.
func TestRecentlySeenTabStaysAwake(t *testing.T) {
	m := testModel(t)
	m.home().Core.Cfg.SleepAfter = 30
	tb := m.home().Core.Tabs[1]
	idleAgent(t, tb, time.Hour)
	tb.LastActive = time.Now().Add(-time.Minute) // left a minute ago
	if m.home().Core.CanSleep(tb, time.Now()) {
		t.Error("asleep a minute after it was left")
	}
	tb.LastActive = time.Now().Add(-time.Hour)
	tb.ShownAt = time.Now().Add(-time.Minute) // beside the other in a split
	if m.home().Core.CanSleep(tb, time.Now()) {
		t.Error("asleep a minute after it was on screen")
	}
}

// An agent nerdr does not know carries on only by a resume command,
// reported or configured: a conversation id alone does not let it.
func TestCustomAgentSleepsOnlyWithAWayBack(t *testing.T) {
	m := testModel(t)
	m.home().Core.Cfg.Agents = map[agents.Kind]agents.Spec{"my-agent": {Command: []string{"my-agent"}}}
	a := m.home().Core.Tabs[1]
	a.Agent, a.SessionID = "my-agent", "s-1"
	if m.home().Core.CanCarryOn(a) {
		t.Error("carries on by an id it cannot pass on")
	}
	a.ResumeArgv = []string{"other", "--resume", "s-1"}
	if m.home().Core.CanCarryOn(a) {
		t.Error("carries on by another program's command")
	}
	a.ResumeArgv = []string{"my-agent", "--resume", "s-1"}
	if !m.home().Core.CanCarryOn(a) {
		t.Error("does not carry on by its own reported command")
	}
	a.ResumeArgv = nil
	m.home().Core.Cfg.Agents["my-agent"] = agents.Spec{Command: []string{"my-agent"}, ResumeArgs: []string{"--continue"}}
	if !m.home().Core.CanCarryOn(a) {
		t.Error("does not carry on by resume_args")
	}
}

// A tab counts as in use once it has been on screen for LookCounts: one
// passed on the way to another stays cold, as does the one left.
func TestPassingATabLeavesItCold(t *testing.T) {
	m := testModel(t)
	c := &m.home().Core
	days := 5
	c.Cfg.ColdDays = &days
	long := time.Now().Add(-10 * 24 * time.Hour)
	for _, tb := range c.Tabs {
		tb.Light, tb.LastActive = core.StIdle, long
	}
	from, past := c.Tabs[0], c.Tabs[1]
	core.SwitchTab{Left: c.Ref(from), To: c.Ref(past)}.Do(c)
	core.SwitchTab{Left: c.Ref(past), To: c.Ref(from)}.Do(c)
	now := time.Now()
	c.DetectAll(now)
	for _, tb := range []*core.Tab{from, past} {
		if !c.Cold(tb, now) {
			t.Errorf("%s: no longer cold after passing it", tb.Name)
		}
	}
	later := now.Add(core.LookCounts)
	c.DetectAll(later)
	if c.Cold(m.Cur(), later) {
		t.Errorf("%s: still cold after %v on screen", m.Cur().Name, core.LookCounts)
	}
	if !c.Cold(c.Tabs[2], later) {
		t.Error("a tab not on screen is no longer cold")
	}
}

// coldModel is testModel with cold_days 5 and every tab idle and last
// used ten days ago.
func coldModel(t *testing.T) (*Model, *core.Core) {
	m := testModel(t)
	c := &m.home().Core
	days := 5
	c.Cfg.ColdDays = &days
	for _, tb := range c.Tabs {
		tb.Light, tb.LastActive = core.StIdle, time.Now().Add(-10*24*time.Hour)
	}
	return m, c
}

// A tab behind the editor, or in a terminal out of focus, is not looked
// at: it stays cold, and the look counts from when you are back.
func TestUnseenTabStaysCold(t *testing.T) {
	m, c := coldModel(t)
	now := time.Now()
	m.blurred = true
	c.DetectAll(now)
	c.DetectAll(now.Add(core.LookCounts))
	if !c.Cold(m.Cur(), now.Add(core.LookCounts)) {
		t.Fatal("warmed with the terminal out of focus")
	}
	m.blurred = false
	back := now.Add(core.LookCounts + time.Second)
	c.DetectAll(back)
	c.DetectAll(back.Add(core.LookCounts - time.Second))
	if !c.Cold(m.Cur(), back.Add(core.LookCounts-time.Second)) {
		t.Fatal("warmed before LookCounts since you came back")
	}
	c.DetectAll(back.Add(core.LookCounts))
	if c.Cold(m.Cur(), back.Add(core.LookCounts)) {
		t.Error("still cold after LookCounts since you came back")
	}
}

// Going away and back between two looks at the agents begins the look
// again.
func TestAwayAndBackBeginsTheLookAgain(t *testing.T) {
	m, c := coldModel(t)
	cur, other := m.Cur(), c.Tabs[1]
	now := time.Now()
	c.DetectAll(now)
	core.SwitchTab{Left: c.Ref(cur), To: c.Ref(other)}.Do(c)
	core.SwitchTab{Left: c.Ref(other), To: c.Ref(cur)}.Do(c)
	c.DetectAll(now.Add(core.LookCounts))
	if !c.Cold(cur, now.Add(core.LookCounts)) {
		t.Error("two looks taken as one")
	}
}

// A new tab left alone goes cold after cold_days.
func TestNewTabGoesCold(t *testing.T) {
	_, c := coldModel(t)
	core.AddTab{ID: "9", Name: "new", Dir: t.TempDir(), Kind: "claude"}.Do(c)
	tb := c.Tabs[len(c.Tabs)-1]
	tb.Light = core.StIdle
	if c.Cold(tb, time.Now()) {
		t.Fatal("a new tab is cold")
	}
	if later := time.Now().Add(6 * 24 * time.Hour); !c.Cold(tb, later) {
		t.Error("a new tab left alone for six days is not cold")
	}
}

// The keyboard moved between two tabs side by side, both stay looked at:
// the look at each goes on across the moves, though the tab come to is
// not taken as seen for a moment.
func TestSplitFocusKeepsTheLook(t *testing.T) {
	m, c := coldModel(t)
	a, b := c.Tabs[0], c.Tabs[1]
	m.split = b
	start := time.Now()
	c.DetectAll(start)
	for range 3 {
		m.selectTab(c.TabIndex(m.split)) // the keyboard to the other side
		c.DetectAll(time.Now())          // at once, the tab come to not yet seen
		m.landed = time.Now().Add(-2 * core.SeenAfter)
	}
	at := start.Add(core.LookCounts)
	c.DetectAll(at)
	if c.Cold(a, at) || c.Cold(b, at) {
		t.Errorf("cold after %v side by side: %v, %v", core.LookCounts, c.Cold(a, at), c.Cold(b, at))
	}
}
