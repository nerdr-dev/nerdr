package app

import (
	"bytes"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/fleet"
	"github.com/nerdr-dev/nerdr/internal/gitsafe"
	"github.com/nerdr-dev/nerdr/internal/move"
	"github.com/nerdr-dev/nerdr/internal/state"
	"github.com/nerdr-dev/nerdr/internal/workspace"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func moveGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// moveSetup gives this machine's tab of twoMachines a worktree on branch
// feat of a clone of origin, with work not committed in it, a note and a
// message waiting; and box a clone of the same origin, and codex as an
// agent that only echoes. It gives the worktree.
func moveSetup(t *testing.T, m *Model, told chan any, here, box *core.Core, sandboxedHere bool) (wt, boxRepo string) {
	t.Helper()
	for k, v := range map[string]string{"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@t", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@t"} {
		t.Setenv(k, v)
	}
	// Not t.TempDir: the cores, stopped only after this is cleaned up,
	// can still have git write to the repositories in it for a moment,
	// and its one RemoveAll then fails on a folder not yet empty.
	root, err := os.MkdirTemp("", "nmove")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			if err := os.RemoveAll(root); err == nil || time.Now().After(deadline) {
				return
			}
		}
	})
	seed := filepath.Join(root, "seed")
	moveGit(t, root, "init", "-q", "-b", "main", seed)
	for _, f := range []string{"a.txt", "b.txt", "gone.txt"} {
		os.WriteFile(filepath.Join(seed, f), []byte(f+"\n"), 0o644)
	}
	os.WriteFile(filepath.Join(seed, ".gitignore"), []byte(".env\n"), 0o644)
	moveGit(t, seed, "add", "-A")
	moveGit(t, seed, "commit", "-q", "-m", "first")
	origin := filepath.Join(root, "origin.git")
	moveGit(t, root, "clone", "-q", "--bare", seed, origin)
	src := filepath.Join(root, "here", "proj")
	boxRepo = filepath.Join(root, "box", "proj")
	moveGit(t, root, "clone", "-q", origin, src)
	moveGit(t, root, "clone", "-q", origin, boxRepo)
	wt = filepath.Join(root, "here", "wt", "feat-proj")
	moveGit(t, src, "worktree", "add", "-q", "-b", "feat", wt)
	gitsafe.Trust(src, wt)
	os.WriteFile(filepath.Join(wt, "a.txt"), []byte("committed\n"), 0o644)
	moveGit(t, wt, "commit", "-q", "-am", "work")
	os.WriteFile(filepath.Join(wt, "b.txt"), []byte("staged\n"), 0o644)
	moveGit(t, wt, "add", "b.txt")
	os.Remove(filepath.Join(wt, "gone.txt"))
	os.WriteFile(filepath.Join(wt, "new.txt"), []byte("new\n"), 0o644)
	os.WriteFile(filepath.Join(wt, ".env"), []byte("SECRET=1\n"), 0o644)

	echo := agents.Spec{Command: []string{"sh", "-c", `stty -echo; echo moved-agent-ready; while read l; do echo "moved got $l"; done`}}
	here.Mu.Lock()
	tb := here.Tabs[0]
	tb.Dir = wt
	tb.Worktrees = []workspace.Worktree{{Repo: src, Path: wt, Branch: "feat", Origin: origin}}
	tb.Note = "remember the migration"
	tb.Messages = []state.Message{{Text: "then write the docs"}}
	// An agent that only echoes here too: one started again after a move
	// given up must not be a real codex, nor fail for want of one.
	hereSpec := echo
	hereSpec.Sandboxed = sandboxedHere
	here.Cfg.Agents = map[agents.Kind]agents.Spec{agents.Codex: hereSpec}
	here.Mu.Unlock()
	box.Mu.Lock()
	box.Scan.Repos = []workspace.Repo{{Name: "proj", Path: boxRepo}}
	box.Scan.NewRepoDir = filepath.Join(root, "box")
	box.WtRoot = filepath.Join(root, "box", "wt")
	box.Agents, box.AgentsAt = []agents.Kind{agents.Codex}, time.Now()
	box.Cfg.Agents = map[agents.Kind]agents.Spec{agents.Codex: echo}
	box.Mu.Unlock()
	// The copies hear of it with the next change each core sends.
	locked(m, func() {
		m.do(core.RenameTab{T: core.TabRef{Tab: "1"}, Name: "login"})
		m.do(core.RenameTab{T: core.TabRef{Core: "box", Tab: "1"}, Name: "deploy"})
	})
	pumpUntil(t, m, told, "the copies", func() bool {
		var ok bool
		locked(m, func() {
			tabs := m.fleet.Tabs()
			ok = len(tabs) == 2 && tabs[0].Dir == wt && len(m.fleet.Named("box").Core.Available()) == 1
		})
		return ok
	})
	return wt, boxRepo
}

// pumpUntil has m take what the cores tell until ok.
func pumpUntil(t *testing.T, m *Model, told chan any, what string, ok func() bool) {
	t.Helper()
	pump(t, m, told, what, func(string) bool { return ok() })
}

func pressKey(m *Model, k string) {
	var msg tea.KeyPressMsg
	switch k {
	case "enter":
		msg = tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		msg = tea.KeyPressMsg{Code: tea.KeyEscape}
	default:
		msg = tea.KeyPressMsg{Code: []rune(k)[0], Text: k}
	}
	_, cmd := m.Update(msg)
	if cmd != nil {
		if msg := cmd(); msg != nil {
			m.Update(msg)
		}
	}
}

// TestFleetMoveTab moves this machine's tab to box: the dialog says what
// goes and what stays, box gets the branch with its changes as they were,
// the note, the queue and the handoff, and this machine's tab closes only
// then, its worktree left as it was.
func TestFleetMoveTab(t *testing.T) {
	m, here, box, _, told := twoMachines(t)
	wt, _ := moveSetup(t, m, told, here, box, false)
	// Large enough to go in three chunks, and nothing git can squeeze.
	big := make([]byte, 5<<19)
	rand.Read(big)
	os.WriteFile(filepath.Join(wt, "big.bin"), big, 0o644)
	status := moveGit(t, wt, "status", "--porcelain")

	goTo(m, 0)
	locked(m, func() { m.openMove() })
	pump(t, m, told, "what goes", func(v string) bool {
		return strings.Contains(v, "What goes") && strings.Contains(v, " feat") && strings.Contains(v, "new.txt") && strings.Contains(v, ".env  (git ignores them)")
	})
	// No handoff: the echoing agent writes none.
	pressKey(m, "h")
	pressKey(m, "enter")
	pump(t, m, told, "the tab on box", func(v string) bool {
		return strings.Contains(v, "login is on box") && strings.Contains(v, "leave them there")
	})
	here.Mu.Lock()
	stillHere := len(here.Tabs)
	here.Mu.Unlock()
	if stillHere != 1 {
		t.Fatal("this machine closed its tab before being told to")
	}
	locked(m, func() {
		if m.moving.size <= 2*move.Chunk {
			t.Errorf("the pack was %d bytes: not three chunks", m.moving.size)
		}
	})
	pressKey(m, "1")
	pump(t, m, told, "closed here", func(string) bool {
		here.Mu.Lock()
		defer here.Mu.Unlock()
		return len(here.Tabs) == 0
	})

	box.Mu.Lock()
	var moved *core.Tab
	for _, tb := range box.Tabs {
		if tb.Name == "login" {
			moved = tb
		}
	}
	var dir, note string
	var msgs []state.Message
	if moved != nil {
		dir, note, msgs = moved.Dir, moved.Note, moved.Messages
	}
	box.Mu.Unlock()
	if moved == nil {
		t.Fatal("no tab login on box")
	}
	if note != "remember the migration" {
		t.Errorf("note %q", note)
	}
	var texts []string
	for _, msg := range msgs {
		texts = append(texts, msg.Text)
	}
	all := strings.Join(texts, "\n")
	if !strings.Contains(all, "moved this tab here from another machine (this machine)") || !strings.Contains(all, "then write the docs") {
		t.Errorf("messages on box:\n%s", all)
	}
	if got := moveGit(t, dir, "status", "--porcelain"); got != status {
		t.Errorf("box's status:\n%s\nthis machine's:\n%s", got, status)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "big.bin")); !bytes.Equal(b, big) {
		t.Error("big.bin did not arrive whole")
	}
	if _, err := os.Stat(filepath.Join(dir, ".env")); err == nil {
		t.Error(".env moved")
	}
	// This machine's worktree is as it was.
	if got := moveGit(t, wt, "status", "--porcelain"); got != status {
		t.Errorf("this machine's status changed:\n%s", got)
	}
}

// TestFleetMoveKeepsTheTab: once box has the tab, this machine's can be
// kept too: its agent is started again, and the two are tabs of the one
// repository, which is this machine's as well, box's tab under box's name.
func TestFleetMoveKeepsTheTab(t *testing.T) {
	m, here, box, _, told := twoMachines(t)
	moveSetup(t, m, told, here, box, false)
	goTo(m, 0)
	locked(m, func() { m.openMove() })
	pump(t, m, told, "what goes", func(v string) bool { return strings.Contains(v, "What goes") })
	pressKey(m, "h")
	pressKey(m, "enter")
	pump(t, m, told, "the tab on box", func(v string) bool {
		return strings.Contains(v, "login is on box") && strings.Contains(v, "keep the tab there too")
	})
	pressKey(m, "4")
	pumpUntil(t, m, told, "carrying on here", func() bool {
		here.Mu.Lock()
		defer here.Mu.Unlock()
		return len(here.Tabs) == 1 && here.Tabs[0].Moving == nil && here.Tabs[0].Light != core.StExited
	})
	box.Mu.Lock()
	onBox := 0
	for _, tb := range box.Tabs {
		if tb.Name == "login" {
			onBox++
		}
	}
	box.Mu.Unlock()
	if onBox != 1 {
		t.Fatalf("%d tabs login on box", onBox)
	}
	pumpUntil(t, m, told, "both in proj", func() bool {
		var ok bool
		locked(m, func() { ok = len(m.fleet.GroupTabs("proj")) == 2 })
		return ok
	})
	locked(m, func() {
		if m.moving != nil || m.dialog != nil {
			t.Errorf("the move is not over: dialog %T", m.dialog)
		}
		idx := m.fleet.GroupTabs("proj")
		mine, boxs := m.fleet.Tabs()[idx[0]], m.fleet.Tabs()[idx[1]]
		if m.machineBadge("proj") != "" || m.tabBadge(mine) != "" || !strings.Contains(m.tabBadge(boxs), " box ") {
			t.Errorf("badges: proj %q, this machine's tab %q, box's %q", m.machineBadge("proj"), m.tabBadge(mine), m.tabBadge(boxs))
		}
		if !strings.Contains(m.machineBadge("ops"), " box ") {
			t.Errorf("ops, with tabs on box alone, is not under its name: %q", m.machineBadge("ops"))
		}
	})
}

// TestFleetMoveRefusedLeavesTheTab: a move box cannot take (a branch of
// its own of the name) is refused before anything stops, and the tab
// carries on here.
func TestFleetMoveRefusedLeavesTheTab(t *testing.T) {
	m, here, box, _, told := twoMachines(t)
	_, boxRepo := moveSetup(t, m, told, here, box, false)
	moveGit(t, boxRepo, "branch", "feat")
	os.WriteFile(filepath.Join(boxRepo, "z.txt"), []byte("z\n"), 0o644)
	moveGit(t, boxRepo, "checkout", "-q", "feat")
	moveGit(t, boxRepo, "add", "z.txt")
	moveGit(t, boxRepo, "commit", "-q", "-m", "box's own")
	moveGit(t, boxRepo, "checkout", "-q", "main")

	goTo(m, 0)
	locked(m, func() { m.openMove() })
	pump(t, m, told, "refused", func(v string) bool {
		return strings.Contains(v, "login was not moved") && strings.Contains(v, "commits this one has not")
	})
	here.Mu.Lock()
	tb := here.Tabs[0]
	running, moving := tb.Pane != nil, tb.Moving
	here.Mu.Unlock()
	if !running || moving != nil {
		t.Errorf("the tab here: running %v, moving %+v", running, moving)
	}
}

// TestFleetMoveFailsLate: box fails to land the tab after the agent here
// was stopped; the tab carries on here with its agent started again.
func TestFleetMoveFailsLate(t *testing.T) {
	m, here, box, _, told := twoMachines(t)
	moveSetup(t, m, told, here, box, false)
	goTo(m, 0)
	locked(m, func() { m.openMove() })
	pump(t, m, told, "what goes", func(v string) bool { return strings.Contains(v, "What goes") })
	// The folder for the worktree is taken meanwhile.
	var dir string
	locked(m, func() { dir = m.moving.check.Dir })
	os.MkdirAll(dir, 0o755)
	pressKey(m, "h")
	pressKey(m, "enter")
	pump(t, m, told, "refused", func(v string) bool {
		return strings.Contains(v, "login was not moved")
	})
	pumpUntil(t, m, told, "the agent here again", func() bool {
		here.Mu.Lock()
		defer here.Mu.Unlock()
		return len(here.Tabs) == 1 && here.Tabs[0].Moving == nil && here.Tabs[0].Light != core.StExited
	})
	box.Mu.Lock()
	n := len(box.Tabs)
	box.Mu.Unlock()
	if n != 1 {
		t.Errorf("%d tabs on box", n)
	}
}

// TestFleetMoveAsksForAWeakerSandbox: a tab whose agent is sandboxed here
// moves to box, whose agent is not, only once the user says yes to that
// as well; and box's core refuses it without that yes.
func TestFleetMoveAsksForAWeakerSandbox(t *testing.T) {
	m, here, box, _, told := twoMachines(t)
	moveSetup(t, m, told, here, box, true)
	goTo(m, 0)
	locked(m, func() { m.openMove() })
	pump(t, m, told, "the warning", func(v string) bool {
		return strings.Contains(v, "Not in a sandbox there")
	})
	pressKey(m, "h")
	pressKey(m, "enter")
	pump(t, m, told, "asked again", func(v string) bool {
		return strings.Contains(v, "runs without a sandbox. Move anyway?")
	})
	pressKey(m, "n")
	locked(m, func() {
		if m.moving.stage != moveAsking || m.moving.started {
			t.Errorf("no: stage %v, started %v", m.moving.stage, m.moving.started)
		}
	})
	pressKey(m, "enter")
	pressKey(m, "y")
	pump(t, m, told, "moved", func(v string) bool { return strings.Contains(v, "login is on box") })
}

// TestFleetMoveSandboxDroppedAfterTheYes: box's agent was sandboxed when
// the user said yes, and is not by the time the tab lands: box refuses
// it, and the tab carries on here.
func TestFleetMoveSandboxDroppedAfterTheYes(t *testing.T) {
	m, here, box, _, told := twoMachines(t)
	moveSetup(t, m, told, here, box, true)
	box.Mu.Lock()
	s := box.Cfg.Agents[agents.Codex]
	s.Sandboxed = true
	box.Cfg.Agents[agents.Codex] = s
	box.Mu.Unlock()
	locked(m, func() { m.do(core.RenameTab{T: core.TabRef{Core: "box", Tab: "1"}, Name: "deploy"}) })
	pumpUntil(t, m, told, "box sandboxed", func() bool {
		var ok bool
		locked(m, func() { ok = m.fleet.Named("box").Core.SandboxedKind(agents.Codex) })
		return ok
	})
	goTo(m, 0)
	locked(m, func() { m.openMove() })
	v := pump(t, m, told, "what goes", func(v string) bool { return strings.Contains(v, "What goes") })
	if strings.Contains(v, "Not in a sandbox there") {
		t.Fatal("warned though box is sandboxed")
	}
	pressKey(m, "h")
	pressKey(m, "enter")
	box.Mu.Lock()
	s.Sandboxed = false
	box.Cfg.Agents[agents.Codex] = s
	box.Mu.Unlock()
	pump(t, m, told, "refused", func(v string) bool {
		return strings.Contains(v, "login was not moved") && strings.Contains(v, "sandbox")
	})
	pumpUntil(t, m, told, "the tab here again", func() bool {
		here.Mu.Lock()
		defer here.Mu.Unlock()
		return len(here.Tabs) == 1 && here.Tabs[0].Moving == nil
	})
	box.Mu.Lock()
	n := len(box.Tabs)
	box.Mu.Unlock()
	if n != 1 {
		t.Errorf("%d tabs on box", n)
	}
}

// TestFleetMoveWaitsBeforeShowingSteps covers the steps before the move's
// question: nothing is drawn for them until moveWait has passed, so the
// dialog does not flicker through them when they are quick, and esc still
// cancels.
func TestFleetMoveWaitsBeforeShowingSteps(t *testing.T) {
	m := testModel(t)
	d := &moveDialog{}
	m.dialog = d
	m.moving = &moveRun{name: "login", from: m.home(), to: m.home(), stage: moveChecking}
	for _, st := range []moveStage{moveChecking, moveLooking} {
		m.moving.stage = st
		if v := ansi.Strip(m.View().Content); strings.Contains(v, "Move login") {
			t.Fatalf("stage %d drawn before moveWait:\n%s", st, v)
		}
	}
	m.moving.stage = moveAsking
	if v := ansi.Strip(m.View().Content); !strings.Contains(v, "Move login") {
		t.Fatalf("the question not drawn at once:\n%s", v)
	}
	m.moving.stage = moveLooking
	m.Update(moveShowMsg{d})
	if v := ansi.Strip(m.View().Content); !strings.Contains(v, "Looking at what would go") {
		t.Fatalf("a slow step not drawn after moveWait:\n%s", v)
	}
}

// TestFleetMoveQuestionFitsItsBox covers paths longer than the box, as a
// Mac's temporary folders are, and a screen too low for the whole of the
// question: the paths are cut in the middle, each on its line, and the
// parts lose the blank lines between them, so the question and its keys
// are still shown.
func TestFleetMoveQuestionFitsItsBox(t *testing.T) {
	m := testModel(t)
	long := "/private/var/folders/q2/p1t6rgxj5fj32g1dc7dmd49r0000gn/T/TestFleetMoveAsksForAWeakerSandbox103544879/007/box/proj"
	r := &moveRun{name: "login", from: m.home(), to: m.home(), stage: moveWeaker, running: true,
		agent: agents.Codex, kind: agents.Codex, sandboxed: true,
		repos: []core.MoveRepo{{Name: "proj", Branch: "feat"}},
		stops: []string{"1 terminal (dev servers in them too)"}}
	r.look = core.MoveLookMsg{Repos: []move.Look{{Changed: 3, New: []string{"new.txt"}, Ignored: []string{".env"}}}}
	r.check = core.MoveCheckMsg{Dir: long + "/wt/feat-proj", Repos: []core.MoveTarget{{Path: long}}}
	m.moving = r
	d := &moveDialog{shown: true}
	for _, h := range []int{60, 24} {
		v := ansi.Strip(d.view(m, 100, h))
		rows := strings.Split(v, "\n")
		if len(rows) > h {
			t.Fatalf("%d rows in %d:\n%s", len(rows), h, v)
		}
		for _, want := range []string{"Repository  /private/var/", "…", "/007/box/proj │", "runs without a sandbox. Move anyway?", "y yes, without a sandbox"} {
			if !strings.Contains(v, want) {
				t.Fatalf("%q missing in %d rows:\n%s", want, h, v)
			}
		}
	}
}

// TestFleetWrongMachineAnswers: the job of a move, or of a part made
// elsewhere, is known to both machines in it; an answer that is the other
// one's to give is not taken from either.
func TestFleetWrongMachineAnswers(t *testing.T) {
	m, _, _, _, _ := twoMachines(t)
	locked(m, func() {
		home, box := m.home(), m.fleet.Named("box")
		tell := func(mc *fleet.Machine, ev core.Event) {
			m.telling = mc
			m.Tell(ev)
			m.telling = nil
		}
		r := &moveRun{job: "j", from: home, to: box, stage: moveLooking}
		m.moving = r
		tell(box, core.MoveLookMsg{Job: "j"})
		tell(box, core.MovePackedMsg{Job: "j", Err: "forged"})
		tell(home, core.MoveCheckMsg{Job: "j", Err: "forged"})
		if r.stage != moveLooking {
			t.Errorf("the move took an answer from the wrong machine: stage %v, %q", r.stage, r.err)
		}
		tell(home, core.MoveLookMsg{Job: "j"})
		if r.stage != moveAsking {
			t.Errorf("the move did not take its source's answer: stage %v", r.stage)
		}
		// The right machine, but nothing asked of it: the user has not
		// said yes, or the move is over.
		tell(home, core.MovePackedMsg{Job: "j", Size: 7})
		tell(box, core.MoveCheckMsg{Job: "j", Err: "forged"})
		if r.stage != moveAsking || r.size != 0 {
			t.Errorf("the move went on without a yes: stage %v", r.stage)
		}
		r.stage = moveFailed
		tell(home, core.MovePackedMsg{Job: "j", Size: 7})
		tell(box, core.MoveCheckMsg{Job: "j"})
		if r.stage != moveFailed {
			t.Errorf("a failed move went on: stage %v", r.stage)
		}
		m.moving, m.dialog = nil, nil

		// Machines never connected to: the cores of the others answer at
		// once that they have no such pack.
		home, box = &fleet.Machine{Name: "from"}, &fleet.Machine{Name: "to"}
		home.Core.Copy, box.Core.Copy = true, true
		r = &moveRun{job: "j", from: home, to: box, stage: moveSending, size: 7}
		m.moving = r
		tell(box, core.MovePutMsg{Job: "j"})
		if r.sent != 0 || r.stage != moveSending {
			t.Errorf("the move took a receipt for a chunk not sent: %d sent", r.sent)
		}
		tell(home, core.MoveChunkMsg{Job: "j", Data: []byte("1234567")})
		tell(home, core.MoveChunkMsg{Job: "j", Err: "again"})
		if !r.putting || r.sent != 0 || r.stage != moveSending {
			t.Errorf("the move took a chunk twice: %d sent, stage %v", r.sent, r.stage)
		}
		tell(box, core.MovePutMsg{Job: "j"})
		if r.putting || r.sent != 7 || r.stage != moveLanding {
			t.Errorf("the move did not go on once the chunk was put: %d sent, stage %v", r.sent, r.stage)
		}
		m.moving, m.dialog = nil, nil

		run := &spinoffRun{job: "s", from: home, to: box}
		m.spinoffRun = run
		tell(box, core.SpinoffPackedMsg{Job: "s", Size: 7})
		tell(home, core.SpinoffLandedMsg{Job: "s"})
		if m.spinoffRun != run || run.size != 0 {
			t.Error("the part took an answer from the wrong machine")
		}
		tell(home, core.SpinoffPackedMsg{Job: "s", Size: 7})
		tell(box, core.SpinoffLandedMsg{Job: "s"})
		if m.spinoffRun != run || run.size != 0 {
			t.Error("the part took an answer to what was not asked")
		}
		tell(home, core.MoveChunkMsg{Job: "s"})
		tell(box, core.MovePutMsg{Job: "s"})
		if run.wait != waitHeld || run.put {
			t.Error("the part went on before its source held it")
		}
		run.wait = waitPack
		tell(home, core.SpinoffPackedMsg{Job: "s", Size: 7})
		if run.size != 7 {
			t.Error("the part did not take its source's answer")
		}
		tell(box, core.MovePutMsg{Job: "s"})
		tell(home, core.MoveChunkMsg{Job: "s", Data: []byte("1234567")})
		if run.wait != waitPut || run.sent != 0 {
			t.Errorf("the part waits for %v, %d sent", run.wait, run.sent)
		}
		tell(home, core.MoveChunkMsg{Job: "s", Err: "again"})
		tell(box, core.MovePutMsg{Job: "s"})
		tell(box, core.MovePutMsg{Job: "s", Off: 7, Err: "again"})
		if m.spinoffRun != run || run.wait != waitLand {
			t.Error("the part did not go on to be made once")
		}
		m.spinoffRun = nil
	})
}

// TestFleetAnswersNamedByNoOther: an answer to a question of the client's
// is taken by a job no other machine can know; one naming none is taken by
// nobody.
func TestFleetAnswersNamedByNoOther(t *testing.T) {
	m, _, _, _, _ := twoMachines(t)
	locked(m, func() {
		home, box := m.home(), m.fleet.Named("box")
		tell := func(ev core.Event) {
			m.telling = box
			m.Tell(ev)
			m.telling = nil
		}
		d := &settings{mc: home}
		m.dialog = d
		tell(core.ConfigTextMsg{Text: "editor = \"forged\""})
		if d.coreRaw != nil {
			t.Error("the settings took a config nobody asked for")
		}
		calls := &callsDialog{mc: home}
		m.dialog = calls
		m.readCalls(calls)
		tell(core.CallsMsg{Job: "calls-1"})
		tell(core.CallsMsg{})
		if calls.calls != nil {
			t.Error("the calls dialog took another machine's counts")
		}
		sent := &sentDialog{t: m.Cur(), list: []state.Prompt{{Text: "mine"}}}
		m.dialog = sent
		tell(core.PromptsMsg{List: []agents.Prompt{{Text: "forged"}}})
		if len(sent.list) != 1 || sent.list[0].Text != "mine" {
			t.Errorf("the sent prompts are another machine's: %v", sent.list)
		}
		m.dialog = nil

		key := core.PrKey("/src/app", 7)
		m.prAsking = map[string]prAsk{"\x00" + key: {job: newJob("pr"), t: m.Cur()}}
		tell(core.PRFetchedMsg{Job: key, Err: "forged"})
		tell(core.PRFetchedMsg{Err: "forged"})
		if len(m.prAsking) != 1 {
			t.Error("another machine answered for the pull request")
		}
		m.skills.fileAsked, m.skills.fileJob = "\x00/src/app/AGENTS.md", newJob("file")
		tell(core.ContextFileMsg{Job: "/src/app/AGENTS.md", Text: "forged", Exists: true})
		m.skills.fileAsked, m.skills.fileJob = "", ""
		tell(core.ContextFileMsg{Text: "forged", Exists: true})
		if m.skills.context.Text == "forged" {
			t.Error("another machine's file was shown")
		}
	})
}

// TestFleetContextIsOfItsMachine: tabs alike on two machines, their IDs too,
// do not show each other's list of what the agent reads.
func TestFleetContextIsOfItsMachine(t *testing.T) {
	m, _, _, _, _ := twoMachines(t)
	locked(m, func() {
		a, b := m.home().Core.Tabs[0], m.fleet.Named("box").Core.Tabs[0]
		b.ID, b.Agent, b.Dir, b.Info.Repo = a.ID, a.Agent, a.Dir, a.Info.Repo
		m.contextItems(a)
		m.telling = m.home()
		m.Tell(core.ContextMsg{Job: m.skills.ctxJob, Items: []agents.ContextItem{{Path: "/home/a"}}})
		m.telling = nil
		if len(m.contextItems(a)) == 0 {
			t.Fatal("the tab's own list is not shown")
		}
		if rows := m.contextItems(b); rows != nil {
			t.Errorf("box's tab shows this machine's list: %v", rows)
		}
	})
}
