package core

import (
	"slices"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/detect"
	"github.com/nerdr-dev/nerdr/internal/spawn"
	"github.com/nerdr-dev/nerdr/internal/state"
)

// recorder starts programs as spawn.Local does, and keeps what it was
// asked to start.
type recorder struct{ specs []spawn.Spec }

func (r *recorder) Spawn(s spawn.Spec) (spawn.Proc, error) {
	r.specs = append(r.specs, s)
	return spawn.Local{}.Spawn(s)
}

// TestTerminalStartsThroughSpawner: core starts a tab's programs through
// its Spawner, which a holder can stand in for, not by itself.
func TestTerminalStartsThroughSpawner(t *testing.T) {
	rec := &recorder{}
	m := &Core{Client: NoClient{}, Spawner: rec}
	m.Cfg.Shell = "cat"
	tab := &Tab{}
	tab.Dir = t.TempDir()
	p, _ := m.NewShellIn(tab, true)
	if p == nil || p.Shell == nil {
		t.Fatal("the terminal did not start")
	}
	defer p.Shell.Close()
	if len(rec.specs) != 1 {
		t.Fatalf("spawned %d programs, want 1", len(rec.specs))
	}
	s := rec.specs[0]
	if !s.PTY || !slices.Equal(s.Argv, []string{"cat"}) || s.Dir != tab.Dir || !slices.Contains(s.Env, "NERDR_SHELL=1") {
		t.Fatalf("spawned %+v", s)
	}
	if p.Shell.Pid() == 0 {
		t.Fatal("no process")
	}
}

// TestRestartLetsTheQueueGoOn: an agent started again between a message
// from the queue being typed in and the enter after it is not waited on
// to take that message up: the enter is not pressed in the new program,
// and the next message goes to it.
func TestRestartLetsTheQueueGoOn(t *testing.T) {
	m := &Core{Client: NoClient{}, Spawner: &recorder{}}
	m.Cfg.Agents = map[agents.Kind]agents.Spec{agents.Claude: {Command: []string{"cat"}}}
	tab := &Tab{AgentState: *silent(t, state.Message{Text: "next", Auto: true})}
	tab.Dir, tab.Agent = t.TempDir(), agents.Claude
	m.Tabs = []*Tab{tab}
	tab.Gen = 1 << 40 // none a start gives out
	old := tab.Gen
	tab.TypeMessage("first", time.Now())
	if tab.ReadyForMessage(false) {
		t.Fatal("ready for the next before the first was taken up")
	}

	m.SpawnPrepared(tab, agents.Launch{Argv: []string{"cat"}}, false, SpawnPrep{Looked: true})
	if tab.Pane == nil || tab.Gen == old {
		t.Fatalf("not started again: %q", tab.Err)
	}
	defer tab.Pane.Close()
	before := tab.Pane.Inputs()
	m.SendEnter(SendEnter{ID: tab.ID, Gen: old})
	if tab.Pane.Inputs() != before {
		t.Fatal("the enter for the old program was pressed in the new one")
	}
	if tab.AwaitWork {
		t.Fatal("still waiting for the old program to take the message up")
	}
	tab.Light, tab.Raw = StIdle, detect.Idle
	time.Sleep(QueueQuiet + 100*time.Millisecond)
	enter := m.DeliverQueue(tab, time.Now())
	if enter == nil || len(tab.Messages) != 0 || tab.Pane.Inputs() == before {
		t.Fatalf("the next message was not typed in to the new program: %d left", len(tab.Messages))
	}
	if ev, ok := enter().(SendEnter); !ok || ev.Gen != tab.Gen || tab.SentGen != tab.Gen {
		t.Fatalf("the enter after it is not the new program's: %+v", ev)
	}
}

// TestQueueWaitsForTheSwitch: with the request for a handoff typed in to
// the agent, what is left in its queue is for the agent the tab switches
// to. It is not typed in to the old one, idle in the moments before the
// switch.
func TestQueueWaitsForTheSwitch(t *testing.T) {
	next := state.Message{Text: "next", Auto: true}
	tab := &Tab{AgentState: *silent(t, next)}
	m := &Core{Tabs: []*Tab{tab}}
	asked := state.Message{Text: "write a handoff", Auto: true}
	tab.Handoff = &HandoffWait{To: agents.Codex, Asked: asked, AskedAt: time.Now()}
	before := tab.Pane.Inputs()
	if m.DeliverQueue(tab, time.Now()) != nil || len(tab.Messages) != 1 || tab.Pane.Inputs() != before {
		t.Fatal("typed in to the agent the tab switches from")
	}
	// Started again, the old agent is not given it on its command line
	// either.
	tab.Agent = agents.Grok
	if agents.StartPrompt(tab.Agent, "x") == nil {
		t.Fatal("grok takes its first task on its command line")
	}
	if args, _ := m.FirstAsArgs(tab); args != nil || len(tab.Messages) != 1 {
		t.Fatalf("given to the agent the tab switches from as it starts: %q", args)
	}
	// Still to be typed in itself, the request alone goes to it, whatever
	// was put ahead of it since: a review's findings, say.
	findings := state.Message{Text: "findings", Auto: true}
	tab.Messages = []state.Message{findings, asked, next}
	if args, _ := m.FirstAsArgs(tab); args != nil {
		t.Fatalf("the findings given to the agent the tab switches from: %q", args)
	}
	// Unticked in F3, it waits for the user, and so does the rest.
	tab.Messages[1].Auto, tab.Handoff.Asked.Auto = false, false
	if m.DeliverQueue(tab, time.Now()) != nil || len(tab.Messages) != 3 {
		t.Fatalf("typed in with the request unticked: %+v", tab.Messages)
	}
	tab.Messages[1].Auto, tab.Handoff.Asked.Auto = true, true
	enter := m.DeliverQueue(tab, time.Now())
	if enter == nil || !slices.Equal(tab.Messages, []state.Message{findings, next}) {
		t.Fatalf("the request was not the one typed in: %+v", tab.Messages)
	}
	m.SendEnter(enter().(SendEnter))
	tab.AwaitWork = false // the request taken up
	if m.DeliverQueue(tab, time.Now()) != nil || len(tab.Messages) != 2 {
		t.Fatalf("typed in after the request: %+v", tab.Messages)
	}
	// The switch given up, the queue is the agent's again.
	m.CancelHandoff(tab)
	if m.DeliverQueue(tab, time.Now()) == nil || !slices.Equal(tab.Messages, []state.Message{next}) {
		t.Fatalf("the queue does not go on once the switch is given up: %+v", tab.Messages)
	}
}
