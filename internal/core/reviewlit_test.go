package core

import (
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/detect"
	"github.com/nerdr-dev/nerdr/internal/hooks"
	"github.com/nerdr-dev/nerdr/internal/state"
)

// TestFindingsToDecideLit: a review done whose findings wait for the user
// to say whether they go to the agent shows red; set to go by themselves
// it is yellow until they are sent (see HandedOn); once sent or dropped,
// or with only an approval to tell of, it is the agent's own.
func TestFindingsToDecideLit(t *testing.T) {
	m := restored(t)
	a := m.Tabs[0]
	a.Light = StDone
	fix := state.Message{Text: "fix these"}
	a.Messages = []state.Message{fix}
	a.ReviewDone = &state.ReviewDone{Brief: "2 findings", Msg: fix}
	if got := a.Lit(); got != StBlocked {
		t.Errorf("findings waiting: %v, want blocked", got)
	}

	a.Messages[0].Auto = true // set to go from F3
	if got := a.Lit(); got != StWorking {
		t.Errorf("findings set to go: %v, want working, as they are on their way", got)
	}

	a.Messages = nil // sent
	if got := a.Lit(); got != StDone {
		t.Errorf("findings sent: %v, want done", got)
	}

	a.ReviewDone = &state.ReviewDone{Brief: "approved", Approved: true}
	if got := a.Lit(); got != StDone {
		t.Errorf("approved, nothing to send: %v, want done", got)
	}
}

// TestLitWorkOverDone: of the agents in one tab, one asking something is
// red over all, and one still working yellow over the others' green, so a
// tab whose agents handed their part back to one that carries on does not
// look done; with a process left running, cyan is over green too.
func TestLitWorkOverDone(t *testing.T) {
	m := restored(t)
	tb := m.Tabs[0]
	tb.PaneList = []*PaneTab{{Kind: PaneAgent, A: tb}}
	var extra []*Tab
	for range 4 {
		a := &Tab{Light: StDone}
		extra = append(extra, a)
		tb.PaneList = append(tb.PaneList, &PaneTab{Kind: PaneAgent, A: a})
	}
	for _, c := range []struct {
		main, other, want Status
	}{
		{StWorking, StDone, StWorking},
		{StDone, StWorking, StWorking},
		{StBackground, StDone, StBackground},
		{StWorking, StBlocked, StBlocked},
		{StIdle, StIdle, StDone},
	} {
		tb.Light = c.main
		extra[2].Light = c.other
		if got := tb.Lit(); got != c.want {
			t.Errorf("main %v, one other %v, rest done: %v, want %v", c.main, c.other, got, c.want)
		}
	}
}

// TestLitHandedOn: a tab whose agents are done or idle is yellow while
// work is on its way to one of them or to a reviewer, in the moments
// between one turn and the next; green or idle again when what is left
// waits for the user.
func TestLitHandedOn(t *testing.T) {
	auto := []state.Message{{Text: "over to you", Auto: true}}
	for _, c := range []struct {
		name string
		set  func(tb, other, r *Tab)
		want Status
	}{
		{"nothing on its way", func(tb, other, r *Tab) {}, StDone},
		{"the look at the worktree", func(tb, other, r *Tab) { tb.ReviewLook = true }, StWorking},
		{"a message sent to the agent", func(tb, other, r *Tab) { tb.AwaitWork = true }, StWorking},
		{"a message waiting for another agent", func(tb, other, r *Tab) { other.Messages = auto }, StWorking},
		{"in a queue a stall paused", func(tb, other, r *Tab) { other.Messages, other.QueuePaused = auto, true }, StDone},
		{"another agent starting on a task", func(tb, other, r *Tab) { other.Light, other.Tasked = StStarting, true }, StWorking},
		{"another agent starting with none", func(tb, other, r *Tab) { other.Light = StStarting }, StDone},
		{"a message typed in to a program since replaced", func(tb, other, r *Tab) { tb.AwaitWork, tb.Gen = true, 2 }, StDone},
		{"one more in the queue behind it", func(tb, other, r *Tab) { tb.AwaitWork, tb.Gen, tb.Messages = true, 2, auto }, StDone},
		{"a message behind a text the user put in", func(tb, other, r *Tab) { other.Messages, other.DraftHolds = auto, true }, StDone},
		{"another agent idle before its first task", func(tb, other, r *Tab) { other.FirstToCome, other.StartedAt = true, time.Now() }, StWorking},
		{"another agent that never took its first task", func(tb, other, r *Tab) {
			other.FirstToCome, other.StartedAt = true, time.Now().Add(-FirstTaskWait)
		}, StDone},
		{"a message waiting for an agent woken by a visit", func(tb, other, r *Tab) { other.Messages, other.Woken = auto, true }, StWorking},
		{"a message sent to an agent woken by a visit", func(tb, other, r *Tab) { other.AwaitWork, other.Woken = true, true }, StWorking},
		{"another agent exited, its queue left", func(tb, other, r *Tab) { other.Light, other.Messages = StExited, auto }, StDone},
		{"a reviewer starting", func(tb, other, r *Tab) {
			r.Light = StStarting
			tb.Review = &ReviewRun{Seats: []*Seat{{R: r}}}
		}, StWorking},
		{"a reviewer asked for another round", func(tb, other, r *Tab) {
			r.Messages = auto
			tb.Review = &ReviewRun{Seats: []*Seat{{R: r}}}
		}, StWorking},
		{"a reviewer that stopped without a review", func(tb, other, r *Tab) {
			tb.Review = &ReviewRun{Seats: []*Seat{{R: r}}}
		}, StDone},
		{"findings held for a reviewer that stopped", func(tb, other, r *Tab) {
			tb.Messages = auto
			tb.Review = &ReviewRun{Seats: []*Seat{{R: r}}}
		}, StDone},
		{"findings on their way to the agent", func(tb, other, r *Tab) {
			tb.Messages = auto
			tb.Review = &ReviewRun{Phase: Fixing}
		}, StWorking},
	} {
		m := restored(t)
		tb := m.Tabs[0]
		tb.Light = StDone
		other, r := &Tab{Light: StIdle}, &Tab{Light: StIdle}
		tb.PaneList = []*PaneTab{{Kind: PaneAgent, A: tb}, {Kind: PaneAgent, A: other}}
		c.set(tb, other, r)
		if got := tb.Lit(); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got.Label(), c.want.Label())
		}
	}

	// An idle tab is yellow for it too, and one asking something stays red.
	m := restored(t)
	tb := m.Tabs[0]
	tb.Light, tb.AwaitWork = StIdle, true
	if got := tb.Lit(); got != StWorking {
		t.Errorf("idle, a message sent: %v, want working", got.Label())
	}
	tb.Light = StBlocked
	if got := tb.Lit(); got != StBlocked {
		t.Errorf("asking, a message sent: %v, want needs input", got.Label())
	}

	// A tab whose one agent was woken by a visit shows as asleep while it
	// has nothing to do, and yellow with something on its way to it.
	tb.Light, tb.AwaitWork, tb.Woken = StIdle, false, true
	if got := tb.Lit(); got != StAsleep {
		t.Errorf("woken, nothing on its way: %v, want asleep", got.Label())
	}
	tb.AwaitWork = true
	if got := tb.Lit(); got != StWorking {
		t.Errorf("woken, a message sent: %v, want working", got.Label())
	}
	tb.AwaitWork, tb.Messages = false, auto
	if got := tb.Lit(); got != StWorking {
		t.Errorf("woken, a message waiting: %v, want working", got.Label())
	}

	// Beside an agent that has exited too, whichever of the two is the
	// tab's first.
	for _, c := range []struct{ first, other Status }{{StExited, StIdle}, {StIdle, StExited}} {
		m := restored(t)
		tb := m.Tabs[0]
		other := &Tab{Light: c.other}
		tb.Light = c.first
		tb.PaneList = []*PaneTab{{Kind: PaneAgent, A: tb}, {Kind: PaneAgent, A: other}}
		woken := tb
		if c.first == StExited {
			woken = other
		}
		woken.Woken, woken.Messages = true, auto
		if got := tb.Lit(); got != StWorking {
			t.Errorf("first %s, other %s, a message waiting for the woken one: %v, want working", c.first.Label(), c.other.Label(), got.Label())
		}
		woken.Messages = nil
		if got := tb.Lit(); got == StWorking {
			t.Errorf("first %s, other %s, nothing on its way: working", c.first.Label(), c.other.Label())
		}
	}
}

// TestLitWhileAReviewerStarts: a reviewer started with its task on the
// command line, as codex is, says it is idle as its session starts, before
// it says it works. The tab of the agent it reviews stays yellow through
// that, and is the agent's green only once the reviewer has worked and
// stopped with no review sent.
func TestLitWhileAReviewerStarts(t *testing.T) {
	m := restored(t)
	tb := m.Tabs[0]
	tb.Light = StDone
	r := &Tab{AgentState: *silent(t)}
	r.Light, r.Raw, r.Tasked, r.FirstToCome, r.StartedAt = StStarting, detect.Unknown, true, true, time.Now()
	tb.Review = &ReviewRun{Seats: []*Seat{{R: r}}}
	step := func(when string, state detect.State, want Status) {
		t.Helper()
		now := time.Now()
		r.Hook = HookAuthority{Source: hooks.CodexSource, State: state, At: now}
		r.IdleSince = now.Add(-IdleAnyway)
		r.Classify(false, now)
		if got := tb.Lit(); got != want {
			t.Fatalf("%s: reviewer %s, tab %s, want %s", when, r.Light.Label(), got.Label(), want.Label())
		}
	}
	if got := tb.Lit(); got != StWorking {
		t.Fatalf("starting: %s", got.Label())
	}
	step("its session started", detect.Idle, StWorking)
	if r.Light.AtWork() {
		t.Fatalf("the reviewer should look idle here: %s", r.Light.Label())
	}
	step("it took the task up", detect.Working, StWorking)
	if r.FirstToCome {
		t.Fatal("its first task is still to come")
	}
	step("it stopped with no review sent", detect.Idle, StDone)
}
