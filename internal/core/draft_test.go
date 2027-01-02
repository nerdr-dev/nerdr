package core

import (
	"strings"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/detect"
	"github.com/nerdr-dev/nerdr/internal/holder"
	"github.com/nerdr-dev/nerdr/internal/state"
)

// TestDraftOver: the text counts as gone only when what was typed says so
// for certain.
func TestDraftOver(t *testing.T) {
	back := strings.Repeat("\x7f", 3)
	for _, x := range []struct {
		name, keys string
		over       bool
	}{
		{"nothing", "", false},
		{"more typed", " and more", false},
		{"sent", "\r", true},
		{"changed and sent", "\x1b[D\x1b[Dx\r", true},
		{"ctrl+c", "\x03", true},
		{"ctrl+c in CSI u", "\x1b[99;5u", true},
		{"erased", back, true},
		{"not all erased", "x" + back, false},
		{"erased from the start of it", "\x1b[D\x1b[D\x1b[D" + back, false},
		{"erased with the arrows as SS3", "\x1bOD" + back, false},
		{"home, ctrl+u", "\x01\x15", false},
		{"a new line, alt+enter", "\x1b\r", false},
		{"a new line, backslash and enter", "\\\r", false},
		{"backslash, a letter, erased, enter", "\\x\x7f\r", false},
		{"the backslash erased too", "\\x\x7f\x7f\r", true},
		{"a new line, then sent", "\\\r\r", true},
		{"a paste ending in a backslash, enter", "\x1b[200~a\\\x1b[201~\r", false},
		{"that, and a letter erased", "\x1b[200~a\\\x1b[201~x\x7f\r", false},
		{"a paste after a backslash, erased", "\\\x1b[200~ab\x1b[201~\x7f\r", false},
		{"a backslash before the cursor moved to", "\\x\x1b[D\r", false},
		{"a backslash further back", "\\x\r", true},
		{"another paste", "\x1b[200~one\rtwo\x1b[201~", false},
	} {
		d := &draft{}
		d.Feed(Paste("æbc"))
		for _, c := range []byte(x.keys) {
			d.Feed([]byte{c}) // a key may come in parts
		}
		if d.Over() != x.over {
			t.Errorf("%s: over %v", x.name, d.Over())
		}
	}

	d := &draft{}
	d.Feed(Paste("abc"))
	d.asking.Store(true)
	d.Feed([]byte("\x7f\x7f\x7f\r\x03"))
	d.asking.Store(false)
	d.Feed([]byte("\x7f\x7f\x7f"))
	if d.Over() {
		t.Error("what was typed for a question the agent asks ended the text")
	}
	d.Feed([]byte("\r"))
	if !d.Over() {
		t.Error("enter after the question sends it")
	}
}

// TestQueueWaitsForADraft: a message from the queue is not typed in after a
// text put in and not sent: enter would send both. Sent, whatever the user
// types after it holds nothing, though no message waited then.
func TestQueueWaitsForADraft(t *testing.T) {
	noDraftWait(t)
	tb := &Tab{AgentState: *silent(t)}
	m := &Core{Tabs: []*Tab{tb}}
	next := state.Message{Text: "findings", Auto: true}
	if !m.TypeIn(tb, "a draft") {
		t.Fatal("not put in")
	}
	tb.Messages = []state.Message{next}
	before := tb.Pane.Inputs()
	for range 2 {
		if m.DeliverQueue(tb, time.Now()) != nil || len(tb.Messages) != 1 || tb.Pane.Inputs() != before {
			t.Fatal("typed in after the draft")
		}
	}
	// The queue waits for the user, not for the agent: the tab is not lit
	// as one with work on its way.
	if got := tb.Lit(); got != StIdle {
		t.Fatalf("the draft holds the queue: lit %s", got.Label())
	}
	tb.Messages = nil
	tb.Pane.Input([]byte("\r"))
	tb.Pane.Input([]byte("by hand"))
	tb.Messages = []state.Message{next}
	tb.AwaitWork = true // hold the message back for a look at the light
	m.DeliverQueue(tb, time.Now())
	tb.AwaitWork = false
	if got := tb.Lit(); got != StWorking {
		t.Fatalf("the draft sent, a message waiting: lit %s", got.Label())
	}
	if m.DeliverQueue(tb, time.Now()) == nil || len(tb.Messages) != 0 {
		t.Fatal("the draft sent, the queue should go on")
	}
}

// TestLitWhileTheUserTypes: a text the user typed in themselves holds the
// queue for DraftWait after the last key. The tab is not lit meanwhile as
// one with work on its way, and is again once they have sent it.
func TestLitWhileTheUserTypes(t *testing.T) {
	tb := &Tab{AgentState: *silent(t, state.Message{Text: "findings", Auto: true})}
	m := &Core{Tabs: []*Tab{tb}}
	tb.Pane.Input([]byte("typed by hand"))
	if m.DeliverQueue(tb, time.Now()) != nil || len(tb.Messages) != 1 {
		t.Fatal("typed in after what the user is typing")
	}
	if got := tb.Lit(); got != StIdle {
		t.Fatalf("the user types: lit %s", got.Label())
	}
	tb.Pane.Input([]byte("\r"))
	tb.AwaitWork = true // hold the message back for a look at the light
	m.DeliverQueue(tb, time.Now())
	tb.AwaitWork = false
	if got := tb.Lit(); got != StWorking {
		t.Fatalf("sent, a message waiting: lit %s", got.Label())
	}
}

// TestQueueWaitsForTheNextDraft: one put in after another was sent is
// followed anew.
func TestQueueWaitsForTheNextDraft(t *testing.T) {
	noDraftWait(t)
	tb := &Tab{AgentState: *silent(t, state.Message{Text: "findings", Auto: true})}
	m := &Core{Tabs: []*Tab{tb}}
	m.TypeIn(tb, "one")
	tb.Pane.Input([]byte("\x03"))
	m.TypeIn(tb, "two")
	m.TypeIn(tb, "3")
	tb.Pane.Input([]byte("\x7f")) // leaves "two"
	if m.DeliverQueue(tb, time.Now()) != nil {
		t.Fatal("typed in after the second draft")
	}
}

// TestQueueWaitsForADraftPastAQuestion: a draft put in while the agent
// worked is still there after a question it asked, whatever was typed then.
func TestQueueWaitsForADraftPastAQuestion(t *testing.T) {
	noDraftWait(t)
	tb := &Tab{AgentState: *silent(t, state.Message{Text: "findings", Auto: true})}
	m := &Core{Tabs: []*Tab{tb}}
	m.TypeIn(tb, "abc")
	tb.Light = StBlocked
	m.DeliverQueue(tb, time.Now())
	tb.Pane.Input([]byte("\x7f\x7f\x7f\r"))
	tb.Light = StIdle
	if m.DeliverQueue(tb, time.Now()) != nil {
		t.Fatal("typed in after the draft")
	}
}

// TestQueueWaitsPastABackslash: enter after a backslash is a new line and
// sends nothing, with the backslash the last of what was put in, or before
// a letter typed and erased again.
func TestQueueWaitsPastABackslash(t *testing.T) {
	noDraftWait(t)
	for _, x := range []struct{ put, keys string }{
		{"a draft\\", "\r"},
		{"a draft", "\\x\x7f\r"},
	} {
		tb := &Tab{AgentState: *silent(t, state.Message{Text: "findings", Auto: true})}
		m := &Core{Tabs: []*Tab{tb}}
		m.TypeIn(tb, x.put)
		tb.Pane.Input([]byte(x.keys))
		if m.DeliverQueue(tb, time.Now()) != nil || len(tb.Messages) != 1 {
			t.Errorf("%q, %q: typed in after the draft", x.put, x.keys)
		}
		tb.Pane.Input([]byte("more\r"))
		if m.DeliverQueue(tb, time.Now()) == nil {
			t.Errorf("%q, %q: the draft sent, the queue should go on", x.put, x.keys)
		}
	}
}

// TestQueueWaitsForADraftPastARestart: a core started after another takes
// the agent up with the text the first put in still in its input box, and
// its queue waits until that is sent; the session then says so.
func TestQueueWaitsForADraftPastARestart(t *testing.T) {
	noDraftWait(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	h := holder.New()
	clA, err := h.Connect()
	if err != nil {
		t.Fatal(err)
	}
	script := agentScript(t, "stty -echo; echo ready; exec sleep 60\n")
	a, tabA := heldCore(t, clA, script)
	a.Root = t.TempDir()
	a.Start(tabA, false)
	if tabA.Pane == nil {
		t.Fatalf("not started: %s", tabA.Err)
	}
	tabA.Light = StIdle
	if !a.TypeIn(tabA, "a draft") {
		t.Fatal("not put in")
	}
	a.AddMessage(tabA, state.ByReview, "findings", true)
	tabA.Pane.Input([]byte("\\")) // the session is not told
	clA.Close()                   // the core is gone

	saved := func() state.Tab {
		t.Helper()
		s, err := state.Load(a.Root)
		if err != nil || len(s.Tabs) != 1 {
			t.Fatalf("session: %+v %v", s, err)
		}
		return s.Tabs[0]
	}
	clB, err := h.Connect()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clB.Shutdown() })
	b, tabB := heldCore(t, clB, script)
	b.Root = a.Root
	tabB.Tab = saved()
	b.Mu.Lock()
	defer b.Mu.Unlock()
	b.TakeUpHeld()
	b.Start(tabB, true)
	if tabB.Pane == nil || len(tabB.Messages) != 1 {
		t.Fatalf("not taken up: %+v", tabB.Tab)
	}
	// Perhaps for a question, as the agent's state is not known yet.
	tabB.Pane.Input([]byte("\r"))
	tabB.Light, tabB.Raw = StIdle, detect.Idle
	time.Sleep(QueueQuiet + 100*time.Millisecond)
	if !tabB.ReadyForMessage(false) {
		t.Fatal("not ready but for the draft: the test shows nothing")
	}
	if b.DeliverQueue(tabB, time.Now()) != nil || len(tabB.Messages) != 1 {
		t.Fatal("typed in after the draft")
	}
	tabB.Pane.Input([]byte("\r")) // a new line, after the backslash
	if b.DeliverQueue(tabB, time.Now()) != nil {
		t.Fatal("typed in after the draft and a new line")
	}
	tabB.Pane.Input([]byte("\r"))
	works(b, tabB)
	if b.DeliverQueue(tabB, time.Now()) == nil {
		t.Fatal("the draft sent, the queue should go on")
	}
	if d := saved().Draft; d != "" {
		t.Errorf("the session still has the draft: %q", d)
	}
}

// works has t's agent seen working, and then idle again.
func works(m *Core, t *Tab) {
	t.Light, t.Raw = StWorking, detect.Working
	m.DeliverQueue(t, time.Now())
	t.Light, t.Raw = StIdle, detect.Idle
}

// TestQueueWaitsForBothDrafts: a text put in after one that ends in a
// backslash, and erased, leaves that: enter is a new line.
func TestQueueWaitsForBothDrafts(t *testing.T) {
	noDraftWait(t)
	tb := &Tab{AgentState: *silent(t, state.Message{Text: "findings", Auto: true})}
	m := &Core{Tabs: []*Tab{tb}}
	m.TypeIn(tb, "abc\\")
	m.TypeIn(tb, "x")
	tb.Pane.Input([]byte("\x7f\r"))
	if m.DeliverQueue(tb, time.Now()) != nil || len(tb.Messages) != 1 {
		t.Fatal("typed in after the draft")
	}
}

// TestDraftTakenUp: an enter that may have been a new line sent the text
// when the agent goes to work on it, but not when more was typed since, or
// the work comes long after.
func TestDraftTakenUp(t *testing.T) {
	now := time.Now()
	for _, x := range []struct {
		name, keys string
		working    bool
		said, now  time.Duration
		over       bool
	}{
		{"seen working", "\r", true, -time.Hour, time.Second, true},
		{"said to work", "\r", false, time.Second, time.Minute, true},
		{"not working", "\r", false, -time.Hour, time.Second, false},
		{"more typed", "\rmore", true, time.Second, time.Second, false},
		{"seen before enter", "\r", true, -time.Hour, -time.Second, false},
		{"long after", "\r", true, time.Minute, time.Minute, false},
	} {
		d := &draft{}
		d.atPrompt.Store(true)
		d.Feed(Paste("a\\"))
		d.Feed([]byte(x.keys))
		d.took(x.working, now.Add(x.said), now.Add(x.now))
		if d.Over() != x.over {
			t.Errorf("%s: over %v", x.name, d.Over())
		}
	}
}

// TestEnterDroppedAtTheStart: an agent just started may drop an enter and
// keep the text: a prompt gets none while it starts, and one after it
// lets the queue go on only once the agent works.
func TestEnterDroppedAtTheStart(t *testing.T) {
	noDraftWait(t)
	tb := &Tab{AgentState: *silent(t, state.Message{Text: "findings", Auto: true})}
	m := &Core{Client: NoClient{}, Tabs: []*Tab{tb}}
	tb.StartedAt, tb.Light = time.Now(), StStarting
	TypeIn{A: m.Ref(tb), Text: "a prompt", Enter: true, Token: "a"}.Do(m)
	before := tb.Pane.Inputs()
	PromptEnter{A: m.Ref(tb), Token: "a"}.Do(m)
	if before == 0 || tb.Pane.Inputs() != before {
		t.Fatalf("enter to an agent still starting: %d inputs, %d before", tb.Pane.Inputs(), before)
	}
	tb.Light = StIdle
	m.DeliverQueue(tb, time.Now())
	tb.Pane.Input([]byte("\r"))
	if m.DeliverQueue(tb, time.Now()) != nil || len(tb.Messages) != 1 {
		t.Fatal("typed in after a prompt whose enter may have been dropped")
	}
	tb.Pane.Input([]byte("\r"))
	works(m, tb)
	if m.DeliverQueue(tb, time.Now()) == nil {
		t.Fatal("the prompt taken up, the queue should go on")
	}
}

// TestEnterDroppedAfterABackslash: an enter dropped at the agent's start
// leaves the backslash last in the text, so the next is a new line.
func TestEnterDroppedAfterABackslash(t *testing.T) {
	d := &draft{}
	d.atPrompt.Store(true)
	d.fresh.Store(true)
	d.Feed(Paste("abc\\"))
	d.Feed([]byte("\r"))
	d.fresh.Store(false)
	d.Feed([]byte("\r"))
	if d.Over() {
		t.Fatal("the second enter may have been a new line")
	}
	d.took(true, time.Time{}, time.Now().Add(time.Second))
	if !d.Over() {
		t.Fatal("the agent works on it")
	}
}

// noDraftWait has the text the keys say is in the prompt hold no queue
// (see DraftWait), so that a test shows what a followed text does.
func noDraftWait(t *testing.T) {
	was := DraftWait
	DraftWait = 0
	t.Cleanup(func() { DraftWait = was })
}
