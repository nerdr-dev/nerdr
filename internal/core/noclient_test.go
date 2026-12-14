package core

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/config"
	"github.com/nerdr-dev/nerdr/internal/hooks"
	"github.com/nerdr-dev/nerdr/internal/plugin"
	"github.com/nerdr-dev/nerdr/internal/state"
	"github.com/nerdr-dev/nerdr/internal/workspace"
)

// TestNoClientAllowsNothing: what needs the user's yes does not happen while
// nobody is there to say it. It waits, or is refused; it is never taken as yes.
func TestNoClientAllowsNothing(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, workspace.RepoConfigFile), []byte(`setup = "make deps"`), 0o644); err != nil {
		t.Fatal(err)
	}
	core := &Core{Client: NoClient{}}
	ran := false
	cmd := core.AskSetup([]string{repo}, func() Cmd {
		ran = true
		return nil
	})
	if ran || cmd != nil {
		t.Fatal("a repository's setup ran with nobody to allow it")
	}
	if !core.Asked(AskRepoSetup) {
		t.Fatal("the question did not wait for a client")
	}
	var c Client = NoClient{}
	if c.AgentVisible(TabRef{Tab: "a"}) {
		t.Fatal("an agent counted as looked at with nobody there")
	}
	if c.DialogClosed() {
		t.Fatal("a dialog could open with nobody there")
	}
}

// TestNoClientRunsNoPluginForASandboxedAgent: an allowed plugin, asked for by
// an agent in a sandbox, needs a yes nobody can give. The question waits in
// core for a client; unanswered in time, the plugin has not run and the agent
// is told to ask again. What only reads is still answered.
func TestNoClientRunsNoPluginForASandboxedAgent(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	marker := filepath.Join(t.TempDir(), "ran")
	dir := filepath.Join(plugin.UserDir(config.Path()), "free")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	toml := fmt.Sprintf("description = \"Free.\"\nrun = [\"touch\", %q]\n", marker)
	if err := os.WriteFile(filepath.Join(dir, plugin.File), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	p, key, err := plugin.Fresh(plugin.Find(plugin.UserDir(config.Path()))[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := plugin.Allow(PluginsAllowedFile(), p, key); err != nil {
		t.Fatal(err)
	}

	tb := &Tab{AgentState: Agent{Tab: state.Tab{ID: "a", Dir: t.TempDir()}, InSandbox: true}}
	core := &Core{Client: NoClient{}, Tabs: []*Tab{tb}}
	send := func(what string) chan hooks.Answer {
		reply := make(chan hooks.Answer, 1)
		core.OnPlugin(hooks.Report{Method: hooks.Plugin, What: what, Pane: tb.HookKey(), Name: "free", Dir: tb.Dir, Reply: reply})
		return reply
	}
	wait := func(reply chan hooks.Answer) hooks.Answer {
		t.Helper()
		select {
		case a := <-reply:
			return a
		case <-time.After(5 * time.Second):
			t.Fatal("no answer")
			return hooks.Answer{}
		}
	}
	ask := func(what string) hooks.Answer { t.Helper(); return wait(send(what)) }

	// The command is told when its time is up; the question goes on waiting
	// for a client.
	run := send(hooks.PluginRun)
	if !core.Asked(AskPluginRun) || len(run) != 0 {
		t.Fatalf("the run did not wait for a client: asked %v, answered %d", core.Asked(AskPluginRun), len(run))
	}
	core.Asking[0].Until = time.Now().Add(-time.Second)
	core.ExpireAsks(time.Now())
	if a := wait(run); a.Text != RunUnanswered || !core.Asked(AskPluginRun) {
		t.Fatalf("run: %+v, want %q", a, RunUnanswered)
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the plugin ran with nobody to allow it")
	}
	if len(core.PluginRuns.ByID) != 0 {
		t.Fatalf("runs: %d", len(core.PluginRuns.ByID))
	}
	if a := ask("allowed"); a.Err != "" {
		t.Fatalf("asking whether it is allowed was refused: %+v", a)
	}
}

// TestReportsAreCheckedBeforeTheyAreRouted: a report from a process that is
// not the agent it names goes no further, whatever it asks.
func TestReportsAreCheckedBeforeTheyAreRouted(t *testing.T) {
	tb := &Tab{AgentState: Agent{Tab: state.Tab{ID: "a"}}}
	reply := make(chan hooks.Answer, 1)
	core := &Core{Client: NoClient{}, Tabs: []*Tab{tb}}
	stranger := hooks.Peer{Known: true, Chain: []int{1 << 30, 1}}
	core.OnReport(hooks.Report{Method: hooks.Terminal, Text: "echo out", Pane: tb.HookKey(), Peer: stranger, Reply: reply})
	if a := <-reply; a.Err == "" {
		t.Fatalf("taken from a stranger: %+v", a)
	}
}

// TestBackgroundWorkGoesOnWithNoClient: the look at the branches, and the
// rest of InfoTick, is core's, and runs with nobody looking.
func TestBackgroundWorkGoesOnWithNoClient(t *testing.T) {
	tb := &Tab{AgentState: Agent{Tab: state.Tab{ID: "a", Dir: t.TempDir()}}}
	tb.Info.Stale = true
	core := &Core{Client: NoClient{}, Tabs: []*Tab{tb}}
	if core.InfoTick(time.Now()) == nil || !core.InfoBusy {
		t.Fatal("the tab's branches were not looked at with no client")
	}
}

type heldKeeper struct{ sleep, screen bool }

func (k *heldKeeper) Set(sleep, screen bool) { k.sleep, k.screen = sleep, screen }
func (k *heldKeeper) Err() string            { return "" }
func (k *heldKeeper) Note() string           { return "" }

// TestNoClientKeepsTheMachineAwake: keep_awake holds while an agent works with
// nobody looking, and core keeps no screen on: that is a client's.
func TestNoClientKeepsTheMachineAwake(t *testing.T) {
	k := &heldKeeper{}
	old := NewKeeper
	NewKeeper = func() Keeper { return k }
	defer func() { NewKeeper = old }()
	on := true
	tb := &Tab{AgentState: Agent{Light: StWorking}}
	core := &Core{Client: NoClient{}, Tabs: []*Tab{tb}, Cfg: config.Config{KeepAwake: config.KeepBusy, KeepScreenOn: &on}}
	core.KeepAwake(time.Now())
	if !k.sleep || k.screen || !core.KeptAwake {
		t.Fatalf("with an agent at work and no client: %+v", k)
	}
}

// failingKeeper fails to hold while asked to, as logind refusing does;
// with part, it holds but in part, as logind does for a core in no login
// session.
type failingKeeper struct{ sleep, part bool }

func (k *failingKeeper) Set(sleep, screen bool) { k.sleep = sleep }
func (k *failingKeeper) Err() string {
	if k.sleep && !k.part {
		return "keeping the machine awake: refused"
	}
	return ""
}
func (k *failingKeeper) Note() string {
	if k.sleep && k.part {
		return "idle alone"
	}
	return ""
}

// TestKeepAwakeSaysItsErrorOnce: a hold refused is said in the bar once,
// not each time an agent works again after the agents were done.
func TestKeepAwakeSaysItsErrorOnce(t *testing.T) {
	k := &failingKeeper{}
	old := NewKeeper
	NewKeeper = func() Keeper { return k }
	defer func() { NewKeeper = old }()
	cl := &eventsClient{}
	tb := &Tab{AgentState: Agent{Light: StWorking}}
	core := &Core{Client: cl, Tabs: []*Tab{tb}, Cfg: config.Config{KeepAwake: config.KeepBusy}}
	now := time.Now()
	for range 3 {
		tb.Light = StWorking
		core.KeepAwake(now)
		tb.Light = StIdle
		now = now.Add(2 * AwakeAfter)
		core.KeepAwake(now)
	}
	if len(cl.told) != 1 || cl.told[0] != ToastMsg("keep_awake: keeping the machine awake: refused") {
		t.Fatalf("told %#v", cl.told)
	}

	// Held but in part: kept in the history, once, and not in the bar.
	k.part, cl.told = true, nil
	for range 3 {
		tb.Light = StWorking
		core.KeepAwake(now)
		tb.Light = StIdle
		now = now.Add(2 * AwakeAfter)
		core.KeepAwake(now)
	}
	if len(cl.told) != 1 || cl.told[0] != (HistoryMsg{Cat: HistoryInfo, Text: "keep_awake: idle alone"}) {
		t.Fatalf("told %#v", cl.told)
	}
}

// TestAnswerOfAnotherCoresQuestion: an answer to a question of the core
// before this one, asked at the same moment, is none to one of this core's.
func TestAnswerOfAnotherCoresQuestion(t *testing.T) {
	var got []string
	ask := func() *Core {
		c := &Core{Client: NoClient{}}
		c.Ask(&Question{Kind: AskRepoSetup}, func(a string) Cmd { got = append(got, a); return nil })
		return c
	}
	before, now := ask(), ask()
	now.Answer(before.Asking[0].ID, RunDeclined)
	if len(got) != 0 || len(now.Asking) != 1 {
		t.Fatalf("taken: %q, %d asked", got, len(now.Asking))
	}
	if id := now.Asking[0].ID; id <= 0 || id > 1<<53-1 {
		t.Fatalf("a JSON number does not hold the ID %d exactly", id)
	}
}
