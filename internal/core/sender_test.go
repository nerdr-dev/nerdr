package core

import (
	"slices"
	"testing"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/config"
	"github.com/nerdr-dev/nerdr/internal/state"
)

func texts(list []state.Message) []string {
	var out []string
	for _, msg := range list {
		out = append(out, msg.Text)
	}
	return out
}

// TestMessagesAreOneQueue: whoever wrote them, messages are sent in the
// order of the agent's one list.
func TestMessagesAreOneQueue(t *testing.T) {
	m := restored(t)
	a := m.Tabs[0]
	a.Messages = nil
	m.AddMessage(a, state.ByUser, "one", true)
	m.AddMessage(a, state.ByAPI, "two", true)
	AddMessages{To: []TabRef{m.Ref(a)}, Text: "three", Auto: true}.Do(m)
	m.AddMessage(a, "agent 2 (codex)", "four", true)
	var sent []string
	for a.NextAuto() >= 0 {
		i := a.NextAuto()
		sent = append(sent, a.Messages[i].Text)
		a.DropMessage(i)
	}
	if want := []string{"one", "two", "three", "four"}; !slices.Equal(sent, want) {
		t.Fatalf("sent %v", sent)
	}
}

// TestMoveMessagePastHidden: a message changes places with the one the
// client shows beside it, and those between stay where they are.
func TestMoveMessagePastHidden(t *testing.T) {
	m := restored(t)
	a := m.Tabs[0]
	mine := func(s string) state.Message { return state.Message{Text: s, By: state.ByUser} }
	b := mine("b")
	a.Messages = []state.Message{mine("a"), {Text: "x", By: state.ByNerdr}, b, {Text: "y", By: state.ByNerdr}}
	ref := m.MsgRefOf(a, TaskRef{A: a, I: 0})
	// One has been put in front of them since the client saw them.
	a.Messages = append([]state.Message{{Text: "new", By: state.ByReview}}, a.Messages...)
	MoveMessage{M: ref, By: 2, Over: &b}.Do(m)
	if got := texts(a.Messages); !slices.Equal(got, []string{"new", "b", "x", "a", "y"}) {
		t.Fatalf("moved: %v", got)
	}
	gone := mine("gone")
	MoveMessage{M: m.MsgRefOf(a, TaskRef{A: a, I: 1}), By: 1, Over: &gone}.Do(m)
	if got := texts(a.Messages); !slices.Equal(got, []string{"new", "b", "x", "a", "y"}) {
		t.Fatalf("the one it was to change places with has gone, so nothing moves: %v", got)
	}
}

// TestOlderClientsMessages: a client that does not know who a message is by
// sends it back without, and it is found all the same; edited, it stays by
// who wrote it.
func TestOlderClientsMessages(t *testing.T) {
	m := restored(t)
	a := m.Tabs[0]
	a.Messages = []state.Message{{Text: "x", By: "agent 2 (codex)", Why: "w"}}
	seen := MsgRef{A: m.Ref(a), Msg: state.Message{Text: "x"}}
	ToggleAuto{M: seen}.Do(m)
	if msg := a.Messages[0]; !msg.Auto || msg.By != "agent 2 (codex)" || msg.Why != "" {
		t.Fatalf("ticked: %+v", msg)
	}
	seen.Msg.Auto = true
	EditMessage{M: seen, To: []TabRef{m.Ref(a)}, Text: "x, changed"}.Do(m)
	if msg := a.Messages[0]; msg.Text != "x, changed" || msg.By != "agent 2 (codex)" {
		t.Fatalf("edited: %+v", msg)
	}
	// Given to another agent too.
	b := m.Tabs[1]
	EditMessage{M: m.MsgRefOf(a, TaskRef{A: a, I: 0}), To: []TabRef{m.Ref(b)}, Text: "x"}.Do(m)
	if n := len(b.Messages); len(a.Messages) != 0 || n == 0 || b.Messages[n-1].By != "agent 2 (codex)" {
		t.Fatalf("given to another: %+v %+v", a.Messages, b.Messages)
	}
	a.Messages = []state.Message{{Text: "fix", By: state.ByReview}}
	m.SendFindings(a, state.Message{Text: "fix"})
	if !a.Messages[0].Auto {
		t.Fatal("findings sent from an older client")
	}
}

func TestWaitsWhy(t *testing.T) {
	m := restored(t)
	a := m.Tabs[0]
	fix := state.Message{Text: "fix", By: state.ByReview}
	m.Cfg.Review.SendFindings = config.FindingsAsk
	for _, c := range []struct {
		msg  state.Message
		want string
	}{
		{state.Message{Text: "mine"}, ""},
		{state.Message{Text: "x", By: state.ByAPI, Auto: true, Why: "old"}, ""},
		{state.Message{Text: "x", By: "agent 2 (codex)", Sandboxed: true}, "it comes from a sandbox, and " + string(a.Agent) + " runs outside one"},
		{state.Message{Text: "x", By: state.ByNerdr, Why: "wake is off"}, "wake is off"},
		{fix, `send_findings = "ask"`},
	} {
		if got := m.WaitsWhy(a, c.msg); got != c.want {
			t.Errorf("%+v: %q, want %q", c.msg, got, c.want)
		}
	}
	m.Cfg.Review.SendFindings = config.FindingsAuto
	if got := m.WaitsWhy(a, fix); got != "the review has ended" {
		t.Errorf("after the review: %q", got)
	}
}

// TestSameTextOtherSender: a message kept from before By was, sent back so
// by a client that shows it, is not taken for another's with its text that
// has come to its place.
func TestSameTextOtherSender(t *testing.T) {
	m := restored(t)
	a := m.Tabs[0]
	a.Messages = []state.Message{{Text: "test", Auto: true}}
	ref := m.MsgRefOf(a, TaskRef{A: a, I: 0})
	api := state.Message{Text: "test", Auto: true, By: state.ByAPI}
	a.Messages = append([]state.Message{api}, a.Messages...)
	DropMessage{M: ref}.Do(m)
	if len(a.Messages) != 1 || a.Messages[0] != api {
		t.Fatalf("dropped the other's: %+v", a.Messages)
	}
}

// TestMoveMessageKeepsItsWay: the one to change places with is looked for
// on the side it was on, also when the list has changed.
func TestMoveMessageKeepsItsWay(t *testing.T) {
	m := restored(t)
	a := m.Tabs[0]
	mine := func(s string) state.Message { return state.Message{Text: s, By: state.ByUser} }
	b := mine("b")
	a.Messages = []state.Message{b, mine("a"), {Text: "x", By: state.ByNerdr}, b}
	ref := m.MsgRefOf(a, TaskRef{A: a, I: 1})
	a.Messages = DropFrom(a.Messages, 2) // sent meanwhile
	MoveMessage{M: ref, By: 2, Over: &b}.Do(m)
	if got := texts(a.Messages); !slices.Equal(got, []string{"b", "b", "a"}) {
		t.Fatalf("down: %v", got)
	}
	ref = m.MsgRefOf(a, TaskRef{A: a, I: 2})
	MoveMessage{M: ref, By: 1, Over: &b}.Do(m)
	if got := texts(a.Messages); !slices.Equal(got, []string{"b", "b", "a"}) {
		t.Fatalf("none is below it now: %v", got)
	}
}

// TestEditedFindingsAreStillWaitedFor: a review kept from before By was
// waits on its findings also once they have been edited.
func TestEditedFindingsAreStillWaitedFor(t *testing.T) {
	m := restored(t)
	a := m.Tabs[0]
	fix := state.Message{Text: "nerdr: codex reviewed your change (round 1 of 2) and asks for changes."}
	a.Messages = []state.Message{fix}
	a.Review = &ReviewRun{Phase: Fixing, FixMsg: fix, Round: 1, Rounds: 2}
	for _, text := range []string{fix.Text, fix.Text + " Only the first."} {
		EditMessage{M: m.MsgRefOf(a, TaskRef{A: a, I: 0}), To: []TabRef{m.Ref(a)}, Text: text}.Do(m)
		if i := a.FindMessage(a.Review.FixMsg); i != 0 || a.Messages[0].By != state.ByReview {
			t.Fatalf("lost: %+v, waits on %+v", a.Messages, a.Review.FixMsg)
		}
		if m.AfterTurn(a); a.ReviewLook {
			t.Fatal("went on with the review while the findings wait")
		}
	}
}

// TestEditedRequestForAHandoffIsStillTheRequest: the request for a
// handoff, edited or unticked in F3 while it waits, is still the one
// message for the agent the tab switches from, and is taken back when the
// switch is made without it.
func TestEditedRequestForAHandoffIsStillTheRequest(t *testing.T) {
	m := restored(t)
	a := m.Tabs[0]
	asked := state.Message{Text: "write a handoff", Auto: true, By: state.ByNerdr}
	next := state.Message{Text: "next", Auto: true}
	a.Messages = []state.Message{asked, next}
	a.Handoff = &HandoffWait{To: agents.Codex, Asked: asked}

	EditMessage{M: m.MsgRefOf(a, TaskRef{A: a, I: 0}), To: []TabRef{m.Ref(a)}, Text: "write a handoff, a short one", Auto: true}.Do(m)
	if a.FindMessage(a.Handoff.Asked) != 0 || a.Handoff.Asked.Text != "write a handoff, a short one" || a.HandoffHolds() {
		t.Fatalf("edited: %+v, the switch waits on %+v", a.Messages, a.Handoff.Asked)
	}
	ToggleAuto{M: m.MsgRefOf(a, TaskRef{A: a, I: 0})}.Do(m)
	if a.FindMessage(a.Handoff.Asked) != 0 || a.Handoff.Asked.Auto {
		t.Fatalf("unticked: %+v, the switch waits on %+v", a.Messages, a.Handoff.Asked)
	}
	m.CancelHandoff(a)
	if len(a.Messages) != 1 || a.Messages[0] != next {
		t.Fatalf("the request was not taken back: %+v", a.Messages)
	}
}
