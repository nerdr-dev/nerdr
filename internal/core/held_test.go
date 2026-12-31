package core

import (
	"github.com/nerdr-dev/nerdr/internal/plugin"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/codereview"
	"github.com/nerdr-dev/nerdr/internal/config"
	"github.com/nerdr-dev/nerdr/internal/holder"
	"github.com/nerdr-dev/nerdr/internal/hooks"
	"github.com/nerdr-dev/nerdr/internal/spawn"
	"github.com/nerdr-dev/nerdr/internal/state"
	"github.com/nerdr-dev/nerdr/internal/term"
)

// heldCore is a core over a holder in this process, with one tab whose
// agent is script, not started yet, and asked what starting it asks.
func heldCore(t *testing.T, cl *holder.Client, script string) (*Core, *Tab) {
	t.Helper()
	c, tb := heldCoreUnasked(t, cl, script)
	askedHelp(c.Cfg.Agents)
	return c, tb
}

// heldCoreUnasked is heldCore with script not asked anything yet.
func heldCoreUnasked(t *testing.T, cl *holder.Client, script string) (*Core, *Tab) {
	t.Helper()
	held, err := NewHeld(cl)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(script)
	tb := &Tab{AgentState: Agent{Tab: state.Tab{ID: "tab1", Name: "a", Dir: dir, Agent: agents.Codex}}}
	c := &Core{Client: NoClient{}, Tabs: []*Tab{tb}, Wake: make(chan struct{}, 1), Held: held,
		Cfg: config.Config{Agents: map[agents.Kind]agents.Spec{agents.Codex: {Command: []string{script}}}}}
	return c, tb
}

func agentScript(t *testing.T, body string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "agent.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

// Over a holder, an agent and a terminal run there, marked with what a
// core started later needs to take them up: the agent's sandbox and the
// secret its reports are known by, and which tab each is of.
func TestProgramsRunInTheHolderMarked(t *testing.T) {
	cl := inProcessHolder(t)
	c, tb := heldCore(t, cl, agentScript(t, "echo ready; exec cat\n"))
	c.Start(tb, false)
	if tb.Pane == nil {
		t.Fatalf("not started: %s", tb.Err)
	}
	c.NewShellIn(tb, true)
	progs, err := cl.List()
	if err != nil || len(progs) != 2 {
		t.Fatalf("list: %+v %v", progs, err)
	}
	for _, p := range progs {
		l, ok := ParseLabel(p.Label)
		if !ok || l.Tab != "tab1" {
			t.Fatalf("label of %s: %q", p.ID, p.Label)
		}
		switch l.Kind {
		case HeldAgent:
			if p.Secret != tb.HookKey() || p.Sandboxed != tb.InSandbox || p.Pid != tb.Pane.Pid() {
				t.Errorf("agent: %+v", p)
			}
		case HeldShell:
			if l.N != 1 || p.Secret != "" {
				t.Errorf("shell: %+v %+v", p, l)
			}
		default:
			t.Errorf("kind %q", l.Kind)
		}
	}
}

// Once a held pane has gone quiet, the holder is sent its screen, at the
// position the screen has got to; not again while nothing more is drawn.
func TestQuietScreensAreCheckpointed(t *testing.T) {
	cl := inProcessHolder(t)
	c, tb := heldCore(t, cl, agentScript(t, "printf 'hello from the agent'; exec cat\n"))
	c.Start(tb, false)
	if tb.Pane == nil {
		t.Fatalf("not started: %s", tb.Err)
	}
	id := tb.Pane.HeldID()
	stop := make(chan struct{})
	defer close(stop)
	go c.Checkpoints(stop)
	waitFor(t, "a checkpoint", func() bool {
		pos, _, err := cl.FetchCheckpoint(id)
		return err == nil && pos == int64(len("hello from the agent"))
	})
	_, block, _ := cl.FetchCheckpoint(id)
	sc := term.NewScreen(10, 3)
	if err := sc.Restore(block); err != nil {
		t.Fatal(err)
	}
	if got := strings.ReplaceAll(strings.TrimSpace(sc.Snapshot().Screen), "\n", ""); got != "hello from the agent" {
		t.Fatalf("checkpoint shows %q", got)
	}
}

// Finding the held panes leaves the plugins' runs and screens alone.
func TestHeldPanesStopsNothing(t *testing.T) {
	cl := inProcessHolder(t)
	c, _ := heldCore(t, cl, agentScript(t, "exec cat\n"))
	run := &PluginRun{Id: "r", Proc: &RunProc{Proc: &signalled{}, Stopped: make(chan struct{})}}
	c.PluginRuns.Runs = map[string]*PluginRun{"k": run}
	c.PluginRuns.ByID = map[string]*PluginRun{"r": run}
	c.Mu.Lock()
	c.heldPanes()
	c.Mu.Unlock()
	if run.Proc.Proc.(*signalled).asked {
		t.Fatal("a run was stopped")
	}
}

// signalled is a program that is gone, and says whether it was asked.
type signalled struct {
	spawn.Proc
	asked bool
}

func (s *signalled) Pid() int { return 1 << 22 }
func (s *signalled) Signal(pg int, sig syscall.Signal) error {
	s.asked = true
	return syscall.ESRCH
}

// A core started after one that crashed takes up the agent and terminal
// the holder kept: the same processes, the agent known by the same secret,
// and the screens as they were, from the checkpoint and the output after
// it.
func TestANewCoreTakesUpWhatTheHolderKept(t *testing.T) {
	h := holder.New()
	clA, err := h.Connect()
	if err != nil {
		t.Fatal(err)
	}
	script := agentScript(t, "echo before; exec cat\n")
	a, tabA := heldCore(t, clA, script)
	a.Start(tabA, false)
	if tabA.Pane == nil {
		t.Fatalf("not started: %s", tabA.Err)
	}
	shell, _ := a.NewShellIn(tabA, true)
	if shell == nil {
		t.Fatal("no terminal")
	}
	waitFor(t, "the agent's first line", func() bool { return strings.Contains(tabA.Pane.Snapshot().Screen, "before") })
	waitFor(t, "the agent to go quiet", func() bool { return tabA.Pane.Quiet() >= CheckpointQuiet })
	a.checkpoint(heldPane{tabA.Pane.HeldID(), tabA.Pane}, map[string]int64{})
	if pos, _, _ := clA.FetchCheckpoint(tabA.Pane.HeldID()); pos <= 0 {
		t.Fatalf("no checkpoint: %d", pos)
	}
	tabA.Pane.Write([]byte("after\r"))
	// Twice: the terminal's echo, and cat's own. With only the first here, the
	// holder could get the second once this core is gone.
	waitFor(t, "the line after the checkpoint", func() bool { return strings.Count(tabA.Pane.Snapshot().Screen, "after") >= 2 })
	pid, shellPid, secret := tabA.Pane.Pid(), shell.Shell.Pid(), tabA.HookKey()
	clA.Close() // the core is gone, its panes with it

	clB, err := h.Connect()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clB.Shutdown() })
	b, tabB := heldCore(t, clB, script)
	b.Mu.Lock()
	b.TakeUpHeld()
	b.Start(tabB, true)
	b.Mu.Unlock()
	if tabB.Pane == nil || tabB.Pane.Pid() != pid || tabB.HookKey() != secret {
		t.Fatalf("agent not taken up: %+v", tabB.Pane)
	}
	want := tabA.Pane.Text(100)
	waitFor(t, "the screen as it was", func() bool { return tabB.Pane.Text(100) == want })
	if !strings.Contains(want, "before") || !strings.Contains(want, "after") {
		t.Fatalf("the agent showed %q", want)
	}
	if tabB.Pane.Incomplete() {
		t.Error("marked incomplete")
	}
	var shells []*PaneTab
	for _, p := range tabB.Panes() {
		if p.Kind == PaneShell {
			shells = append(shells, p)
		}
	}
	if len(shells) != 1 || shells[0].Shell.Pid() != shellPid || shells[0].N != shell.N {
		t.Fatalf("terminal not taken up: %+v", shells)
	}
	tabB.Pane.Write([]byte("on\r"))
	waitFor(t, "the agent to go on", func() bool { return strings.Count(tabB.Pane.Text(100), "on") >= 2 })
	if b.HeldLeft() != 0 {
		t.Errorf("%d programs left", b.HeldLeft())
	}
}

// A plugin's screen and a run of it, started by a core that crashed, go
// back to their tab: the run with what it printed, and the screen with the
// file it is told of runs in.
func TestANewCoreTakesUpPluginsFromTheHolder(t *testing.T) {
	h := holder.New()
	clA, err := h.Connect()
	if err != nil {
		t.Fatal(err)
	}
	events := filepath.Join(t.TempDir(), "events.jsonl")
	if err := os.WriteFile(events, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	spawnLabelled := func(s spawn.Spec, l Label) {
		c := &Core{Held: &Held{Client: clA}}
		c.Hold(&s, l, false, "")
		if _, err := clA.Spawn(s); err != nil {
			t.Fatal(err)
		}
	}
	spawnLabelled(spawn.Spec{Argv: []string{"sh", "-c", "echo screen; exec cat"}, PTY: true, W: 20, H: 4},
		Label{Kind: HeldPluginUI, Tab: "tab1", Plugin: "/p", Key: "k", Events: events})
	spawnLabelled(spawn.Spec{Argv: []string{"sh", "-c", "echo ran; sleep 2; echo later; exec sleep 60"}},
		Label{Kind: HeldRun, Tab: "tab1", Plugin: "/p", Key: "k", Run: "r1", From: "tab1", Watch: true})
	waitFor(t, "the run's first line in the holder", func() bool {
		progs, _ := clA.List()
		for _, p := range progs {
			if l, _ := ParseLabel(p.Label); l.Kind == HeldRun && p.Pos > 0 {
				return true
			}
		}
		return false
	})
	spawnLabelled(spawn.Spec{Argv: []string{"sleep", "60"}}, Label{Kind: HeldShell, Tab: "closed"})
	clA.Close()

	clB, err := h.Connect()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clB.Shutdown() })
	b, tb := heldCore(t, clB, agentScript(t, "exec cat\n"))
	b.Mu.Lock()
	b.TakeUpHeld()
	b.Mu.Unlock()
	u := b.PluginUIs["tab1\x00/p"]
	if u == nil || u.Key != "k" || u.Events == nil || u.Events.Name() != events {
		t.Fatalf("plugin screen: %+v", u)
	}
	waitFor(t, "the plugin's screen", func() bool { return strings.Contains(u.Pane.Text(10), "screen") })
	b.PluginEvent(PluginKey(tb, "/p", false), map[string]any{"run": "r1"})
	if got, _ := os.ReadFile(events); !strings.Contains(string(got), "r1") {
		t.Fatalf("events file: %q", got)
	}
	run := b.PluginRuns.ByID["r1"]
	if run == nil || run.T != tb || run.From != tb || !run.Watch || run.Dir != "/p" {
		t.Fatalf("run: %+v", run)
	}
	waitFor(t, "what the run printed", func() bool {
		run.Proc.Mu.Lock()
		defer run.Proc.Mu.Unlock()
		return strings.Contains(string(run.Proc.Raw), "ran")
	})
	// What it printed before the crash was told of then: only what comes
	// after goes to the plugin's screen and the agent watching.
	b.Mu.Lock()
	b.PumpRuns(time.Now())
	b.Mu.Unlock()
	if got, _ := os.ReadFile(events); strings.Contains(string(got), "ran") {
		t.Fatalf("told again: %q", got)
	}
	waitFor(t, "the run's next line", func() bool {
		b.Mu.Lock()
		defer b.Mu.Unlock()
		b.PumpRuns(time.Now())
		got, _ := os.ReadFile(events)
		return strings.Contains(string(got), "later")
	})
	if got, _ := os.ReadFile(events); strings.Contains(string(got), "ran") {
		t.Fatalf("told again: %q", got)
	}
	if b.HeldLeft() != 1 {
		t.Errorf("%d programs left, want the closed tab's terminal", b.HeldLeft())
	}
}

// A review going on when the core crashed is taken up by the core started
// again: the session kept it, the holder its reviewer, which sent its
// review before the crash and is the same process after.
func TestANewCoreTakesUpAReview(t *testing.T) {
	h := holder.New()
	clA, err := h.Connect()
	if err != nil {
		t.Fatal(err)
	}
	script := agentScript(t, "echo agent; exec cat\n")
	a, tabA := heldCore(t, clA, script)
	a.Root = t.TempDir()
	reviewer := []string{agentScript(t, "echo reviewing; exec cat\n")}
	a.Cfg.Agents[agents.Claude] = agents.Spec{Command: reviewer}
	a.Cfg.Agents[agents.OpenCode] = agents.Spec{Command: reviewer}
	askedHelp(a.Cfg.Agents)
	a.Start(tabA, false)
	a.StartReview(tabA, Reviewer{Kind: agents.Claude}, "main", "tree1", "the parser")
	a.AddReviewer(tabA, Reviewer{Kind: agents.OpenCode})
	if tabA.Review == nil || len(tabA.Review.Seats) != 2 {
		t.Fatalf("no review: %+v", tabA.Review)
	}
	// One the agent asked for, after a round of them, given another
	// prompt since: kept as asked for, the round counting for nothing.
	tabA.Review.Asked, tabA.Review.Other, tabA.AskedRounds = true, true, 1
	r := tabA.Review.Seats[0].R
	a.OnReview(hooks.Report{Pane: r.HookKey(), Review: &codereview.Result{Verdict: "approve", Summary: "fine"}})
	if tabA.Review == nil || tabA.Review.Seats[0].Res == nil {
		t.Fatal("the review ended, or the verdict was not taken")
	}
	phase, round, pid := tabA.Review.Phase, tabA.Review.Round, r.Pane.Pid()
	clA.Close()

	sess, err := state.Load(a.Root)
	if err != nil || len(sess.Tabs) != 1 || sess.Tabs[0].Review == nil {
		t.Fatalf("session: %+v %v", sess, err)
	}
	clB, err := h.Connect()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clB.Shutdown() })
	b, _ := heldCore(t, clB, script)
	b.Root = a.Root
	tabB := &Tab{AgentState: Agent{Tab: sess.Tabs[0], Light: StStarting}}
	b.Tabs = []*Tab{tabB}
	b.Mu.Lock()
	b.TakeUpHeld()
	b.Start(tabB, true)
	b.Mu.Unlock()
	run := tabB.Review
	if run == nil || run.Phase != phase || run.Round != round || run.Focus != "the parser" || len(run.Seats) != 2 || !run.Asked || !run.Other {
		t.Fatalf("review: %+v", run)
	}
	if n := tabB.AskedRoundsNow(); n != 1 {
		t.Fatalf("asked rounds %d after the restart", n)
	}
	s := run.Seats[0]
	if s.R.Pane == nil || s.R.Pane.Pid() != pid || s.R.ReviewOf != tabB || s.Res == nil || s.Res.Verdict != "approve" {
		t.Fatalf("reviewer: %+v", s)
	}
	if o := run.Seats[1]; o.R.Pane == nil || o.Res != nil || o.R.Agent != agents.OpenCode {
		t.Fatalf("second reviewer: %+v", o)
	}
	if p := s.R.PaneOf(); p == nil || p.Kind != PaneReview {
		t.Fatalf("reviewer's pane: %+v", p)
	}
	if tabB.Tab.Review != nil {
		t.Error("the kept review left on the tab")
	}
	if b.HeldLeft() != 0 {
		t.Errorf("%d programs left", b.HeldLeft())
	}
}

// Without a holder the session keeps no review, as before.
func TestNoReviewSavedWithoutAHolder(t *testing.T) {
	c := &Core{Client: NoClient{}, Root: t.TempDir()}
	tb := &Tab{AgentState: Agent{Tab: state.Tab{ID: "x", Name: "x"}}}
	tb.Review = &ReviewRun{Id: "r", Round: 1}
	c.Tabs = []*Tab{tb}
	c.SaveSession()
	sess, err := state.Load(c.Root)
	if err != nil || len(sess.Tabs) != 1 || sess.Tabs[0].Review != nil {
		t.Fatalf("session: %+v %v", sess, err)
	}
}

// An agent beside a tab's own, kept by the holder, is the tab's to take
// up, not a program left over; and so is one of a tab that would sleep.
func TestHeldAgentsBesideATab(t *testing.T) {
	h := holder.New()
	clA, err := h.Connect()
	if err != nil {
		t.Fatal(err)
	}
	script := agentScript(t, "exec cat\n")
	a, tabA := heldCore(t, clA, script)
	extra := &Tab{AgentState: Agent{Tab: state.Tab{ID: "extra1", Name: "a", Dir: tabA.Dir, Agent: agents.Codex}}, PartOf: tabA}
	tabA.PaneList = append(tabA.Panes(), &PaneTab{Kind: PaneAgent, A: extra})
	a.Start(extra, false)
	if extra.Pane == nil {
		t.Fatalf("not started: %s", extra.Err)
	}
	clA.Close()

	clB, err := h.Connect()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clB.Shutdown() })
	b, tabB := heldCore(t, clB, script)
	extraB := &Tab{AgentState: Agent{Tab: extra.Tab}, PartOf: tabB}
	tabB.PaneList = append(tabB.Panes(), &PaneTab{Kind: PaneAgent, A: extraB})
	if n := b.HeldLeft(); n != 0 {
		t.Errorf("%d programs left over", n)
	}
	if !b.HeldAgent(tabB) {
		t.Error("the tab could sleep with its agent running unseen")
	}
	b.Start(extraB, true)
	if extraB.Pane == nil || extraB.Pane.Pid() != extra.Pane.Pid() {
		t.Fatalf("not taken up: %+v", extraB.Pane)
	}
	if b.HeldAgent(tabB) {
		t.Error("still waiting once taken up")
	}
}

// An agent started in a sandbox stays in one for a core started after a
// crash, the config since turned the other way: the holder's mark is
// what counts, not the config. (A program the holder has no mark of
// counts as in one: see the holder's TestSpawnKeepsTheSpecsIDAndMark.)
func TestTheSandboxMarkOutlivesACrash(t *testing.T) {
	h := holder.New()
	clA, err := h.Connect()
	if err != nil {
		t.Fatal(err)
	}
	script := agentScript(t, "exec cat\n")
	a, tabA := heldCore(t, clA, script)
	a.Cfg.Agents[agents.Codex] = agents.Spec{Command: []string{script}, Sandboxed: true}
	askedHelp(a.Cfg.Agents)
	// Supply a successful probe result: this test exercises the holder
	// retaining the sandbox mark, not an actual sandbox wrapper.
	if cmd := a.Start(tabA, false); cmd != nil {
		if ev, ok := cmd().(SpawnReady); ok {
			ev.Prep.Check = &SandboxCheckedMsg{OK: true}
			a.OnSpawnReady(ev)
		}
	}
	if tabA.Pane == nil || !tabA.InSandbox {
		t.Fatalf("not started in a sandbox: %s", tabA.Err)
	}
	pid := tabA.Pane.Pid()
	clA.Close() // crashed

	clB, err := h.Connect()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clB.Shutdown() })
	b, tabB := heldCore(t, clB, script) // sandboxed = false now
	b.Mu.Lock()
	b.TakeUpHeld()
	cmd := b.Start(tabB, true)
	b.Mu.Unlock()
	if tabB.Pane == nil || tabB.Pane.Pid() != pid {
		t.Fatalf("agent not taken up: %+v", tabB.Pane)
	}
	if !tabB.InSandbox || !b.Confined(hooks.Report{}, tabB) {
		t.Error("the agent lost its sandbox with the crash")
	}
	if cmd != nil {
		t.Error("an agent taken up is checked again") // it was, when it started
	}

}

// An agent that ended while no core ran is taken up with when it started,
// read before the new core has the holder reap it: a process later given
// its id is not taken for it.
func TestAnAgentThatEndedIsTakenUpWithItsStart(t *testing.T) {
	h := holder.New()
	clA, err := h.Connect()
	if err != nil {
		t.Fatal(err)
	}
	script := agentScript(t, "until [ -e \"$0.end\" ]; do sleep 0.02; done\n")
	a, tabA := heldCore(t, clA, script)
	a.Start(tabA, false)
	if tabA.Pane == nil || tabA.PidStart == 0 {
		t.Fatalf("not started, or no start: %s", tabA.Err)
	}
	pid, start := tabA.Pane.Pid(), tabA.PidStart
	clA.Close()
	// It ends only now: a core that saw its exit would have had it reaped.
	if err := os.WriteFile(script+".end", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the agent to end", func() bool {
		out, _ := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
		stat := strings.TrimSpace(string(out))
		return stat == "" || stat[0] == 'Z'
	})

	clB, err := h.Connect()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clB.Shutdown() })
	b, tabB := heldCore(t, clB, script)
	b.Mu.Lock()
	b.Start(tabB, true)
	b.Mu.Unlock()
	if tabB.Pane == nil || tabB.Pane.Pid() != pid {
		t.Fatalf("agent not taken up: %+v", tabB.Pane)
	}
	waitFor(t, "its exit", func() bool { exited, _, _ := tabB.Pane.Exited(); return exited })
	if tabB.PidStart != start {
		t.Errorf("start %d, was %d", tabB.PidStart, start)
	}
	stranger := hooks.Peer{Known: true, Chain: []int{pid, 1}, Starts: []uint64{start + 1, 1}}
	b.Mu.Lock()
	r := b.Vouch(hooks.Report{Pane: tabB.HookKey(), Peer: stranger})
	b.Mu.Unlock()
	if !r.Unvouched {
		t.Error("a process with the ended agent's id vouched for")
	}
}

// A program in the holder that no tab takes up, a terminal of a tab
// closed while no core ran, is shown, not stopped, until the user stops
// it: hung up, then killed should it ignore that, and let go of.
func TestProgramsInNoTabAreShownAndStoppedOnlyWhenAsked(t *testing.T) {
	h := holder.New()
	clA, err := h.Connect()
	if err != nil {
		t.Fatal(err)
	}
	a, tabA := heldCore(t, clA, agentScript(t, "exec cat\n"))
	shell, _ := a.NewShellIn(tabA, true)
	if shell == nil {
		t.Fatal("no terminal")
	}
	pid := shell.Shell.Pid()
	clA.Close()

	clB, err := h.Connect()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clB.Shutdown() })
	b, _ := heldCore(t, clB, agentScript(t, "exec cat\n"))
	b.Tabs = nil // the tab was closed
	b.Mu.Lock()
	b.TakeUpHeld()
	b.NoteUnseen()
	b.Mu.Unlock()
	if len(b.Unseen) != 1 || b.Unseen[0].Pid != pid || b.Unseen[0].What != "terminal 1 of a tab since closed" || b.HeldLeft() != 1 {
		t.Fatalf("unseen %+v", b.Unseen)
	}
	time.Sleep(200 * time.Millisecond)
	if syscall.Kill(pid, 0) != nil {
		t.Fatal("stopped before it was asked to be")
	}

	old := unseenStopGrace
	unseenStopGrace = 300 * time.Millisecond
	t.Cleanup(func() { unseenStopGrace = old })
	b.Mu.Lock()
	cmd := StopUnseen{}.Do(b)
	b.Mu.Unlock()
	if len(b.Unseen) != 0 || cmd == nil {
		t.Fatalf("still shown %+v, or nothing to do", b.Unseen)
	}
	cmd()
	waitFor(t, "the holder to let go of it", func() bool {
		progs, _ := clB.List()
		return len(progs) == 0
	})
	if err := syscall.Kill(pid, 0); err != syscall.ESRCH {
		t.Errorf("still there: %v", err)
	}
}

// A global plugin's run goes on when its agent and tab are gone and no
// command waits on it: after a crash it is taken up though its tab was
// closed, and nerdr does not stop it.
func TestAGlobalRunOutlivesItsAgentAndTab(t *testing.T) {
	h := holder.New()
	clA, err := h.Connect()
	if err != nil {
		t.Fatal(err)
	}
	s := spawn.Spec{Argv: []string{"sh", "-c", "echo up; exec sleep 60"}}
	(&Core{Held: &Held{Client: clA}}).Hold(&s, Label{Kind: HeldRun, Tab: "closed", Plugin: "/g", Key: "k",
		Run: "g1", From: "closed", Global: true}, false, "")
	if _, err := clA.Spawn(s); err != nil {
		t.Fatal(err)
	}
	clA.Close()

	clB, err := h.Connect()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clB.Shutdown() })
	b, tb := heldCore(t, clB, agentScript(t, "exec cat\n"))
	b.Mu.Lock()
	defer b.Mu.Unlock()
	b.TakeUpHeld()
	run := b.PluginRuns.ByID["g1"]
	if run == nil || !run.Global || run.T != nil || run.From != nil {
		t.Fatalf("run: %+v", run)
	}
	g := plugin.Plugin{Name: "g", Dir: "/g", Scope: plugin.Global}
	if b.PluginRunOf(tb, g) != run {
		t.Error("another tab does not see it")
	}
	b.PumpRuns(time.Now().Add(2 * Orphaned))
	b.CheckPluginUIs()
	if run.StopBy != "" || b.PluginRunOf(tb, g) != run {
		t.Fatalf("stopped by %q", run.StopBy)
	}
	if why := b.GlobalBusy(tb, g); !strings.Contains(why, "g1") {
		t.Errorf("busy: %q", why)
	}
	run.Proc.Stop()
}

// An agent without hooks, at work as core is started again, counts as in
// use with nothing typed to it since; and one woken by a visit stays so
// over the restart until it works.
func TestTakenUpWorkCountsAsUse(t *testing.T) {
	h := holder.New()
	clA, err := h.Connect()
	if err != nil {
		t.Fatal(err)
	}
	script := agentScript(t, "exec cat\n")
	a, tabA := heldCore(t, clA, script)
	a.Start(tabA, false)
	if tabA.Pane == nil {
		t.Fatalf("not started: %s", tabA.Err)
	}
	a.Root = t.TempDir()
	tabA.Woken = true
	a.SaveSession()
	clA.Close()

	clB, err := h.Connect()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clB.Shutdown() })
	b, tabB := heldCore(t, clB, script)
	sess, err := state.Load(a.Root)
	if err != nil || len(sess.Tabs) != 1 {
		t.Fatalf("session: %v, %+v", err, sess.Tabs)
	}
	b.Root, tabB.Tab = a.Root, sess.Tabs[0]
	b.Start(tabB, true)
	if tabB.Pane == nil {
		t.Fatal("not taken up")
	}
	tabB.Light = StIdle
	if tabB.Lit() != StAsleep {
		t.Fatalf("shown %v after the restart", tabB.Lit())
	}
	old := time.Now().Add(-10 * 24 * time.Hour)
	tabB.LastActive = old
	tabB.Pane.Feed([]byte("\x1b]0;⠙ Agent\x07")) // codex's spinner
	b.DetectAgent(tabB, false, time.Now())
	if tabB.Light != StWorking || tabB.Tasked {
		t.Fatalf("light %v, tasked %v", tabB.Light, tabB.Tasked)
	}
	if tabB.LastActive.Equal(old) || tabB.Woken {
		t.Errorf("work taken up does not count: last active %v, woken %v", tabB.LastActive, tabB.Woken)
	}
	if sess, err = state.Load(a.Root); err != nil || sess.Tabs[0].Woken {
		t.Errorf("still saved as woken (%v)", err)
	}
}
