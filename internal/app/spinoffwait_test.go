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

// makeLater has c run its work that core handles, and returns what makes
// the tabs, not run yet: as while git is at it.
func makeLater(c *core.Core, t *core.Tab, name string) core.Cmd {
	pt := t.Spinoff.Next[0]
	r := c.Ref(t)
	w := t.Worktrees[0]
	return core.SpinoffCreate{T: r, Part: pt, Kind: agents.Claude, Name: name, Behind: true,
		Repos: []workspace.Repo{{Name: filepath.Base(w.Repo), Path: w.Repo}}}.Do(c)
}

// Enter makes the part's tab at once, its prompt still to come, and asks
// about the next part: each with the agent picked for it. The prompts go
// to their own tabs as they come, in whatever order.
func TestSpinoffMadeBeforeItsPrompt(t *testing.T) {
	m, tb, d := spinoffWaitSetup(t)
	fakeAgent(m, agents.Codex)
	c := &m.home().Core
	askCore(c, planOf(tb, "fix-b"))
	d.reset(m)
	ids := map[string]string{}
	for _, pt := range tb.Spinoff.Next {
		ids[pt.Branch] = pt.ID
	}
	first := makeLater(c, tb, "fix-a")
	if m.dialog != d || d.part().Branch != "fix-b" || d.branch.Value() != "fix-b" || d.busy(m) != "" {
		t.Fatalf("the next part is not asked about: %+v", tb.Spinoff)
	}
	if v := ansi.Strip(d.view(m, 120, 50)); !strings.Contains(v, "New tab 2 of 2") || !strings.Contains(v, "Being made meanwhile: fix-a") {
		t.Fatalf("the dialog:\n%s", v)
	}
	for d.agents[d.agentIdx] != agents.Codex {
		d.key(m, keyMsg("down"))
	}
	q, err := d.choice().Create(tb, c.Ref(tb), d.part(), d.agents[d.agentIdx], "fix-b2", false)
	if err != nil {
		t.Fatal(err)
	}
	q.Behind = true
	second := q.Do(c)
	if m.dialog != nil || tb.Spinoff.Asks() {
		t.Fatal("nothing is left to ask about, and the dialog stays")
	}
	if m.openSpinoff(tb); m.dialog != nil {
		t.Fatal("opened with nothing to ask about")
	}
	runNow(m, second)
	runNow(m, first)
	a, b := tabNamed(m, "fix-a"), tabNamed(m, "fix-b2")
	if a == nil || b == nil || tb.Spinoff != nil || a.Agent != agents.Claude || b.Agent != agents.Codex {
		t.Fatalf("not made: %v %v, parts %+v", a, b, tb.Spinoff)
	}
	if len(a.Messages) != 0 || a.SpinoffAwaits == nil || a.Goal != "fix-a." {
		t.Fatalf("a: %+v, awaits %+v", a.Messages, a.SpinoffAwaits)
	}
	for _, br := range []string{"fix-b", "fix-a"} {
		r := promptOf(tb, br)
		r.Part = ids[br]
		if ans := askCore(c, r); ans.Err != "" {
			t.Fatal(ans.Err)
		}
	}
	for br, x := range map[string]*core.Tab{"fix-a": a, "fix-b": b} {
		if len(x.Messages) != 1 || !x.Messages[0].Auto || !strings.Contains(x.Messages[0].Text, "Do "+br+".") ||
			!strings.Contains(x.Messages[0].Text, "split off from the tab") || x.SpinoffAwaits != nil {
			t.Fatalf("%s was given %+v", br, x.Messages)
		}
	}
	// Once only.
	r := promptOf(tb, "fix-a")
	r.Part = ids["fix-a"]
	if ans := askCore(c, r); ans.Err == "" || len(a.Messages) != 1 {
		t.Fatalf("taken twice: %+v", ans)
	}
}

// A prompt that comes while the tab is being made starts its agent.
func TestSpinoffPromptWhileMade(t *testing.T) {
	m, tb, _ := spinoffWaitSetup(t)
	make := makeLater(&m.home().Core, tb, "fix-a")
	sendPrompt(t, m, tb, "fix-a")
	runNow(m, make)
	nt := tabNamed(m, "fix-a")
	if nt == nil || nt.SpinoffAwaits != nil || len(nt.Messages) != 1 || !strings.Contains(nt.Messages[0].Text, "Do fix-a.") {
		t.Fatalf("made as %+v", nt)
	}
	// Asking something as it starts, whether it trusts the folder, say, it
	// has not begun on the prompt still to go in.
	nt.Light, nt.Begun = core.StBlocked, true
	tb.Messages = nil
	c := &m.home().Core
	c.ReportWhenBegun(tb, time.Now())
	if len(tb.Messages) != 0 || len(tb.SpinoffReport) != 1 {
		t.Fatalf("told it has begun: %+v", tb.Messages)
	}
	nt.Messages = nil // gone in, and taken up
	c.ReportWhenBegun(tb, time.Now())
	if len(tb.Messages) != 1 || !strings.Contains(tb.Messages[0].Text, "has started on it") {
		t.Fatalf("not told: %+v", tb.Messages)
	}
}

// A tab that cannot be made behind the dialog leaves the part the user is
// at as it is, what they typed too, and is asked about again after it,
// saying why, with the name tried.
func TestSpinoffFailedBehindComesBack(t *testing.T) {
	m, tb, d := spinoffWaitSetup(t)
	c := &m.home().Core
	askCore(c, planOf(tb, "fix-b"))
	mk := makeLater(c, tb, "main") // taken
	d.key(m, keyMsg("2"))
	runNow(m, mk)
	if d.part().Branch != "fix-b" || d.branch.Value() != "fix-b2" || d.err != "" {
		t.Fatalf("the part asked about changed: %q, %q, %q", d.part().Branch, d.branch.Value(), d.err)
	}
	d.key(m, keyMsg("ctrl+x"))
	if d.part().Branch != "fix-a" || d.branch.Value() != "main" || !strings.Contains(d.err, "branch main") {
		t.Fatalf("not asked about again: %q, %q, %q", d.part().Branch, d.branch.Value(), d.err)
	}
	// The last one failing, the dialog closed by then, opens it again.
	mk = makeLater(c, tb, "main")
	if m.dialog != nil {
		t.Fatal("still asking")
	}
	runNow(m, mk)
	d, ok := m.dialog.(*spinoffDialog)
	if !ok || d.part().Branch != "fix-a" || !strings.Contains(d.err, "branch main") {
		t.Fatalf("not opened again: %+v", tb.Spinoff)
	}
}

// Esc skips the parts not asked about yet, and not those being made.
func TestSpinoffEscLeavesThoseBeingMade(t *testing.T) {
	m, tb, d := spinoffWaitSetup(t)
	c := &m.home().Core
	askCore(c, planOf(tb, "fix-b", "fix-c"))
	mk := makeLater(c, tb, "fix-a")
	d.key(m, keyMsg("esc"))
	if m.dialog != nil || len(tb.Spinoff.Next) != 1 || tb.Spinoff.Next[0].Branch != "fix-a" {
		t.Fatalf("after esc: %+v", tb.Spinoff)
	}
	runNow(m, mk)
	if tabNamed(m, "fix-a") == nil || tb.Spinoff != nil {
		t.Fatal("the one being made was not")
	}
}

// The agent that split its work is told of a prompt it has not sent once
// its turn is over, not while it may be writing it.
func TestSpinoffReportOfAPromptNotSent(t *testing.T) {
	m, tb, _ := spinoffWaitSetup(t)
	c := &m.home().Core
	id := tb.Spinoff.Next[0].ID
	mk := makeLater(c, tb, "fix-a")
	runNow(m, mk)
	tb.Messages, tb.Light = nil, core.StWorking
	now := time.Now()
	c.ReportWhenBegun(tb, now)
	c.ReportWhenBegun(tb, now.Add(2*core.SpinoffStartWait))
	if len(tb.Messages) != 0 {
		t.Fatalf("told while it writes: %+v", tb.Messages)
	}
	tb.Light = core.StExited
	c.ReportWhenBegun(tb, now.Add(2*core.SpinoffStartWait))
	if len(tb.Messages) != 1 || !strings.Contains(tb.Messages[0].Text, "nerdr spinoff --prompt "+id) {
		t.Fatalf("not told: %+v", tb.Messages)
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
	if d == ds[0] || !strings.Contains(d.err, "far cannot be reached") || d.waiting || m.parkedFor(ds[0].t) != nil {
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
	if d.waiting || m.parkedFor(tb) != nil {
		t.Fatalf("still waits: %q", d.err)
	}
}
