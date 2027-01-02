package core

import (
	"strings"
	"time"

	"github.com/nerdr-dev/nerdr/internal/state"
)

// The requests about the messages waiting for the agents: F3's tasks.

func init() {
	registerRequests(MoveMessage{}, MoveMessagePast{}, ToggleAuto{}, DropMessage{}, PutIn{}, TypeIn{}, PromptEnter{}, EditMessage{}, AddMessages{})
}

// MsgRef names a message waiting for an agent: in agent A's list, or, with
// Inactive, in tab A's of agents whose panes were closed. It holds the
// message as the client saw it, so that one changed or moved since is not
// taken for it, and where it saw it, I, so that of two the same it is the
// one the user picked.
type MsgRef struct {
	A        TabRef
	Inactive bool
	Msg      state.Message
	I        int
}

// MsgRefOf is the MsgRef of task r of tab o.
func (m *Core) MsgRefOf(o *Tab, r TaskRef) MsgRef {
	list := *r.List(o)
	ref := MsgRef{A: m.Ref(r.A), Inactive: r.A == nil}
	if ref.Inactive {
		ref.A = m.Ref(o)
	}
	ref.I = r.I
	if r.I >= 0 && r.I < len(list) {
		ref.Msg = list[r.I]
	}
	return ref
}

// find is the agent r names, its list and where the message is in it;
// a nil list when the agent or the message is not there now.
func (r MsgRef) find(m *Core) (*Tab, *[]state.Message, int) {
	a := m.ByRef(r.A)
	if a == nil {
		return nil, nil, -1
	}
	list := &a.Messages
	if r.Inactive {
		list = &a.Inactive
	}
	i := r.I
	if i < 0 || i >= len(*list) || (*list)[i] != r.Msg {
		// Moved since the client saw it, or it knows less of it than core
		// does: one that is just as it saw it goes before one that may be.
		at := i
		if i = IndexOf(*list, r.Msg); i < 0 {
			if at >= 0 && at < len(*list) && isAsSeen((*list)[at], r.Msg) {
				i = at
			} else {
				i = indexAsSeen(*list, r.Msg)
			}
		}
	}
	if i < 0 {
		return a, nil, -1
	}
	return a, list, i
}

// MoveMessage has a message change places with the one By further down its
// list, or up it when By is negative. More than 1 is past messages the
// client does not show beside it, which stay where they are. Over, when
// set, is the message it is to change places with, found again on that side
// if the list has changed since the client saw it; gone from there, nothing
// is moved.
type MoveMessage struct {
	M    MsgRef
	By   int
	Over *state.Message `json:",omitempty"`
}

// beside is the index of the message nearest i in list that is msg, below
// it, or above it when by is negative; -1 when there is none. One just as
// msg goes before one that may be (see isAsSeen).
func beside(list []state.Message, i, by int, msg state.Message) int {
	step := 1
	if by < 0 {
		step = -1
	}
	seen := -1
	for j := i + step; j >= 0 && j < len(list); j += step {
		if list[j] == msg {
			return j
		}
		if seen < 0 && isAsSeen(list[j], msg) {
			seen = j
		}
	}
	return seen
}

func (q MoveMessage) Do(m *Core) Cmd {
	_, list, i := q.M.find(m)
	if list == nil {
		return nil
	}
	j := i + q.By
	if q.Over != nil && (j < 0 || j >= len(*list) || (*list)[j] != *q.Over) {
		j = beside(*list, i, q.By, *q.Over)
	}
	if j < 0 || j >= len(*list) {
		return nil
	}
	l := *list
	l[i], l[j] = l[j], l[i]
	m.SaveSession()
	return nil
}

// MoveMessagePast has message M go past those of Past, all below it or all
// above it, nearest first, to the place of the last: each takes the place
// of the one before it, and the messages between them that are not named,
// not shown to the user beside it, stay where they are. It is done whole or
// not at all: with any of them not where the client saw it, nothing moves,
// and the user is told.
type MoveMessagePast struct {
	M    MsgRef
	Past []MessageAt
}

// MessageAt is a message, and where in its list the client saw it.
type MessageAt struct {
	I   int
	Msg state.Message
}

func (q MoveMessagePast) Do(m *Core) Cmd {
	a := m.ByRef(q.M.A)
	if a == nil || len(q.Past) == 0 {
		return nil
	}
	l := a.Messages
	if q.M.Inactive {
		l = a.Inactive
	}
	there := func(i int, msg state.Message) bool { return i >= 0 && i < len(l) && l[i] == msg }
	ok := there(q.M.I, q.M.Msg)
	down, at := q.Past[0].I > q.M.I, q.M.I
	for _, p := range q.Past {
		ok = ok && there(p.I, p.Msg) && p.I != at && (p.I > at) == down
		at = p.I
	}
	if !ok {
		m.Toast("not moved: the tasks have changed meanwhile")
		return nil
	}
	at = q.M.I
	for _, p := range q.Past {
		l[at], l[p.I] = l[p.I], l[at]
		at = p.I
	}
	m.SaveSession()
	return nil
}

// ToggleAuto has a message sent by itself when the agent is idle, or kept
// for the user to put in. One from an agent in a sandbox is no longer
// marked so once the user has it sent to an agent outside one.
type ToggleAuto struct{ M MsgRef }

func (q ToggleAuto) Do(m *Core) Cmd {
	a, list, i := q.M.find(m)
	if list == nil || q.M.Inactive {
		return nil
	}
	l := *list
	old := l[i]
	l[i].Auto = !l[i].Auto
	l[i].AutoKey, l[i].AutoEvent = "", "" // the user's choice now, not an [auto] one
	l[i].Why = ""
	if l[i].Auto && !a.InSandbox {
		l[i].Sandboxed = false
	}
	if run := a.Review; run != nil && run.FixMsg == old {
		run.FixMsg = l[i]
	}
	if w := a.Handoff; w != nil && w.Asked == old {
		w.Asked = l[i] // still the request the switch waits on
	}
	m.SaveSession()
	return nil
}

// DropMessage deletes a message.
type DropMessage struct{ M MsgRef }

func (q DropMessage) Do(m *Core) Cmd {
	_, list, i := q.M.find(m)
	if list == nil {
		return nil
	}
	*list = DropFrom(*list, i)
	m.SaveSession()
	return nil
}

// TypedInMsg is text just typed in to agent A at the client's request, as
// a paste: the client gives it the keyboard, and presses enter after it
// when Enter says to.
type TypedInMsg struct {
	A     TabRef
	Enter bool
	// Token is the TypeIn's that asked for it, if it had one.
	Token string `json:",omitempty"`
}

// PutIn types a waiting message in to its agent, without enter, and takes
// it from the list.
type PutIn struct{ M MsgRef }

func (q PutIn) Do(m *Core) Cmd {
	a, list, i := q.M.find(m)
	if list == nil || q.M.Inactive || !m.TypeIn(a, (*list)[i].Text) {
		return nil
	}
	if a.Messages[i].Part != "" {
		a.Begun, a.PartPutAt = false, time.Now()
	}
	a.DropMessage(i)
	m.SaveSession()
	return m.Tell(TypedInMsg{A: q.M.A})
}

// TypeIn types Text in to agent A, as a paste; the client presses enter
// after it when Enter says to.
type TypeIn struct {
	A     TabRef
	Text  string
	Enter bool
	// Token, when set, is in the TypedInMsg that says it was typed in, so
	// the client knows it from one of another request, answered late.
	Token string `json:",omitempty"`
}

func (q TypeIn) Do(m *Core) Cmd {
	a := m.ByRef(q.A)
	if a == nil {
		return nil
	}
	var before uint64
	if a.Pane != nil {
		before = a.Pane.Inputs()
	}
	if !m.TypeIn(a, q.Text) {
		return nil
	}
	if q.Enter {
		a.PromptedInto, a.PromptedToken, a.PromptedAt = a.Pane, q.Token, before+1
	}
	return m.Tell(TypedInMsg{A: q.A, Enter: q.Enter, Token: q.Token})
}

// PromptEnter presses enter after a prompt typed into agent A by TypeIn,
// when the program it was typed into still runs there: restarted or
// switched, the program there now never had it.
//
// Token is the TypeIn's: with something typed in after it, that is what
// enter would send, perhaps put in for the user to change first. The same
// goes for anything typed since: the user may have sent the prompt, or
// cleared it, and be writing something else.
type PromptEnter struct {
	A     TabRef
	Token string `json:",omitempty"`
}

func (q PromptEnter) Do(m *Core) Cmd {
	a := m.ByRef(q.A)
	if a == nil || a.Pane == nil || a.Pane != a.PromptedInto || q.Token != a.PromptedToken {
		return nil
	}
	a.PromptedInto = nil // pressed once
	if a.Light == StBlocked {
		// Enter would answer what it has come to ask.
		m.Toast(a.Name + ": the prompt is put in but not sent, as the agent asks something: answer it first")
		return nil
	}
	if a.Light == StStarting {
		// It may drop the enter, or have a question up not seen yet.
		m.Toast(a.Name + ": the prompt is put in but not sent, as the agent is still starting: enter sends it")
		return nil
	}
	if !a.Pane.InputIf(a.PromptedAt, []byte("\r")) {
		if d := a.PutInto; d != nil && !d.Over() {
			m.Toast(a.Name + ": the prompt is put in but not sent, as you typed meanwhile: enter sends it")
		}
		return nil
	}
	if a.Typed != nil {
		a.Typed.Feed([]byte("\r")) // for the panel, as in Core.TypeIn
	}
	return nil
}

// EditMessage changes a waiting message to Text, for the agents To: in
// its place when it stays with its agent alone, else taken from its list
// and added at the end of each of theirs. One gone meanwhile, sent, is
// added anew. It stays by who wrote it: findings the user shortened are
// still the review's.
type EditMessage struct {
	M    MsgRef
	To   []TabRef
	Text string
	Auto bool
}

func (q EditMessage) Do(m *Core) Cmd {
	by := q.M.Msg.Sender()
	if a, list, i := q.M.find(m); list != nil {
		by = (*list)[i].Sender()
		if !q.M.Inactive && len(q.To) == 1 && q.To[0] == q.M.A {
			old := (*list)[i]
			(*list)[i] = state.Message{Text: strings.TrimSpace(q.Text), Auto: q.Auto, Part: old.Part, By: by}
			if run := a.Review; run != nil && run.FixMsg == old {
				run.FixMsg = (*list)[i] // still the findings the review waits on
			}
			if w := a.Handoff; w != nil && w.Asked == old {
				w.Asked = (*list)[i] // still the request the switch waits on
			}
			m.SaveSession()
			return nil
		}
		*list = DropFrom(*list, i)
	}
	for _, r := range q.To {
		if a := m.ByRef(r); a != nil {
			m.AddMessage(a, by, q.Text, q.Auto)
		}
	}
	return nil
}

// AddMessages adds Text, written by the user or asked for by them in a
// panel, to the messages of each agent To: sent by itself
// when the agent is idle, with Auto, or kept for the user to put in.
type AddMessages struct {
	To   []TabRef
	Text string
	Auto bool
	// Token, when set, has core tell the client what it queued, by a
	// MessagesQueuedMsg with it: for what is to follow only once the
	// message is queued for every agent To, such as review comments taken
	// away once it has them. With one, the message is queued for all of
	// them or none: sent again, it would reach those it did twice.
	Token string `json:",omitempty"`
}

func (q AddMessages) Do(m *Core) Cmd {
	var to []*Tab
	missing := 0
	for _, r := range q.To {
		if a := m.ByRef(r); a != nil && strings.TrimSpace(q.Text) != "" {
			to = append(to, a)
		} else {
			missing++
		}
	}
	if q.Token != "" && missing > 0 {
		to = nil
	}
	for _, a := range to {
		m.AddMessage(a, state.ByUser, q.Text, q.Auto)
	}
	if q.Token == "" {
		return nil
	}
	return m.Tell(MessagesQueuedMsg{Token: q.Token, Missing: missing})
}

// MessagesQueuedMsg is what AddMessages with Token queued: Missing is how
// many of the agents it was for were gone, and then it was queued for
// none.
type MessagesQueuedMsg struct {
	Token   string
	Missing int
}
