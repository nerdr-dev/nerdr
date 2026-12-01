package core

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/hooks"
	"github.com/nerdr-dev/nerdr/internal/state"
	"github.com/nerdr-dev/nerdr/internal/tester"
)

// testerTab is a tab of agent kind in dir, with agents of kinds beside its
// own, each idle; with withTester, the last of them is the tab's tester.
func testerTab(m *Core, dir string, kind agents.Kind, withTester bool, kinds ...agents.Kind) (o *Tab, extra []*Tab) {
	o = &Tab{}
	o.ID, o.Name, o.Dir, o.Agent, o.Light, o.Num = "tab", "tab", dir, kind, StIdle, 1
	for i, k := range kinds {
		a := &Tab{PartOf: o}
		a.ID, a.Name, a.Dir, a.Agent, a.Light, a.Num = "extra"+string(rune('a'+i)), "tab", dir, k, StIdle, i+2
		o.PaneList = append(o.Panes(), &PaneTab{Kind: PaneAgent, A: a})
		extra = append(extra, a)
	}
	if withTester && len(extra) > 0 {
		extra[len(extra)-1].Tester = true
	}
	m.Tabs = append(m.Tabs, o)
	return o, extra
}

// TestTesterKind: the tester is the config's agent, or with "other",
// another kind than the tab's where one is installed; a sandboxed tab's
// is a sandboxed agent.
func TestTesterKind(t *testing.T) {
	m := &Core{Agents: []agents.Kind{agents.Claude, agents.Codex, agents.OpenCode}}
	m.AgentsAt = time.Now()
	m.Cfg.Tester.Agent = "other"
	o, _ := testerTab(m, t.TempDir(), agents.Claude, false)
	if k := m.TesterKind(o); k != agents.Codex {
		t.Errorf("claude's tab: tested by %s, want codex", k)
	}
	o.Agent = agents.Codex
	if k := m.TesterKind(o); k != agents.Claude {
		t.Errorf("codex's tab: tested by %s, want claude", k)
	}
	m.Cfg.Tester.Agent = "opencode"
	if k := m.TesterKind(o); k != agents.OpenCode {
		t.Errorf("set to opencode: tested by %s", k)
	}
	// The review's agent is not the tester's.
	m.Cfg.Tester.Agent, m.Cfg.Review.Agent = "other", "opencode"
	if k := m.TesterKind(o); k != agents.Claude {
		t.Errorf("review set to opencode: tested by %s, want claude", k)
	}

	// In a sandbox, only a sandboxed agent tests, the config's or not.
	m.Cfg.Agents = map[agents.Kind]agents.Spec{agents.Codex: {Sandboxed: true}, agents.OpenCode: {Sandboxed: true}}
	o.InSandbox = true
	m.Cfg.Tester.Agent = "claude"
	if k := m.TesterKind(o); k != agents.OpenCode {
		t.Errorf("sandboxed codex's tab, claude set: tested by %s, want opencode", k)
	}
}

// TestTesterRefusals: a tab has one tester; a kind not there, a model for
// an agent that takes none and an agent outside a sandbox for a sandboxed
// tab are refused, the one who asked told why; the config's model goes
// when none is named.
func TestTesterRefusals(t *testing.T) {
	m := &Core{Agents: []agents.Kind{agents.Claude, agents.Codex, "aider"}}
	m.AgentsAt = time.Now()
	m.Cfg.Tester.Models = map[agents.Kind]string{agents.Codex: "gpt-6.2-astra"}
	o, _ := testerTab(m, t.TempDir(), agents.Claude, false)

	spec := TesterSpec{}
	if why := m.testerRefusal(o, &spec); why != "" || spec.Kind != agents.Codex || spec.Model != "gpt-6.2-astra" {
		t.Fatalf("the config's tester: %q, %+v", why, spec)
	}
	for _, c := range []struct {
		spec TesterSpec
		want string
	}{
		{TesterSpec{Kind: "grok"}, `there is no agent "grok" here`},
		{TesterSpec{Kind: "aider", Model: "x"}, "cannot start aider with a model"},
		{TesterSpec{Kind: agents.Claude, Confined: true}, "you run in a sandbox"},
	} {
		var got hooks.Answer
		c.spec.Reply = func(a hooks.Answer) { got = a }
		if cmd := m.AskTester(o, c.spec); cmd != nil || !strings.Contains(got.Err, c.want) {
			t.Errorf("%+v: answered %+v, want %q", c.spec, got, c.want)
		}
	}

	_, extra := testerTab(m, t.TempDir(), agents.Claude, true, agents.Codex)
	var got hooks.Answer
	if cmd := m.AskTester(extra[0], TesterSpec{Reply: func(a hooks.Answer) { got = a }}); cmd != nil ||
		!strings.Contains(got.Err, "agent 2 (codex) is the tab's tester already") {
		t.Errorf("a second tester: %+v", got)
	}
}

// TestTesterNext: a change another agent made is told; none, or only the
// tester's own, is not; a tester that has not looked starts from now, and
// one that could not look stays where it was.
func TestTesterNext(t *testing.T) {
	for _, c := range []struct {
		from, tree string
		coder      bool
		tell       bool
		next       string
	}{
		{"a", "b", true, true, "b"},   // the others changed it
		{"a", "a", true, false, "a"},  // a turn that changed nothing
		{"a", "b", false, false, "b"}, // the tester's own tests
		{"", "b", true, false, "b"},   // the first look
		{"a", "", true, false, "a"},   // no look at all
	} {
		tell, next := TesterNext(c.from, c.tree, c.coder)
		if tell != c.tell || next != c.next {
			t.Errorf("%q→%q, coder %v: tell %v, next %q; want %v, %q", c.from, c.tree, c.coder, tell, next, c.tell, c.next)
		}
	}
}

// TestTesterAfterTurnWaits: the end of a turn in a tab with a tester
// starts one wait, which later turns put off rather than add to; a tab
// without one has none.
func TestTesterAfterTurnWaits(t *testing.T) {
	m := &Core{}
	o, _ := testerTab(m, t.TempDir(), agents.Claude, false, agents.Codex)
	if cmd := m.TesterAfterTurn(o); cmd != nil || o.TesterWaiting {
		t.Fatal("no tester, yet a wait")
	}

	m = &Core{}
	o, extra := testerTab(m, t.TempDir(), agents.Claude, true, agents.Codex, agents.Codex)
	coder, ts := extra[0], extra[1]
	if cmd := m.TesterAfterTurn(ts); cmd == nil || !o.TesterWaiting || o.TesterCoderTurn {
		t.Fatalf("the tester's turn: waiting %v, coder's turn %v", o.TesterWaiting, o.TesterCoderTurn)
	}
	due := o.TesterDue
	time.Sleep(time.Millisecond)
	if cmd := m.TesterAfterTurn(coder); cmd != nil || !o.TesterCoderTurn || !o.TesterDue.After(due) {
		t.Fatalf("a second turn during the wait: a second wait, or not put off (coder's turn %v)", o.TesterCoderTurn)
	}

	// Its end, before the wait put off is over: it waits on.
	if cmd := m.onTesterTick(testerTick{O: o}); cmd == nil || !o.TesterWaiting || o.TesterLooking {
		t.Fatal("a wait put off did not wait on")
	}
	// A reviewer's turn is none of the tester's business.
	r := &Tab{ReviewOf: o}
	if cmd := m.TesterAfterTurn(r); cmd != nil {
		t.Fatal("a reviewer's turn waited")
	}
}

// TestTesterToldOfChanges walks a tester through the others' turns in a
// real worktree: a file another agent changed is told of, once the agents
// have settled; a turn that changed nothing, and the tester's own tests,
// are not; and nothing is looked at while one is at work.
func TestTesterToldOfChanges(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	wt := t.TempDir()
	if out, err := exec.Command("git", "-C", wt, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(wt, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("main.go", "package main\n")
	m := &Core{}
	o, extra := testerTab(m, wt, agents.Claude, true, agents.Codex)
	ts := extra[0]
	tree, err := lookTrees(tabPaths(o))
	if err != nil {
		t.Fatal(err)
	}
	ts.TesterTree = tree

	// settle has the wait end, and the look at the worktree be taken up.
	settle := func() {
		t.Helper()
		o.TesterDue = time.Now().Add(-time.Second)
		cmd := m.onTesterTick(testerTick{O: o})
		if cmd == nil {
			return
		}
		ev, ok := cmd().(testerTree)
		if !ok {
			t.Fatal("the look gave no tree")
		}
		m.onTesterTree(ev)
	}
	told := func() []string {
		var out []string
		for _, msg := range ts.Messages {
			out = append(out, msg.Text)
		}
		ts.Messages = nil
		return out
	}

	// The tab's agent ends a turn that changed nothing.
	m.TesterAfterTurn(o)
	settle()
	if got := told(); len(got) != 0 {
		t.Fatalf("told of no change: %q", got)
	}

	// It changes a file, and is still at work when the wait ends.
	write("main.go", "package main\n\nfunc f() {}\n")
	m.TesterAfterTurn(o)
	o.Light = StWorking
	settle()
	if got := told(); len(got) != 0 || o.TesterLooking {
		t.Fatalf("looked while the agent works: %q", got)
	}
	// Its turn ends.
	o.Light = StIdle
	m.TesterAfterTurn(o)
	settle()
	got := told()
	if len(got) != 1 || !strings.Contains(got[0], "- main.go\n") || ts.TesterTree == tree {
		t.Fatalf("told %q, from %q", got, ts.TesterTree)
	}

	// The tester writes its tests: only its own, which it is not told of.
	write("main_test.go", "package main\n")
	m.TesterAfterTurn(ts)
	settle()
	if got := told(); len(got) != 0 {
		t.Fatalf("told of its own tests: %q", got)
	}

	// The agent changes a file while the tester is at work: told once the
	// tester's turn ends too.
	write("util.go", "package main\n")
	m.TesterAfterTurn(o)
	ts.Light = StWorking
	settle()
	if got := told(); len(got) != 0 {
		t.Fatalf("told while it works: %q", got)
	}
	ts.Light = StDone
	m.TesterAfterTurn(ts)
	settle()
	if got := told(); len(got) != 1 || !strings.Contains(got[0], "- util.go\n") || strings.Contains(got[0], "main.go") {
		t.Fatalf("after its turn: %q", got)
	}
}

// TestTesterTellsTheCoders: the tab's other agents are told as the tester
// starts and stops, but the one that asked for it, which is answered; a
// note not yet typed in is taken back by the one after it, rather than
// both going; the tester is never told.
func TestTesterTellsTheCoders(t *testing.T) {
	m := &Core{}
	o, extra := testerTab(m, t.TempDir(), agents.Claude, true, agents.Codex, agents.Codex)
	coder, ts := extra[0], extra[1]
	notes := func(a *Tab) []string {
		var out []string
		for _, msg := range a.Messages {
			out = append(out, msg.Text)
		}
		return out
	}

	m.tellCoders(o, ts, true, "", coder)
	if got := notes(o); len(got) != 1 || got[0] != tester.CoderStart(3, "codex") {
		t.Fatalf("the tab's agent was told %q", got)
	}
	if got := notes(coder); len(got) != 0 {
		t.Fatalf("the agent that asked was told %q", got)
	}

	// Stopped before the first note was typed in: neither goes.
	m.TesterGone(o, ts, "was closed", nil)
	if got := notes(o); len(got) != 0 || !o.TesterOff {
		t.Fatalf("both notes left: %q", got)
	}
	if got := notes(coder); len(got) != 1 || !strings.Contains(got[0], "write and run tests yourself again") {
		t.Fatalf("the agent that asked: %q", got)
	}
	if got := notes(ts); len(got) != 0 {
		t.Fatalf("the tester was told %q", got)
	}

	// Gone once: told once.
	m.TesterGone(o, ts, "has stopped", nil)
	if got := notes(coder); len(got) != 1 {
		t.Fatalf("told twice it stopped: %q", got)
	}

	// Started again, once the note it stopped has been typed in.
	coder.Messages = nil
	m.TesterBack(o, ts)
	if got := notes(coder); len(got) != 1 || got[0] != tester.CoderStart(3, "codex") || o.TesterOff {
		t.Fatalf("back: %q", got)
	}
	if got := notes(o); len(got) != 1 {
		t.Fatalf("back, the tab's agent: %q", got)
	}
}

// TestClosingTheTesterTellsTheCoders: closing the tester's pane tells the
// others they test again; closing another agent's does not.
func TestClosingTheTesterTellsTheCoders(t *testing.T) {
	m := &Core{}
	o, extra := testerTab(m, t.TempDir(), agents.Claude, true, agents.Codex, agents.Codex)
	coder, ts := extra[0], extra[1]
	m.ClosePane(o, coder.PaneOf(), nil)
	if len(o.Messages) != 0 {
		t.Fatalf("closing a coder: %+v", o.Messages)
	}
	m.ClosePane(o, ts.PaneOf(), nil)
	if len(o.Messages) != 1 || !strings.Contains(o.Messages[0].Text, "this tab's tester, was closed") || !o.Messages[0].Auto {
		t.Fatalf("closing the tester: %+v", o.Messages)
	}
	if m.TesterOf(o) != nil {
		t.Fatal("the tester is still there")
	}
}

// TestTesterStopFromAnAgent: nerdr tester --stop closes the tester, and
// says so; with none, says there is none.
func TestTesterStopFromAnAgent(t *testing.T) {
	m := &Core{}
	o, extra := testerTab(m, t.TempDir(), agents.Claude, true, agents.Codex)
	o.HookID = "hook-1"
	ask := func() hooks.Answer {
		reply := make(chan hooks.Answer, 1)
		m.OnTester(hooks.Report{Method: hooks.Tester, Pane: "hook-1", Stop: true, Reply: reply})
		return <-reply
	}
	if a := ask(); !strings.Contains(a.Text, "Stopped agent 2 (codex)") || m.TesterOf(o) != nil || extra[0].PaneOf() != nil {
		t.Fatalf("stop: %+v", a)
	}
	// The agent that stopped it is answered, not told as well.
	if len(o.Messages) != 0 {
		t.Fatalf("told %+v", o.Messages)
	}
	if a := ask(); !strings.Contains(a.Text, "no tester") {
		t.Fatalf("stop with none: %+v", a)
	}
}

// TestTesterListedInAgents: the tab's agents, listed for an agent, say
// which is the tester.
func TestTesterListedInAgents(t *testing.T) {
	m := &Core{}
	o, extra := testerTab(m, t.TempDir(), agents.Claude, true, agents.Codex)
	if got := m.AgentList(o, o); got != "1:claude (you), 2:codex (the tester)" {
		t.Errorf("listed for the tab's agent: %q", got)
	}
	if got := m.AgentList(o, extra[0]); got != "1:claude, 2:codex (you, the tester)" {
		t.Errorf("listed for the tester: %q", got)
	}
	if got := m.PaneName(o, extra[0].PaneOf()); got != "2:codex · tester" {
		t.Errorf("its pane: %q", got)
	}
}

// TestTesterIsKept: the tester's mark and where it last looked from are
// saved with the tab, for it to be resumed as the tester.
func TestTesterIsKept(t *testing.T) {
	st := state.Tab{ID: "a", Tester: true, TesterTree: "abc"}
	o := &Tab{}
	o.ID, o.Dir = "tab", t.TempDir()
	o.Agents = []state.Tab{st}
	m := &Core{}
	m.RestoreAgents(o)
	ts := m.TesterOf(o)
	if ts == nil || ts.TesterTree != "abc" {
		t.Fatalf("restored: %+v", ts)
	}
}

// TestTesterTakesItsPickPane: the tester started from the pane it was
// picked in takes that pane's place, rather than one of its own last.
func TestTesterTakesItsPickPane(t *testing.T) {
	m := &Core{}
	o, _ := testerTab(m, t.TempDir(), agents.Claude, false, agents.Codex)
	pick := &PaneTab{Kind: PaneReview, Of: o, Tester: true}
	o.PaneList = append(o.Panes(), pick, &PaneTab{Kind: PaneShell})
	a := &Tab{PartOf: o}
	a.Agent, a.Num, a.Tester = agents.Codex, 3, true
	o.PaneList = append(o.PaneList, &PaneTab{Kind: PaneAgent, A: a})
	m.intoPickPane(o, a, pick)
	ps := o.Panes()
	if len(ps) != 4 || ps[2].A != a || ps[3].Kind != PaneShell || slices.Contains(ps, pick) {
		t.Fatalf("panes: %+v", ps)
	}
	if got := m.PaneName(o, pick); got != "tester…" {
		t.Errorf("the pick pane is named %q", got)
	}
}
