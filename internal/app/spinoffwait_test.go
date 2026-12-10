package app

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/fleet"
	"github.com/nerdr-dev/nerdr/internal/hooks"
	"github.com/nerdr-dev/nerdr/internal/spinoff"
	"github.com/nerdr-dev/nerdr/internal/workspace"

	"github.com/charmbracelet/x/ansi"
)

// spinoffWaitSetup is m's tab, on a repository of its own, with a part
// sent without its prompt, and the dialog open for it.
func spinoffWaitSetup(t *testing.T) (*Model, *core.Tab, *spinoffDialog) {
	t.Helper()
	dir := testRepo(t)
	m := testModel(t)
	fakeAgent(m, agents.Claude)
	tb := m.Cur()
	tb.Worktrees = []workspace.Worktree{{Repo: dir, Path: dir, Branch: "main"}}
	m.dialog = &closeTab{t: tb}
	askCore(&m.home().Core, planOf(tb, "fix-a"))
	m.dialog = nil
	m.openSpinoff(tb)
	return m, tb, m.dialog.(*spinoffDialog)
}

// sendPrompt has tb's agent send the prompt of its part branch, and runs
// what core does with it as its loop would.
func sendPrompt(t *testing.T, m *Model, tb *core.Tab, branch string) {
	t.Helper()
	r := promptOf(tb, branch)
	reply := make(chan hooks.Answer, 1)
	r.Reply = reply
	runNow(m, m.home().Core.OnSpinoffPrompt(r))
	if a := <-reply; a.Err != "" {
		t.Fatal(a.Err)
	}
}

func tabNamed(m *Model, name string) *core.Tab {
	i := slices.IndexFunc(m.home().Core.Tabs, func(x *core.Tab) bool { return x.Name == name })
	if i < 0 {
		return nil
	}
	return m.home().Core.Tabs[i]
}

// Enter before the agent sent the part's prompt has core wait for it: the
// user goes to another tab, the dialog closing, and the tab is made all
// the same as the prompt comes, as they said.
func TestSpinoffWaitOutlivesTheDialog(t *testing.T) {
	m, tb, d := spinoffWaitSetup(t)
	d.key(m, keyMsg("2"))
	d.key(m, keyMsg("enter"))
	if w := tb.SpinoffWait; w == nil || w.Name != "fix-a2" || !d.isWaiting() {
		t.Fatalf("core does not wait: %+v", w)
	}
	m.dialog = nil // as a command closes it
	goTo(m, 1)
	if m.Cur() == tb || m.dialog != nil {
		t.Fatal("still in the tab")
	}
	sendPrompt(t, m, tb, "fix-a")
	nt := tabNamed(m, "fix-a2")
	if nt == nil || tb.SpinoffWait != nil || tb.Spinoff != nil {
		t.Fatalf("not made: wait %+v, parts %+v", tb.SpinoffWait, tb.Spinoff)
	}
	if len(nt.Messages) == 0 || !strings.Contains(nt.Messages[0].Text, "Do fix-a.") {
		t.Fatalf("the new agent is not given the prompt: %+v", nt.Messages)
	}
}

// Back in the tab, the dialog says it waits, with what the user chose
// rather than the agent's: the branch, the agent, the code written anew.
func TestSpinoffWaitShownAgain(t *testing.T) {
	m, tb, d := spinoffWaitSetup(t)
	fakeAgent(m, agents.Codex)
	tb.Spinoff.Next[0].Commits = []string{"0123456789abcdef"}
	d.reset(m)
	d.key(m, keyMsg("2"))
	d.key(m, keyMsg("tab")) // written anew
	for d.agents[d.agentIdx] != agents.Codex {
		d.key(m, keyMsg("down"))
	}
	d.key(m, keyMsg("enter"))
	m.dialog = nil
	m.openSpinoff(tb)
	d = m.dialog.(*spinoffDialog)
	if !d.isWaiting() || d.branch.Value() != "fix-a2" || d.agents[d.agentIdx] != agents.Codex || !d.rewrite {
		t.Fatalf("not as left: waiting %v, %q, %s, rewrite %v", d.isWaiting(), d.branch.Value(), d.agents[d.agentIdx], d.rewrite)
	}
	if v := ansi.Strip(d.view(m, 120, 50)); !strings.Contains(v, "Waiting for the prompt") {
		t.Fatalf("the dialog does not say it waits:\n%s", v)
	}
}

// Any key but enter in the dialog gives the wait up, there and in core,
// and esc does no more: the part stays, to be changed or skipped, and is
// not made when its prompt comes.
func TestSpinoffWaitStopped(t *testing.T) {
	m, tb, d := spinoffWaitSetup(t)
	d.key(m, keyMsg("enter"))
	d.key(m, keyMsg("esc"))
	if tb.SpinoffWait != nil || d.isWaiting() || tb.Spinoff == nil || m.dialog == nil {
		t.Fatalf("esc: wait %+v, parts %+v", tb.SpinoffWait, tb.Spinoff)
	}
	sendPrompt(t, m, tb, "fix-a")
	if tabNamed(m, "fix-a") != nil || tb.SpinoffBusy != "" {
		t.Fatal("made with the wait given up")
	}
	// Skipped while it waits, it is gone through, and the wait with it.
	m2, tb2, d2 := spinoffWaitSetup(t)
	d2.key(m2, keyMsg("enter"))
	m2.spinoffSkip(tb2, false)
	if tb2.Spinoff != nil || tb2.SpinoffWait != nil {
		t.Fatalf("skip: wait %+v, parts %+v", tb2.SpinoffWait, tb2.Spinoff)
	}
}

// TestFleetSpinoffWaitOnAnotherMachine: a part to be made on another
// machine is made by this client, which keeps the dialog waiting for the
// prompt when it closes, and makes the tab there as it comes.
func TestFleetSpinoffWaitOnAnotherMachine(t *testing.T) {
	m, here, box, _, told := twoMachines(t)
	_, _ = spinoffRemoteSetup(t, m, told, here, box)
	// The part's prompt is still to come, from the tab's agent.
	here.Mu.Lock()
	pt := &here.Tabs[0].Spinoff.Next[0]
	pt.Prompt, pt.Commits, pt.From = "", nil, here.Tabs[0].ID
	here.Mu.Unlock()
	locked(m, func() {
		m.do(core.RenameTab{T: core.TabRef{Tab: "1"}, Name: "login2"})
	})
	pumpUntil(t, m, told, "the part with no prompt", func() bool {
		var ok bool
		locked(m, func() { ok = m.fleet.Tabs()[0].Spinoff.Next[0].Prompt == "" })
		return ok
	})
	locked(m, func() {
		m.dialog = nil
		m.openSpinoff(m.Cur())
	})
	pressOn(m, "ctrl+t")
	pump(t, m, told, "box's repository", func(v string) bool {
		return strings.Contains(v, "Machine: box") && strings.Contains(v, filepath.Join("box", "proj"))
	})
	pressOn(m, "enter")
	pump(t, m, told, "the wait", func(v string) bool { return strings.Contains(v, "Waiting for the prompt") })
	pressOn(m, "ctrl+q")
	pressOn(m, "esc") // closes the dialog
	locked(m, func() {
		if m.dialog != nil || len(m.spinoffParked) != 1 {
			t.Fatalf("dialog %T, parked %d", m.dialog, len(m.spinoffParked))
		}
	})
	here.Mu.Lock()
	reply := make(chan hooks.Answer, 1)
	tb := here.Tabs[0]
	here.OnSpinoffPrompt(hooks.Report{Method: hooks.SpinoffPrompt, Pane: tb.HookKey(), Part: tb.Spinoff.Next[0].ID,
		Text: "Do part A.", Reply: reply})
	here.FlushClient() // as the loop does after an event
	here.Mu.Unlock()
	select {
	case a := <-reply:
		if a.Err != "" {
			t.Fatal(a.Err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no answer")
	}
	pumpUntil(t, m, told, "the tab on box", func() bool {
		dir, _, _ := boxTabNamed(box, "part-a")
		return dir != ""
	})
	if _, first, _ := boxTabNamed(box, "part-a"); !strings.Contains(first, "Do part A.") {
		t.Errorf("box's agent was told:\n%s", first)
	}
	pumpUntil(t, m, told, "the part gone through", func() bool {
		here.Mu.Lock()
		defer here.Mu.Unlock()
		return here.Tabs[0].Spinoff == nil
	})
	locked(m, func() {
		if len(m.spinoffParked) != 0 {
			t.Error("still parked")
		}
	})
}

// A wait given up is the one stopped, not another set since for the same
// part, by another client: that one is neither hidden nor given up.
func TestSpinoffUnwaitIsOfItsWait(t *testing.T) {
	m, tb, d := spinoffWaitSetup(t)
	d.key(m, keyMsg("enter"))
	old := tb.SpinoffWait.WaitID
	other := *tb.SpinoffWait
	other.Wait, other.WaitID = true, ""
	d.key(m, keyMsg("2"))    // stopped here
	other.Do(&m.home().Core) // and set again by another client
	if tb.SpinoffWait == nil || tb.SpinoffWait.WaitID == old {
		t.Fatalf("the other wait: %+v", tb.SpinoffWait)
	}
	core.SpinoffUnwait{T: m.fleet.Ref(tb), Part: tb.Spinoff.Next[0].ID, WaitID: old}.Do(&m.home().Core)
	if tb.SpinoffWait == nil || !d.isWaiting() {
		t.Fatal("the other wait was given up, or is hidden")
	}
}

// Parts waiting to be made on another machine, in two tabs, are each
// kept; one whose machine has gone is not brought back as it was, with
// that machine's repositories, but asked about anew, saying why.
func TestSpinoffParkedByTab(t *testing.T) {
	m := testModel(t)
	far := &fleet.Machine{Name: "far"}
	var ds []*spinoffDialog
	for _, tb := range m.home().Core.Tabs[:2] {
		tb.Spinoff = &spinoff.Pending{Next: []spinoff.Part{{ID: "p" + tb.ID, Branch: "fix-" + tb.ID, Summary: "S."}}}
		m.dialog = nil
		m.openSpinoff(tb)
		d := m.dialog.(*spinoffDialog)
		d.waiting, d.waitOn, d.waitPart = true, far, tb.Spinoff.Next[0].ID
		m.park(d)
		ds = append(ds, d)
	}
	m.dialog = nil
	for i, d := range ds {
		if m.parkedFor(d.t) != d {
			t.Fatalf("tab %d's dialog not kept", i)
		}
	}
	m.openSpinoff(ds[0].t)
	d := m.dialog.(*spinoffDialog)
	if d == ds[0] || !strings.Contains(d.err, "far cannot be reached") || d.isWaiting() || m.parkedFor(ds[0].t) != nil {
		t.Fatalf("brought back for a machine gone: %q", d.err)
	}
	if m.parkedFor(ds[1].t) != ds[1] {
		t.Fatal("the other tab's lost")
	}
	ds[1].t.Spinoff.Next[0].Prompt = "Do."
	m.dialog = nil
	m.spinoffPrompted(ds[1].t)
	if m.parkedFor(ds[1].t) != nil {
		t.Fatal("the prompt did not come to it")
	}
}

// farWait has tab tb of m's wait for its part's prompt to make the tab on
// machine far, the dialog then closed: as the user leaves the tab.
func farWait(t *testing.T, m *Model, tb *core.Tab, far *fleet.Machine) *spinoffDialog {
	t.Helper()
	fakeAgent(m, agents.Claude)
	tb.Spinoff = &spinoff.Pending{Next: []spinoff.Part{{ID: "p" + tb.ID, Branch: "fix-" + tb.ID, Summary: "S.", From: tb.ID}}}
	m.dialog = nil
	m.openSpinoff(tb)
	d := m.dialog.(*spinoffDialog)
	d.on = far
	d.found = &core.SpinoffFoundMsg{Repos: []core.MoveTarget{{Path: "/far/" + tb.ID}}}
	d.resetTarget(m)
	d.agents = []agents.Kind{agents.Claude} // as far has
	d.key(m, keyMsg("enter"))
	if !d.waiting || m.parkedFor(tb) != d {
		t.Fatalf("not waiting: %q", d.err)
	}
	m.dialog = nil
	return d
}

// Back in the tab and out of it again before the prompt comes, the part
// still waits to be made there.
func TestSpinoffParkedTwice(t *testing.T) {
	m := testModel(t)
	far := &fleet.Machine{Name: "far"}
	m.fleet.Add(far)
	tb := m.home().Core.Tabs[0]
	d := farWait(t, m, tb, far)
	m.openSpinoff(tb)
	if m.dialog != d || m.parkedFor(tb) != d {
		t.Fatal("not brought back, or not kept")
	}
	m.dialog = nil
	tb.Spinoff.Next[0].Prompt = "Do."
	m.spinoffPrompted(tb)
	if m.spinoffRun == nil || m.spinoffRun.ref != m.fleet.Ref(tb) {
		t.Fatalf("not made: %q", d.err)
	}
}

// Two parts waiting to be made on another machine whose prompts both come
// while the first is made: the second is made after it, not dropped.
func TestSpinoffParkedQueue(t *testing.T) {
	spinoffHoldWait = 0
	t.Cleanup(func() { spinoffHoldWait = 10 * time.Second })
	m := testModel(t)
	far := &fleet.Machine{Name: "far"}
	m.fleet.Add(far)
	a, b := m.home().Core.Tabs[0], m.home().Core.Tabs[1]
	farWait(t, m, a, far)
	db := farWait(t, m, b, far)
	a.Spinoff.Next[0].Prompt, b.Spinoff.Next[0].Prompt = "Do a.", "Do b."
	m.spinoffPrompted(a)
	first := m.spinoffRun
	if first == nil || first.ref != m.fleet.Ref(a) {
		t.Fatal("the first is not made")
	}
	m.spinoffPrompted(b)
	if m.spinoffRun != first || m.parkedFor(b) != db || !db.waiting {
		t.Fatalf("the second is dropped: %q", db.err)
	}
	m.spinoffRunFail("over")
	if m.spinoffRun == nil || m.spinoffRun.ref != m.fleet.Ref(b) {
		t.Fatal("the second is not made after the first")
	}
}

// While a part waits behind another being made elsewhere, enter does not
// make it give up its place, and the other's end does not pick its
// repositories anew: it is made as the user ticked them.
func TestSpinoffQueuedKeepsWhatWasSaid(t *testing.T) {
	spinoffHoldWait = 0
	t.Cleanup(func() { spinoffHoldWait = 10 * time.Second })
	m := testModel(t)
	far := &fleet.Machine{Name: "far"}
	m.fleet.Add(far)
	a, b := m.home().Core.Tabs[0], m.home().Core.Tabs[1]
	farWait(t, m, a, far)
	db := farWait(t, m, b, far)
	db.repos[0].Path = "/far/ticked" // as the user left it
	a.Spinoff.Next[0].Prompt, b.Spinoff.Next[0].Prompt = "Do a.", "Do b."
	m.spinoffPrompted(a)
	first := m.spinoffRun
	m.openSpinoff(b)
	if m.dialog != db {
		t.Fatal("not brought back")
	}
	m.spinoffPrompted(b)
	db.key(m, keyMsg("enter"))
	if m.spinoffRun != first || !db.waiting || m.parkedFor(b) != db {
		t.Fatalf("enter gave its place up: %q", db.err)
	}
	if cmd := m.spinoffFindAgain(); cmd != nil || db.repos[0].Path != "/far/ticked" {
		t.Fatal("asked again where the repositories are")
	}
	m.spinoffRunFail("over")
	if r := m.spinoffRun; r == nil || r.ref != m.fleet.Ref(b) || r.land.Repos[0].Path != "/far/ticked" {
		t.Fatalf("not made as ticked: %+v", r)
	}
}

// A part waiting in the dialog shown that cannot be made as its prompt
// comes, the tab limit reached there meanwhile, waits no more: it is
// neither tried again by itself nor deaf to enter.
func TestSpinoffWaitFailsOnce(t *testing.T) {
	m := testModel(t)
	far := &fleet.Machine{Name: "far"}
	m.fleet.Add(far)
	tb := m.home().Core.Tabs[0]
	d := farWait(t, m, tb, far)
	m.openSpinoff(tb)
	one := 1
	far.Core.Cfg.MaxTabs = &one
	far.Core.Tabs = []*core.Tab{{}}
	tb.Spinoff.Next[0].Prompt = "Do."
	m.spinoffPrompted(tb)
	if d.waiting || m.parkedFor(tb) != nil || !strings.Contains(d.err, "tab limit") {
		t.Fatalf("still waits: %v, %q", d.waiting, d.err)
	}
}

// The machine of a part waiting in the dialog shown goes away: the dialog
// waits no more, for enter to say where now.
func TestSpinoffWaitMachineGoneShown(t *testing.T) {
	m := testModel(t)
	far := &fleet.Machine{Name: "far"}
	m.fleet.Add(far)
	tb := m.home().Core.Tabs[0]
	d := farWait(t, m, tb, far)
	m.openSpinoff(tb)
	m.spinoffMachineGone(far)
	if d.waiting || m.parkedFor(tb) != nil || d.isWaiting() {
		t.Fatalf("still waits: %q", d.err)
	}
}
