package app

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/nerdr-dev/nerdr/internal/attach"
	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/fleet"
)

// quietTUI is a TUI whose core has gone quiet, its connection open: core
// is held up by its Mu until release is called.
func quietTUI(t *testing.T) (m *Model, c *core.Core, told chan any, release func()) {
	t.Helper()
	was := core.AnswerWait
	core.AnswerWait = 50 * time.Millisecond
	t.Cleanup(func() { core.AnswerWait = was })
	m, c, _, told = remoteTUI(t, "sh", "-c", "echo ready; sleep 30")
	m.home().Host = "box"
	c.Mu.Lock()
	held := true
	release = func() {
		if held {
			held = false
			c.Mu.Unlock()
		}
	}
	t.Cleanup(release)
	m.home().Conn.CheckAnswer()
	if !m.home().Conn.Quiet() {
		t.Fatal("core is not quiet")
	}
	return m, c, told, release
}

func answerMsg(m *Model) tea.Msg {
	return fleet.Told{Machine: m.home().Name, Msg: core.CoreAnswerMsg{}}
}

// waitAnswers waits until the core of m answers again.
func waitAnswers(t *testing.T, m *Model) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !m.home().Conn.Answers(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("core never answers")
		}
	}
}

// TestQuietCoreConnectsAnew: the TUI does without a quiet core at once,
// and goes on over a new connection. The old one being
// taken over by the new is not another nerdr taking over.
func TestQuietCoreConnectsAnew(t *testing.T) {
	m, c, told, release := quietTUI(t)
	loop := core.NewLoop(c, nil)
	loop.StartSteps()
	t.Cleanup(loop.Stop)
	m.SetRedial(func(again attach.Again) (*attach.Conn, error) {
		if !again.Anew || again.TakeBack {
			t.Errorf("connected again as %+v", again)
		}
		a, b, err := attach.Pair()
		if err != nil {
			return nil, err
		}
		t.Cleanup(func() { a.Close(""); b.Close("") })
		c.AttachClient(a, func(ev core.RequestEv) { loop.Post(ev) }) // Mu is held
		return b, nil
	})
	_, cmd := m.Update(answerMsg(m))
	mc := m.home()
	if !mc.Away || cmd == nil {
		t.Fatalf("away %v, cmd %v", mc.Away, cmd != nil)
	}
	back := cmd()
	// The old connection says it was taken over before the new one is in.
	if m.Update(core.CoreGoneMsg{Why: attach.ByeTakenOver}); mc.Gone != "" || m.GoneErr() != "" {
		t.Fatalf("gone for good: %q %q", mc.Gone, m.GoneErr())
	}
	release()
	m.Update(back)
	if mc.Away || mc.TryUnderWay() || !mc.Conn.Answers() {
		t.Fatalf("not back: away %v, trying %v", mc.Away, mc.TryUnderWay())
	}
	pump(t, m, told, "the tab", func(v string) bool { return !mc.Away && len(mc.Core.Tabs) == 1 })
}

// TestQuietCoreAnswersAfterAll: with a login refused, the TUI goes on over
// the old connection once core answers there.
func TestQuietCoreAnswersAfterAll(t *testing.T) {
	m, _, _, release := quietTUI(t)
	m.SetRedial(func(attach.Again) (*attach.Conn, error) {
		return nil, &attach.LoginError{Err: errors.New("Permission denied (publickey).")}
	})
	_, cmd := m.Update(answerMsg(m))
	mc := m.home()
	if !mc.Away {
		t.Fatal("not away")
	}
	tried := make(chan tea.Msg, 1)
	go func() { tried <- cmd() }()
	select {
	case msg := <-tried:
		t.Fatalf("given up with the old connection open: %#v", msg)
	case <-time.After(200 * time.Millisecond):
	}
	release()
	waitAnswers(t, m)
	m.Update(answerMsg(m))
	if mc.Away {
		t.Fatal("still away")
	}
	m.Update(<-tried)
	if mc.Away || mc.TryUnderWay() || mc.Err != "" || mc.LoginWait != 0 {
		t.Fatalf("away %v, trying %v, err %q, wait %v", mc.Away, mc.TryUnderWay(), mc.Err, mc.LoginWait)
	}
}

// redialPair gives the TUI a way to c, whose Mu is held as it is used.
func redialPair(t *testing.T, m *Model, c *core.Core) {
	t.Helper()
	loop := core.NewLoop(c, nil)
	loop.StartSteps()
	t.Cleanup(loop.Stop)
	m.SetRedial(func(attach.Again) (*attach.Conn, error) {
		a, b, err := attach.Pair()
		if err != nil {
			return nil, err
		}
		t.Cleanup(func() { a.Close(""); b.Close("") })
		c.AttachClient(a, func(ev core.RequestEv) { loop.Post(ev) })
		return b, nil
	})
}

// TestQuietCoreBackBeforeGone: a move under way is given up as the TUI
// goes on over a new connection, the old one closed but that not told yet.
func TestQuietCoreBackBeforeGone(t *testing.T) {
	m, c, _, release := quietTUI(t)
	redialPair(t, m, c)
	mc := m.home()
	_, cmd := m.Update(answerMsg(m))
	m.moving = &moveRun{from: mc, to: &fleet.Machine{Name: "other"}}
	back := cmd()
	mc.Conn.Close("")
	release()
	m.Update(back)
	if mc.Away || m.moving == nil || m.moving.stage != moveFailed {
		t.Fatalf("away %v, move %+v", mc.Away, m.moving)
	}
}

// TestQuietCoreAnswersBeforeATry: a core that answers before a try starts
// is not connected to anew.
func TestQuietCoreAnswersBeforeATry(t *testing.T) {
	m, _, _, release := quietTUI(t)
	m.SetRedial(func(attach.Again) (*attach.Conn, error) {
		t.Error("connected again")
		return nil, errors.New("no")
	})
	_, cmd := m.Update(answerMsg(m))
	release()
	waitAnswers(t, m)
	m.Update(cmd())
	if mc := m.home(); mc.Away || mc.TryUnderWay() {
		t.Fatalf("away %v, trying %v", mc.Away, mc.TryUnderWay())
	}
}

// TestQuietCoreTakenOver: another nerdr taking the core over while the TUI
// waits, its login refused, is not taken it back from.
func TestQuietCoreTakenOver(t *testing.T) {
	was := core.AnswerWait
	core.AnswerWait = 50 * time.Millisecond
	t.Cleanup(func() { core.AnswerWait = was })
	m, _, _, _ := remoteTUI(t, "sh", "-c", "echo ready; sleep 30")
	m.home().Host = "box"
	// A connection whose other end says nothing until it closes.
	a, b, err := attach.Pair()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close(""); b.Close("") })
	m.home().Core.Mu.Lock()
	m.home().Conn.Reconnect(b)
	m.home().Core.Mu.Unlock()
	m.home().Conn.CheckAnswer()
	dials := 0
	m.SetRedial(func(attach.Again) (*attach.Conn, error) {
		dials++
		return nil, &attach.LoginError{Err: errors.New("Permission denied (publickey).")}
	})
	_, cmd := m.Update(answerMsg(m))
	tried := make(chan tea.Msg, 1)
	go func() { tried <- cmd() }()
	time.Sleep(200 * time.Millisecond)
	a.Close(attach.ByeTakenOver)
	select {
	case msg := <-tried:
		m.Update(msg)
	case <-time.After(5 * time.Second):
		t.Fatal("still trying")
	}
	if m.GoneErr() != attach.ByeTakenOver || dials != 1 {
		t.Fatalf("gone %q after %d tries", m.GoneErr(), dials)
	}
}

// TestQuietCoreTakesNoKeys: what is typed while core is quiet is let go,
// and what is typed once it answers gets there.
func TestQuietCoreTakesNoKeys(t *testing.T) {
	was := core.AnswerWait
	core.AnswerWait = 50 * time.Millisecond
	t.Cleanup(func() { core.AnswerWait = was })
	m, c, _, told := remoteTUI(t, "sh", "-c", `stty -echo; echo ready; while read l; do echo "got $l"; done`)
	pump(t, m, told, "the agent", func(v string) bool { return strings.Contains(v, "ready") })
	c.Mu.Lock()
	m.home().Conn.CheckAnswer()
	p := m.keyPane()
	p.Input([]byte("unseen\r"))
	c.Mu.Unlock()
	waitAnswers(t, m)
	p.Input([]byte("seen\r"))
	v := pump(t, m, told, "what was typed", func(v string) bool { return strings.Contains(v, "got seen") })
	if strings.Contains(v, "unseen") {
		t.Errorf("typed while quiet, done later:\n%s", v)
	}
}

// TestQuietCoreTakenOverMeanwhile: another nerdr taking the core over while
// a try is under way keeps it: the core refuses the try, which ends.
func TestQuietCoreTakenOverMeanwhile(t *testing.T) {
	m, _, _, _ := quietTUI(t)
	dials := 0
	m.SetRedial(func(attach.Again) (*attach.Conn, error) {
		dials++
		return nil, fmt.Errorf("box: %w", &attach.RefusedError{Refused: attach.Refused{Reason: attach.ByeTakenOver}})
	})
	_, cmd := m.Update(answerMsg(m))
	m.Update(cmd())
	if m.GoneErr() != attach.ByeTakenOver || dials != 1 {
		t.Fatalf("gone %q after %d tries", m.GoneErr(), dials)
	}
}

// quietMove is a move of this machine's tab to box, its core gone quiet as
// box has a chunk of the pack not answered for; release has it answer.
func quietMove(t *testing.T) (m *Model, here *core.Core, told chan any, release func()) {
	t.Helper()
	m, here, box, _, told := twoMachines(t)
	wt, _ := moveSetup(t, m, told, here, box, false)
	big := make([]byte, 5<<19) // three chunks
	rand.Read(big)
	if err := os.WriteFile(filepath.Join(wt, "big.bin"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	was := core.AnswerWait
	core.AnswerWait = 50 * time.Millisecond
	t.Cleanup(func() { core.AnswerWait = was })
	goTo(m, 0)
	locked(m, func() { m.openMove() })
	pump(t, m, told, "what goes", func(v string) bool { return strings.Contains(v, "What goes") })
	pressKey(m, "h")
	pressKey(m, "enter")
	pumpUntil(t, m, told, "a chunk on its way", func() bool {
		var ok bool
		locked(m, func() { ok = m.moving != nil && m.moving.putting })
		return ok
	})
	here.Mu.Lock()
	m.home().Conn.CheckAnswer()
	held := true
	release = func() {
		if held {
			held = false
			here.Mu.Unlock()
		}
	}
	t.Cleanup(release)
	if !m.home().Conn.Quiet() {
		t.Fatal("core is not quiet")
	}
	return m, here, told, release
}

// TestQuietCoreMoveGoesOn: a step of a move that falls due while the
// source is quiet is asked of it once it answers, and the tab is moved.
func TestQuietCoreMoveGoesOn(t *testing.T) {
	m, _, told, release := quietMove(t)
	refused := make(chan struct{})
	m.SetRedial(func(attach.Again) (*attach.Conn, error) {
		<-refused
		return nil, &attach.LoginError{Err: errors.New("Permission denied (publickey).")}
	})
	mc := m.home()
	_, cmd := m.Update(answerMsg(m))
	pumpUntil(t, m, told, "the step kept", func() bool { return len(mc.Owed) > 0 })
	release()
	waitAnswers(t, m)
	close(refused)
	m.Update(cmd())
	pump(t, m, told, "the tab on box", func(v string) bool { return strings.Contains(v, "login is on box") })
}

// TestQuietCoreMoveGivenUp: a move given up as the tries to connect again
// come to nothing is let go of by the source when it answers after all: its
// tab carries on there.
func TestQuietCoreMoveGivenUp(t *testing.T) {
	was := coreGoneWait
	coreGoneWait = 0
	t.Cleanup(func() { coreGoneWait = was })
	m, here, told, release := quietMove(t)
	m.home().Host = "here"
	m.SetRedial(func(attach.Again) (*attach.Conn, error) { return nil, errors.New("no route") })
	_, cmd := m.Update(answerMsg(m))
	m.Update(cmd())
	if m.moving == nil || m.moving.stage != moveFailed {
		t.Fatalf("the move is not given up: %+v", m.moving)
	}
	if tb := here.Tabs[0]; tb.Moving == nil { // Mu is held
		t.Fatal("the source has let go already")
	}
	release()
	waitAnswers(t, m)
	m.Update(answerMsg(m))
	pumpUntil(t, m, told, "carrying on here", func() bool {
		here.Mu.Lock()
		defer here.Mu.Unlock()
		return len(here.Tabs) == 1 && here.Tabs[0].Moving == nil && here.Tabs[0].Light != core.StExited
	})
}

// TestOwedSpinoffExpires: a part's tab still to be made on a machine that
// was quiet is not made once the tab's core may have let go of the part; it
// is while the hold stands.
func TestOwedSpinoffExpires(t *testing.T) {
	m, here, box, _, told := twoMachines(t)
	spinoffRemoteSetup(t, m, told, here, box)
	locked(m, func() {
		mc := m.fleet.Named("box")
		for _, c := range []struct {
			ago     time.Duration
			expires bool
		}{{core.SpinoffHoldFor + time.Second, true}, {time.Minute, false}} {
			r := &spinoffRun{job: core.NewJobID(), ref: core.TabRef{Tab: "none"}, from: m.home(), to: mc,
				held: true, asked: time.Now().Add(-c.ago)}
			r.land = core.SpinoffLand{Job: r.job, Name: "part-a"}
			m.spinoffRun = r
			mc.Away = true
			m.spinoffLand()
			if !c.expires && len(mc.Owed) != 1 {
				t.Fatalf("%v ago: owed %+v", c.ago, mc.Owed)
			}
			if c.expires {
				// Queued in time, the hold gone by since.
				m.spinoffRun, mc.Owed = r, []fleet.Owed{{Job: r.job, Req: r.land, Step: true}}
			}
			mc.Away = false
			m.toastText = ""
			m.payOwed(mc)
			// Box, asked, refuses this land, naming no repository.
			expired := strings.Contains(m.toastText, "holds the part no longer")
			if expired != c.expires || len(mc.Owed) != 0 {
				t.Errorf("held %v ago: %q, owed %+v", c.ago, m.toastText, mc.Owed)
			}
		}
	})
}
