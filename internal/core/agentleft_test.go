package core

import (
	"os"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/term"
)

// tellClient is a NoClient that keeps what it is told.
type tellClient struct {
	NoClient
	told *[]Event
}

func (c tellClient) Tell(ev Event) Cmd {
	*c.told = append(*c.told, ev)
	return nil
}

// TestAgentLeftClosesItsPane: an agent the user leaves (/exit) takes its
// pane with it; one that ends with an error, ends at once or is under
// review keeps it, to be read and started again. The tab's own agent
// stays, and the client is told to ask about the tab.
func TestAgentLeftClosesItsPane(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	was := leftAfter
	t.Cleanup(func() { leftAfter = was })

	for name, tc := range map[string]struct {
		script       string
		after        time.Duration
		own, review  bool
		closed, asks bool
	}{
		"left":              {script: "exit 0", closed: true},
		"error":             {script: "exit 3"},
		"at once":           {script: "exit 0", after: time.Hour},
		"under review":      {script: "exit 0", review: true},
		"the tab's own":     {script: "exit 0", own: true, asks: true},
		"the own, by error": {script: "exit 3", own: true},
		"the own, at once":  {script: "exit 0", own: true, after: time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			leftAfter = tc.after
			p, err := term.Start([]string{"sh", "-c", tc.script}, t.TempDir(), os.Environ(), 40, 10, func() {})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(p.Close)
			<-p.Done()

			var told []Event
			m := &Core{Client: tellClient{told: &told}}
			tab := &Tab{}
			tab.ID, tab.Name, tab.Light = "t1", "tab", StAsleep
			beside := &Tab{PartOf: tab}
			beside.ID, beside.Num, beside.Light = "t2", 2, StIdle
			tab.PaneList = append(tab.Panes(), &PaneTab{Kind: PaneAgent, A: beside})
			m.Tabs = []*Tab{tab}
			a := beside
			if tc.own {
				a = tab
				a.Light = StIdle
			}
			a.Pane = p
			if tc.review {
				a.Review = &ReviewRun{}
			}

			m.DetectAgent(a, true, time.Now())
			if closed := len(tab.Panes()) == 1; closed != tc.closed {
				t.Errorf("pane closed: %v, want %v", closed, tc.closed)
			}
			asks := false
			for _, ev := range told {
				if _, ok := ev.(AgentLeftMsg); ok {
					asks = true
				}
			}
			if asks != tc.asks {
				t.Errorf("client told: %v, want %v", asks, tc.asks)
			}
		})
	}
}

// leftAgent is a core with a tab whose own agent, claude, has ended without
// an error, or with beside, an agent beside it; and what its client is told.
func leftAgent(t *testing.T, beside bool) (*Core, *Tab, *[]Event) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	was := leftAfter
	leftAfter = 0
	t.Cleanup(func() { leftAfter = was })
	p, err := term.Start([]string{"sh", "-c", "exit 0"}, t.TempDir(), os.Environ(), 40, 10, func() {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	<-p.Done()
	told := &[]Event{}
	m := &Core{Client: tellClient{told: told}}
	tab := &Tab{}
	tab.ID, tab.Name, tab.Dir, tab.Agent, tab.SessionID = "t1", "tab", t.TempDir(), agents.Claude, "s1"
	m.Tabs = []*Tab{tab}
	a := tab
	if beside {
		tab.Light = StAsleep
		a = &Tab{PartOf: tab}
		a.ID, a.Num, a.Dir, a.Agent, a.SessionID = "t2", 2, tab.Dir, agents.Claude, "s2"
		tab.PaneList = append(tab.Panes(), &PaneTab{Kind: PaneAgent, A: a})
	}
	a.Pane, a.Light = p, StIdle
	return m, a, told
}

func toldLeft(told []Event) (n int) {
	for _, ev := range told {
		if _, ok := ev.(AgentLeftMsg); ok {
			n++
		}
	}
	return n
}

// TestRestartIsNotTakenForLeaving: a look at an agent being started again,
// its conversation still looked up, does not see the old program's end.
func TestRestartIsNotTakenForLeaving(t *testing.T) {
	for _, beside := range []bool{false, true} {
		m, a, told := leftAgent(t, beside)
		a.Light = StExited // seen already
		if (Restart{A: m.Ref(a)}).Do(m) == nil {
			t.Fatal("nothing started")
		}
		if (Restart{A: m.Ref(a)}).Do(m) != nil {
			t.Error("started a second time before the first start was through")
		}
		m.DetectAgent(a, true, time.Now())
		if a.Light != StStarting || !m.Live(a) || toldLeft(*told) != 0 {
			t.Errorf("beside %v: light %v, live %v, told %d", beside, a.Light, m.Live(a), toldLeft(*told))
		}
	}
}

// TestLeavingWithAHandoffWaitedFor: an agent that ends while a switch waits
// for its handoff is switched, not closed.
func TestLeavingWithAHandoffWaitedFor(t *testing.T) {
	for _, beside := range []bool{false, true} {
		m, a, told := leftAgent(t, beside)
		a.Handoff = &HandoffWait{To: agents.OpenCode, AskedAt: time.Now()}
		m.DetectAgent(a, true, time.Now())
		if a.Agent != agents.OpenCode || a.Handoff != nil || !m.Live(a) || toldLeft(*told) != 0 {
			t.Errorf("beside %v: agent %s, live %v, told %d", beside, a.Agent, m.Live(a), toldLeft(*told))
		}
	}
}
