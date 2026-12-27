package core

import (
	"fmt"
	"strconv"

	"github.com/nerdr-dev/nerdr/internal/config"
	"github.com/nerdr-dev/nerdr/internal/state"
)

// messageRows is the most rows one message takes in the list, but for the
// one under the cursor: that is shown whole, as far as the panel has room.
const MessageRows = 2

// noMessage is msgCursor on the empty line above the messages, where F3
// starts: enter there puts nothing in, so an enter meant for the agent,
// pressed while F3 has the keyboard, does not send a message by mistake.
const NoMessage = -1

// dropFrom is list without message i.
func DropFrom(list []state.Message, i int) []state.Message {
	return append(list[:i:i], list[i+1:]...)
}

// inactiveToast says why an inactive message is not put in or sent.
func (m *Core) InactiveToast(msg state.Message) {
	m.Toast("for agent " + strconv.Itoa(msg.Gone) + ", whose pane was closed: e gives it to another agent")
}

// typeIn types text into t's agent as a paste, without enter, unless it
// is not running, is asking something or is being sent a message from its
// queue, which it says.
func (m *Core) TypeIn(t *Tab, text string) bool {
	if t.Pane == nil || t.Light == StExited {
		m.Toast(t.Name + ": the agent is not running")
		return false
	}
	if t.Light == StBlocked {
		// What is typed now answers its question.
		m.Toast(t.Name + ": the agent is asking something — answer it first")
		return false
	}
	if t.EnterToCome() {
		m.Toast(t.Name + ": a task from its queue is being sent — try again in a moment")
		return false
	}
	t.NoteSaid(text)
	t.PromptedInto = nil // an enter still to come was for the text before
	b := Paste(text)
	t.putDraft(b)
	m.keepDraft(t)
	if t.Typed != nil {
		t.Typed.Feed(b) // for the panel, once it is sent
	}
	return true
}

// TaskRef is one of the tasks F3 lists: message i of agent a, or with a
// nil, the tab's inactive message i.
type TaskRef struct {
	A *Tab
	I int
}

// TaskAgents are the agents tab t's tasks can be for: its own, then the
// others in its panes; not its reviewers.
func (t *Tab) TaskAgents() []*Tab { return append([]*Tab{t}, t.ExtraAgents()...) }

// TaskRefs are tab t's tasks as F3 lists them: each agent's in turn, then
// the inactive ones.
func (t *Tab) TaskRefs() []TaskRef {
	var out []TaskRef
	for _, a := range t.TaskAgents() {
		for i := range a.Messages {
			out = append(out, TaskRef{A: a, I: i})
		}
	}
	for i := range t.Inactive {
		out = append(out, TaskRef{I: i})
	}
	return out
}

// TaskRefsOf are those of tab t's tasks the user wrote, with mine, or else
// those by anyone else, in the order TaskRefs has them.
func (t *Tab) TaskRefsOf(mine bool) []TaskRef {
	var out []TaskRef
	for _, r := range t.TaskRefs() {
		if (*r.List(t))[r.I].Mine() == mine {
			out = append(out, r)
		}
	}
	return out
}

// WaitsWhy is why msg, not the user's own, waits in agent a's messages for
// the user rather than being sent by itself; "" when it does not wait, or
// nothing says why.
func (m *Core) WaitsWhy(a *Tab, msg state.Message) string {
	switch {
	case a == nil || msg.Auto || msg.Mine():
		return ""
	case msg.Sandboxed && !a.InSandbox:
		return "it comes from a sandbox, and " + string(a.Agent) + " runs outside one"
	case msg.Why != "":
		return msg.Why
	case msg.Sender() == state.ByReview && m.Cfg.Review.SendFindings != config.FindingsAuto:
		return `send_findings = "ask"`
	case msg.Sender() == state.ByReview && a.Review == nil:
		return "the review has ended"
	}
	return ""
}

// senderOf names agent a as the sender of a message to an agent of tab t.
func senderOf(a, t *Tab) string { // t nil is one still to be made
	by := fmt.Sprintf("agent %d (%s)", a.Num, a.Agent)
	if o := a.Owner(); t == nil || o != t.Owner() {
		by += " in " + o.Name
	}
	return by
}

// List is the list of tab o that r is in.
func (r TaskRef) List(o *Tab) *[]state.Message {
	if r.A == nil {
		return &o.Inactive
	}
	return &r.A.Messages
}

// KeepTasks moves the messages of agent a, whose pane is closing, to tab
// t's inactive ones, and says how many there were.
func (t *Tab) KeepTasks(a *Tab) int {
	n := len(a.Messages)
	for _, msg := range a.Messages {
		msg.Gone = a.Num
		t.Inactive = append(t.Inactive, msg)
	}
	a.Messages = nil
	return n
}
