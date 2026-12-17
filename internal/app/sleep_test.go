package app

import (
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/detect"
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

// Only its agent working on something it was given warms a cold tab: not
// looking at it, however long, nor the agent drawing while it starts.
func TestOnlyWorkWarmsAColdTab(t *testing.T) {
	m, c := coldModel(t)
	tb := m.Cur()
	idleAgent(t, tb, 10*24*time.Hour)
	now := time.Now()
	c.DetectAll(now)
	c.DetectAll(now.Add(time.Hour))
	if !c.Cold(tb, now.Add(time.Hour)) {
		t.Fatal("warmed by being looked at")
	}
	work := func(tasked bool) {
		tb.Hook.Source, tb.Hook.State, tb.Hook.At = "test", detect.Working, time.Now()
		tb.Tasked = tasked
		c.DetectAgent(tb, true, time.Now())
		if tb.Light != core.StWorking {
			t.Fatalf("light %v, not working", tb.Light)
		}
		tb.Light = core.StIdle
	}
	work(false)
	if !c.Cold(tb, time.Now()) {
		t.Fatal("warmed by drawing at startup")
	}
	work(true)
	if c.Cold(tb, time.Now()) {
		t.Error("still cold after its agent worked")
	}
}

// A tab woken by a visit shows z until its agent works, though the agent
// itself runs and is idle.
func TestVisitLeavesTheAsleepLight(t *testing.T) {
	m, c := coldModel(t)
	tb := c.Tabs[1]
	tb.Light = core.StAsleep
	core.SwitchTab{Left: c.Ref(m.Cur()), To: c.Ref(tb)}.Do(c)
	if tb.Light != core.StStarting || tb.Lit() != core.StAsleep {
		t.Fatalf("woken: light %v, shown %v", tb.Light, tb.Lit())
	}
	idleAgent(t, tb, 0)
	if tb.Lit() != core.StAsleep {
		t.Fatalf("idle after the visit: shown %v", tb.Lit())
	}
	tb.Hook.Source, tb.Hook.State, tb.Hook.At = "test", detect.Working, time.Now()
	tb.Tasked = true
	c.DetectAgent(tb, true, time.Now())
	if tb.Lit() != core.StWorking {
		t.Fatalf("at work: shown %v", tb.Lit())
	}
	tb.Light = core.StIdle
	if tb.Lit() != core.StIdle {
		t.Errorf("idle after work: shown %v", tb.Lit())
	}
}

// A cold tab woken by a visit and still in front as nerdr starts again is
// started, and shows z as before.
func TestWokenLightOutlivesARestart(t *testing.T) {
	m, c := coldModel(t)
	tb := c.Tabs[1]
	tb.Light = core.StAsleep
	core.SwitchTab{Left: c.Ref(m.Cur()), To: c.Ref(tb)}.Do(c)
	sess, err := state.Load(c.Root)
	if err != nil || len(sess.Tabs) != len(c.Tabs) {
		t.Fatalf("not saved on waking: %v, %d tabs", err, len(sess.Tabs))
	}
	again := &core.Core{Client: core.NoClient{}, Cfg: c.Cfg, Root: c.Root}
	again.Restore(sess, time.Now())
	tb = again.Tabs[1]
	core.StartRestored{Front: again.Ref(tb)}.Do(again)
	if tb.Light != core.StStarting || tb.Lit() != core.StAsleep {
		t.Errorf("after the restart: light %v, shown %v", tb.Light, tb.Lit())
	}
}
