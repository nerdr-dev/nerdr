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
	"github.com/nerdr-dev/nerdr/internal/term"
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
	if cmd := m.TesterAfterTurn(ts); cmd == nil || !o.TesterWaiting || o.TesterCoderGen != 0 {
		t.Fatalf("the tester's turn: waiting %v, coders' turns %d", o.TesterWaiting, o.TesterCoderGen)
	}
	due := o.TesterDue
	time.Sleep(time.Millisecond)
	if cmd := m.TesterAfterTurn(coder); cmd != nil || o.TesterCoderGen != 1 || !o.TesterDue.After(due) {
		t.Fatalf("a second turn during the wait: a second wait, or not put off (coders' turns %d)", o.TesterCoderGen)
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

// TestTesterTellsTheCoders: the tab's other agents are told once the
// tester has started, but the one that asked for it, which is answered;
// a note not yet typed in is taken back by the opposite one for the same
// tester, rather than both going; the tester is never told.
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
	var answer hooks.Answer
	ts.TesterAsker, ts.TesterReply = coder, func(a hooks.Answer) { answer = a }
	ts.Pane = &term.Pane{}
	ts.Light = StStarting

	m.TesterSpawned(ts)
	if got := notes(o); len(got) != 1 || got[0] != tester.CoderStart(3, "codex") || !o.TesterTold {
		t.Fatalf("the tab's agent was told %q", got)
	}
	if got := notes(coder); len(got) != 0 || !strings.Contains(answer.Text, "Started agent 3 (codex)") {
		t.Fatalf("the agent that asked was told %q, answered %+v", got, answer)
	}
	// Started again, as after a restart: told once.
	m.TesterSpawned(ts)
	if got := notes(o); len(got) != 1 {
		t.Fatalf("told twice it started: %q", got)
	}

	// Stopped before the first note was typed in: neither goes.
	m.TesterGone(o, ts, "was closed", nil)
	if got := notes(o); len(got) != 0 || o.TesterTold {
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

	// Another tester starts while the note that the first stopped still
	// waits: both go, the one about the first not taken back.
	other := &Tab{PartOf: o}
	other.Agent, other.Num, other.Tester, other.Light, other.Pane = agents.OpenCode, 4, true, StStarting, &term.Pane{}
	m.TesterSpawned(other)
	if got := notes(coder); len(got) != 2 || got[1] != tester.CoderStart(4, "opencode") {
		t.Fatalf("another tester: %q", got)
	}
}

// TestTesterNotStarted: a tester whose program could not start, at once
// or later, does not have the others told it runs; the one that asked is
// told why; and its pane goes when it failed at once.
func TestTesterNotStarted(t *testing.T) {
	m := &Core{}
	o, extra := testerTab(m, t.TempDir(), agents.Claude, true, agents.Codex)
	ts := extra[0]
	var answer hooks.Answer
	ts.TesterReply = func(a hooks.Answer) { answer = a }
	ts.Light, ts.Err = StExited, "could not start codex: no such file"
	m.TesterSpawned(ts)
	if len(o.Messages) != 0 || o.TesterTold || !strings.Contains(answer.Err, "no such file") {
		t.Fatalf("told %+v, answered %+v", o.Messages, answer)
	}

	// Told it runs, then a restart that fails: told it stopped.
	ts.Pane, ts.Light = &term.Pane{}, StStarting
	m.TesterSpawned(ts)
	o.Messages = nil // typed in
	ts.Light = StExited
	m.TesterSpawned(ts)
	if len(o.Messages) != 1 || o.TesterTold {
		t.Fatalf("a restart that failed: %+v", o.Messages)
	}
}

// TestTesterLookRacesATurn: a turn of another agent that ends while the
// worktree is looked at has it looked at again, rather than what was seen
// in the middle of the turn taken for the tester's own; and a wait that
// ends during the look is not lost.
func TestTesterLookRacesATurn(t *testing.T) {
	m := &Core{}
	o, extra := testerTab(m, t.TempDir(), agents.Claude, true, agents.Codex)
	ts := extra[0]
	ts.TesterTree = "a"
	o.TesterLooking = true
	// The look began before the agent's turn; the turn ended meanwhile.
	m.TesterAfterTurn(o)
	ev := testerTree{O: o, From: "a", Tree: "b", Gen: 0}
	o.TesterWaiting = false // the turn's wait has ended, as the look's result comes in
	due := o.TesterDue
	if cmd := m.onTesterTree(ev); cmd == nil || !o.TesterWaiting || o.TesterDue.Before(due) {
		t.Fatal("no wait for the look again")
	}
	if ts.TesterTree != "a" || len(ts.Messages) != 0 || o.TesterSeenGen != 0 {
		t.Fatalf("a look from before the turn taken: from %q, told %+v", ts.TesterTree, ts.Messages)
	}
	// The wait's end while a look is under way: one more after it.
	o.TesterLooking, o.TesterDue = true, time.Now().Add(-time.Second)
	if cmd := m.onTesterTick(testerTick{O: o}); cmd != nil || !o.TesterAgain {
		t.Fatal("a wait that ended during the look was lost")
	}
	ev = testerTree{O: o, From: "a", Tree: "b", Gen: o.TesterCoderGen}
	m.onTesterTree(ev)
	if ts.TesterTree != "a" || !o.TesterWaiting {
		t.Fatal("not looked at again")
	}
	// Looked at again, settled: told.
	o.TesterWaiting = false
	m.onTesterTree(testerTree{O: o, From: "a", Tree: "b", Gen: o.TesterCoderGen})
	if ts.TesterTree != "b" || len(ts.Messages) != 1 {
		t.Fatalf("not told: from %q, %+v", ts.TesterTree, ts.Messages)
	}
	// One starting work while the tester's own changes are looked at: not
	// moved on past what it may write.
	o.Light = StWorking
	m.onTesterTree(testerTree{O: o, From: "b", Tree: "c", Gen: o.TesterCoderGen})
	if ts.TesterTree != "b" {
		t.Fatalf("moved on while an agent works: %q", ts.TesterTree)
	}
}

// TestTesterInASandboxedTab: an agent of the tab in a sandbox, not only
// its first, has its tester in one; changes go to a tester outside one,
// started before, only once the user says; and an agent in a sandbox does
// not stop one outside, nor the tester itself.
func TestTesterInASandboxedTab(t *testing.T) {
	m := &Core{Agents: []agents.Kind{agents.Claude, agents.Codex, agents.OpenCode}}
	m.AgentsAt = time.Now()
	m.Cfg.Agents = map[agents.Kind]agents.Spec{agents.OpenCode: {Sandboxed: true}}
	o, extra := testerTab(m, t.TempDir(), agents.Claude, false, agents.Codex)
	extra[0].InSandbox = true
	spec := TesterSpec{Kind: agents.Claude}
	if why := m.testerRefusal(o, &spec); !strings.Contains(why, "you run in a sandbox") {
		t.Fatalf("an unsandboxed tester for a sandboxed agent's worktree: %q", why)
	}
	if k := m.TesterKind(o); k != agents.OpenCode {
		t.Fatalf("tested by %s, want the sandboxed opencode", k)
	}

	m = &Core{}
	m.Cfg.Agents = map[agents.Kind]agents.Spec{agents.Codex: {Sandboxed: true}}
	o, extra = testerTab(m, t.TempDir(), agents.Claude, true, agents.Codex, agents.Claude)
	sandboxed, ts := extra[0], extra[1]
	sandboxed.InSandbox, sandboxed.HookID = true, "hook-s"
	ts.TesterTree = "a"
	o.TesterCoderGen = 1
	m.onTesterTree(testerTree{O: o, From: "a", Tree: "b", Gen: 1})
	if len(ts.Messages) != 1 || !ts.Messages[0].Sandboxed {
		t.Fatalf("changes from a sandbox to a tester outside one: %+v", ts.Messages)
	}

	reply := make(chan hooks.Answer, 1)
	m.OnTester(hooks.Report{Method: hooks.Tester, Pane: "hook-s", Stop: true, Reply: reply})
	if a := <-reply; !strings.Contains(a.Err, "you cannot stop it") || m.TesterOf(o) == nil {
		t.Fatalf("a sandboxed agent stopped the tester: %+v", a)
	}
	ts.HookID = "hook-t"
	m.OnTester(hooks.Report{Method: hooks.Tester, Pane: "hook-t", Stop: true, Reply: reply})
	if a := <-reply; !strings.Contains(a.Err, "you are the tester") {
		t.Fatalf("the tester stopped itself: %+v", a)
	}
}

// TestReviewLeavesTheTesterPick: a review of the tab's agent opens a pane
// of its own rather than taking the one the tester is being picked in.
func TestReviewLeavesTheTesterPick(t *testing.T) {
	m := &Core{}
	o, _ := testerTab(m, t.TempDir(), agents.Claude, false)
	pick := &PaneTab{Kind: PaneReview, Of: o, Tester: true}
	o.PaneList = append(o.Panes(), pick)
	r := &Tab{ReviewOf: o}
	if p := m.ReviewPaneFor(o, r); p == pick || pick.A != nil {
		t.Fatal("the review took the tester's pick pane")
	}
}

// TestTesterIsReviewedWhenAsked: a tester's turns start no review by
// themselves, but one it asked for goes on.
func TestTesterIsReviewedWhenAsked(t *testing.T) {
	m := &Core{}
	m.Cfg.Review.Auto, m.Cfg.Review.When = true, "turn"
	_, extra := testerTab(m, t.TempDir(), agents.Claude, true, agents.Codex)
	ts := extra[0]
	if cmd := m.AfterTurn(ts); cmd != nil {
		t.Fatal("a tester's turn reviewed by itself")
	}
	ts.ReviewAsk = &ReadyAsk{}
	if cmd := m.AfterTurn(ts); cmd == nil {
		t.Fatal("a review the tester asked for did not start")
	}
}

// TestTesterModelPicked: its own model, picked, is not the config's.
func TestTesterModelPicked(t *testing.T) {
	m := &Core{Agents: []agents.Kind{agents.Claude, agents.Codex}}
	m.AgentsAt = time.Now()
	m.Cfg.Tester.Models = map[agents.Kind]string{agents.Codex: "gpt-old"}
	o, _ := testerTab(m, t.TempDir(), agents.Claude, false)
	spec := TesterSpec{Kind: agents.Codex, ModelSet: true}
	if why := m.testerRefusal(o, &spec); why != "" || spec.Model != "" {
		t.Fatalf("its own, picked: %q, %q", why, spec.Model)
	}
}

// TestClosingTheTesterTellsTheCoders: closing the tester's pane tells the
// others they test again; closing another agent's does not.
func TestClosingTheTesterTellsTheCoders(t *testing.T) {
	m := &Core{}
	o, extra := testerTab(m, t.TempDir(), agents.Claude, true, agents.Codex, agents.Codex)
	coder, ts := extra[0], extra[1]
	o.TesterTold = true // told it runs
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

// TestTesterAfterASandboxedAgentLeft: a worktree an agent wrote in from a
// sandbox stays one for the tester after that agent is closed; the files
// told of from it are marked so whatever runs the tester.
func TestTesterAfterASandboxedAgentLeft(t *testing.T) {
	m := &Core{Agents: []agents.Kind{agents.Claude, agents.Codex}}
	m.AgentsAt = time.Now()
	o, _ := testerTab(m, t.TempDir(), agents.Claude, false)
	o.Sandboxed = true // an agent closed since ran in a sandbox here
	spec := TesterSpec{Kind: agents.Codex}
	if why := m.testerRefusal(o, &spec); !strings.Contains(why, "you run in a sandbox") {
		t.Fatalf("an unsandboxed tester after a sandboxed agent: %q", why)
	}

	m = &Core{}
	o, extra := testerTab(m, t.TempDir(), agents.Claude, true, agents.Codex)
	ts := extra[0]
	o.Sandboxed, ts.InSandbox, ts.TesterTree, o.TesterCoderGen = true, true, "a", 1
	m.onTesterTree(testerTree{O: o, From: "a", Tree: "b", Gen: 1})
	if len(ts.Messages) != 1 || !ts.Messages[0].Sandboxed {
		t.Fatalf("to a sandboxed tester, unmarked: %+v", ts.Messages)
	}
}

// TestTesterStopTakesBackTheAskersNote: the agent that stops the tester
// before its note that it started was typed in has that note taken back,
// though it is answered rather than told.
func TestTesterStopTakesBackTheAskersNote(t *testing.T) {
	m := &Core{}
	o, extra := testerTab(m, t.TempDir(), agents.Claude, true, agents.Codex)
	ts := extra[0]
	ts.Pane, ts.Light = &term.Pane{}, StStarting
	m.TesterSpawned(ts)
	if len(o.Messages) != 1 {
		t.Fatalf("not told: %+v", o.Messages)
	}
	m.TesterGone(o, ts, "was closed", o)
	if len(o.Messages) != 0 {
		t.Fatalf("the note it started left: %+v", o.Messages)
	}
}

// TestTesterLeftBehind: a tab moving without its tester has its agent
// told it stopped, or its note that it started taken back.
func TestTesterLeftBehind(t *testing.T) {
	m := &Core{}
	o, extra := testerTab(m, t.TempDir(), agents.Claude, true, agents.Codex)
	ts := extra[0]
	if got := TesterLeftBehind(o, ts, nil); len(got) != 0 {
		t.Fatalf("never told: %+v", got)
	}
	o.TesterTold = true
	got := TesterLeftBehind(o, ts, nil)
	if len(got) != 1 || !strings.Contains(got[0].Text, "stayed behind") {
		t.Fatalf("told: %+v", got)
	}
	waiting := []state.Message{{Text: tester.CoderStart(2, "codex"), Auto: true}, {Text: "go on", Auto: true}}
	if got := TesterLeftBehind(o, ts, waiting); len(got) != 1 || got[0].Text != "go on" {
		t.Fatalf("its note waiting: %+v", got)
	}
}

// TestTesterAskerAfterItsWait: the agent that asked for a tester, when it
// has stopped waiting for the answer, or the tester failed to start and
// started later, is told as the others are.
func TestTesterAskerAfterItsWait(t *testing.T) {
	m := &Core{}
	o, extra := testerTab(m, t.TempDir(), agents.Claude, true, agents.Codex)
	ts := extra[0]
	ts.TesterAsker, ts.TesterDeadline = o, time.Now().Add(-time.Second)
	ts.TesterReply = func(hooks.Answer) { t.Fatal("answered after it stopped waiting") }
	ts.Pane, ts.Light = &term.Pane{}, StStarting
	m.TesterSpawned(ts)
	if len(o.Messages) != 1 {
		t.Fatalf("the asker not told: %+v", o.Messages)
	}

	m = &Core{}
	o, extra = testerTab(m, t.TempDir(), agents.Claude, true, agents.Codex)
	ts = extra[0]
	ts.TesterAsker, ts.Light = o, StExited
	m.TesterSpawned(ts)
	ts.Pane, ts.Light = &term.Pane{}, StStarting
	m.TesterSpawned(ts) // restarted by the user
	if len(o.Messages) != 1 {
		t.Fatalf("the asker of a tester that failed, then ran, not told: %+v", o.Messages)
	}
}

// TestTesterClosedWhileStarting: the agent waiting to hear whether the
// tester started is told it did not, when its pane, or its tab, is closed
// first.
func TestTesterClosedWhileStarting(t *testing.T) {
	m := &Core{}
	o, extra := testerTab(m, t.TempDir(), agents.Claude, true, agents.Codex)
	ts := extra[0]
	var answer hooks.Answer
	ts.TesterReply = func(a hooks.Answer) { answer = a }
	m.ClosePane(o, ts.PaneOf(), nil)
	if !strings.Contains(answer.Err, "was closed before it started") {
		t.Fatalf("pane closed: %+v", answer)
	}

	m = &Core{}
	o, extra = testerTab(m, t.TempDir(), agents.Claude, true, agents.Codex)
	ts = extra[0]
	answer = hooks.Answer{}
	ts.TesterReply = func(a hooks.Answer) { answer = a }
	m.CloseTab(o, false, false, nil)
	if !strings.Contains(answer.Err, "was closed with its tab") {
		t.Fatalf("tab closed: %+v", answer)
	}
}
