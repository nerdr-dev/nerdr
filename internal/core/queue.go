package core

import (
	"slices"
	"strings"
	"time"

	"github.com/nerdr-dev/nerdr/internal/codereview"
	"github.com/nerdr-dev/nerdr/internal/detect"
	"github.com/nerdr-dev/nerdr/internal/hooks"
	"github.com/nerdr-dev/nerdr/internal/state"
)

const (
	// QueueQuiet is how long the agent's screen must have been still
	// before a message is typed in: an idle prompt that is still being
	// drawn may not take input yet.
	QueueQuiet = 800 * time.Millisecond
	// QueueGiveUp is how long after sending a message nerdr waits to see
	// the agent start on it before sending the next one anyway.
	QueueGiveUp = 30 * time.Second
	// AnsweredQuiet is how long an agent that has drawn something since the
	// message was sent must then have been still to count as having
	// answered it: one quick enough is never seen working.
	AnsweredQuiet = 3 * time.Second
	// EnterAfter is the pause between typing a message and pressing
	// enter, so the agent has taken the paste in as text first.
	EnterAfter = 300 * time.Millisecond
	// StallAfter is how long after enter an agent that has neither started
	// working, asked something, nor drawn anything counts as not having
	// taken the message.
	StallAfter = 5 * time.Second
	// EnterAgainAfter is how long after enter an agent with a hook that has
	// not reported taking the prompt up gets enter again, up to
	// EnterAgainMax times, each that much later. Claude drops an enter
	// that comes in its first second or so, though the text typed in
	// before it stays in its input box; a second enter sends it.
	EnterAgainAfter = 1500 * time.Millisecond
	EnterAgainMax   = 2
	// UnsentAfter is how long after enter an agent with a hook that has not
	// reported taking the prompt up counts as not having been sent it.
	UnsentAfter = 8 * time.Second
)

// DraftWait is how long after the last key typed into the agent text in
// its prompt not yet sent holds the queue up: a message typed in would be
// sent with it. After that it is taken as left there: the guess can be
// wrong (see term.Pane.Draft), and must not hold the queue up for good.
// Tests make it short.
var DraftWait = time.Minute

// SendEnter is the moment to press enter after a message typed in to agent ID,
// while it runs the program with generation Gen.
type SendEnter struct {
	ID  string
	Gen uint64
}

// NextAuto is the index of t's next message to be typed in by itself, or
// -1 when there is none.
func (a *Agent) NextAuto() int {
	for i, msg := range a.Messages {
		if msg.Auto {
			return i
		}
	}
	return -1
}

// AutoCount is how many of t's messages are typed in by themselves.
func (a *Agent) AutoCount() int {
	n := 0
	for _, msg := range a.Messages {
		if msg.Auto {
			n++
		}
	}
	return n
}

// DropMessage takes message i out of t's list.
func (a *Agent) DropMessage(i int) {
	a.Messages = append(a.Messages[:i:i], a.Messages[i+1:]...)
}

// ReadyForMessage reports whether the agent is ready to have its next auto
// message typed in; holds says something else holds the queue up.
func (a *Agent) ReadyForMessage(holds bool) bool {
	if a.NextAuto() < 0 || a.Pane == nil {
		return false
	}
	if !a.AtPrompt() || a.Pane.Quiet() < QueueQuiet {
		return false
	}
	if a.AwaitWork || a.QueuePaused || holds {
		return false
	}
	if a.typing() {
		return false
	}
	exited, _, _ := a.Pane.Exited()
	return !exited
}

// typing reports whether the user typed something in to the agent that
// they have not sent, a short while ago: the queue waits DraftWait for
// them to go on with it.
func (a *Agent) typing() bool {
	if a.Pane == nil {
		return false
	}
	draft, at := a.Pane.Draft()
	return draft && time.Since(at) < DraftWait
}

// AtPrompt reports whether the agent waits at its prompt for what is typed
// in: idle or done, or with its turn over and only commands or monitors it
// started still running (StBackground). Claude, codex and the others take a
// prompt then, and a dev server that never ends would otherwise hold the
// queue up for good. Raw is the hook's working then, so the screen is what
// says it is at the prompt: it must show the prompt itself, where the
// agent's manifest knows it. A screen no rule knows, or known by its title
// alone, may be a dialog, which a message and its enter would answer.
func (a *Agent) AtPrompt() bool {
	switch a.Light {
	case StIdle, StDone:
		return a.Raw == detect.Idle
	case StBackground:
		r := a.Reading.Res
		if a.Reading.pane != a.Pane || r.Skip || r.State != detect.Idle {
			return false
		}
		return !detect.For(a.AgentID()).KnowsIdle() || r.Visible && !strings.HasPrefix(r.Rule, "osc_")
	}
	return false
}

// TypeMessage types msg in, and returns the Cmd for pressing enter after it.
func (a *Agent) TypeMessage(msg string, now time.Time) Cmd {
	a.Pane.Input(Paste(msg))
	a.AwaitWork, a.SentAt, a.EnterAt = true, now, time.Time{}
	a.SentGen = a.Gen
	a.EnterAgain, a.Unsent = 0, false
	a.Begun = false // on this one
	a.SentCommand = strings.HasPrefix(msg, "/") || strings.HasPrefix(msg, "!")
	return After(EnterAfter, SendEnter{ID: a.ID, Gen: a.Gen})
}

// EnterToCome reports whether enter is still to be pressed after a message
// from the queue, or may be pressed again (see checkSubmitted): anything
// typed in to the agent now would be sent with it.
func (a *Agent) EnterToCome() bool {
	if !a.SentAt.IsZero() && a.EnterAt.IsZero() {
		// The first is on its way whether or not the agent has been seen
		// working since; to another program, PressEnter drops it.
		return a.SentGen == a.Gen
	}
	return a.AwaitWork && hooks.ReportsPrompt(a.Hook.Source) && !a.SentCommand &&
		a.EnterAgain < EnterAgainMax && !a.Hook.WorkingAt.After(a.EnterAt)
}

// PressEnter presses enter after a message typed in to the program with
// generation gen; one since replaced gets nothing.
func (a *Agent) PressEnter(gen uint64, now time.Time) {
	if a.Pane != nil && gen == a.Gen {
		a.Pane.Input([]byte("\r"))
		a.EnterAt = now
	}
}

// CheckSent follows a message sent from the queue until the agent is seen
// taking it up: working, or asking something (Classify clears AwaitWork
// then). An agent with nerdr's hooks reports taking a prompt (UserPromptSubmit);
// until it has, the prompt has not been sent, however much the agent drew
// (it draws the text typed in), and it is given enter again while at its
// prompt. One with no such hook that answers too fast to be seen working has
// drawn something and gone still again. One that has done nothing at all
// has stalled, and CheckSent reports that once.
func (a *Agent) CheckSent(now time.Time) (stalled bool) {
	if !a.AwaitWork || a.EnterAt.IsZero() || a.Pane == nil {
		return false
	}
	since := now.Sub(a.EnterAt)
	if hooks.ReportsPrompt(a.Hook.Source) && !a.SentCommand {
		return a.checkSubmitted(since)
	}
	if since < StallAfter {
		return false
	}
	drew := a.Pane.LastOutput().After(a.EnterAt)
	switch {
	case drew && a.Pane.Quiet() >= AnsweredQuiet:
		a.AwaitWork, a.Begun = false, true // answered
	case !drew:
		a.AwaitWork = false
		a.QueuePaused = true
		return true
	case since > QueueGiveUp:
		a.AwaitWork, a.Begun = false, true // still drawing, never idle: carry on
	}
	return false
}

// checkSubmitted is CheckSent for an agent with a hook, since after enter.
func (a *Agent) checkSubmitted(since time.Duration) (stalled bool) {
	switch {
	case a.Hook.WorkingAt.After(a.EnterAt):
		a.AwaitWork, a.Begun = false, true // Classify has most likely seen to it
	case since >= UnsentAfter:
		a.AwaitWork = false
		a.QueuePaused, a.Unsent = true, true
		return true
	case a.EnterAgain < EnterAgainMax && since >= time.Duration(a.EnterAgain+1)*EnterAgainAfter && a.AtPrompt():
		a.Pane.Input([]byte("\r"))
		a.EnterAgain++
	}
	return false
}

// Paste is text typed into an agent as a bracketed paste. The text may
// quote what others wrote (a pull request's comments): a control character
// in it would reach the agent as a key, and an end-of-paste sequence would
// end the paste early and have the rest typed in as keys, enter included.
// So only tabs and new lines are kept of the control characters, and a
// carriage return, which is enter, becomes a new line.
func Paste(text string) []byte {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	clean := strings.Map(func(r rune) rune {
		switch {
		case r == '\r':
			return '\n'
		case r == '\n' || r == '\t':
			return r
		case r < 0x20, r == 0x7f, r >= 0x80 && r <= 0x9f:
			return -1
		}
		return r
	}, text)
	return []byte("\x1b[200~" + clean + "\x1b[201~")
}

// SendEnter presses enter after a queued message, to the agent it was typed
// in to.
func (m *Core) SendEnter(ev SendEnter) {
	for _, t := range m.AllAgents() {
		if t.ID == ev.ID && m.Live(t) {
			t.PressEnter(ev.Gen, time.Now())
			return
		}
	}
}

// CheckSent follows a message sent from the queue, and says so when the
// agent has not taken it up.
func (m *Core) CheckSent(t *Tab, now time.Time) {
	if !t.CheckSent(now) {
		return
	}
	msg := t.Name + ": the agent did not take the task up — have a look"
	if t.Unsent {
		msg = t.Name + ": the task was typed in to the agent but not sent, though enter was pressed again — press enter in its pane"
	}
	if t.AutoCount() > 0 {
		msg += "; the rest of its queue waits"
	}
	m.Toast(msg)
}

// NewLineHint is the hint for a new line in a newTextArea. macOS's
// Terminal sends nothing for option+enter unless option is set to act as
// meta, so ctrl+j, which works everywhere, is the one named there.
var NewLineHint = "alt+enter new line"

// Checkbox is a box, ticked or not.
func Checkbox(on bool) string {
	if on {
		return "[✓]"
	}
	return "[ ]"
}

// deliverQueue types the tab's next auto message in if the agent is ready
// for it.
func (m *Core) DeliverQueue(t *Tab, now time.Time) Cmd {
	t.noteDraft(now)
	m.keepDraft(t)
	if t.Pane != nil && !t.InSandbox {
		m.HoldSandboxed(t)
	}
	t.DraftHolds = t.draftIn() || t.typing()
	if !t.ReadyForMessage(t.ReviewHolds() || t.HandoffHolds()) || m.draftHolds(t) {
		return nil
	}
	i := t.NextAuto()
	if w := t.Handoff; w != nil {
		// Nothing but the request itself goes to the agent the tab
		// switches from, whatever was put ahead of it since.
		// One the user unticked in F3 waits for them, as any other.
		if i = t.FindMessage(w.Asked); i < 0 || !w.Asked.Auto {
			return nil
		}
	}
	if why := m.AutoHold(t, t.Messages[i]); why != "" {
		m.autoHeld(t, i, why)
		return nil
	}
	sent := t.Messages[i]
	msg := sent.Text
	t.DropMessage(i)
	if sent.AutoKey != "" {
		m.autoCount(sent) // before anything saves the queue it left
	}
	if t.Review == nil && codereview.IsFixPrompt(msg) {
		t.FindingsSent = true // see findingsDone
	}
	m.SetGoal(t, msg) // when it is the first the agent is asked
	m.SetLast(t, msg)
	m.SaveSession()
	enter := t.TypeMessage(msg, now)
	t.NoteSaid(msg)
	if sent.AutoKey != "" {
		m.autoSent(t, sent)
	}
	if t.Owner() != m.Front() {
		t.Owner().Away.Sent++
	}
	return enter
}

// AddMessage adds a message by by (see state.Message.By) to the end of t's
// list.
func (m *Core) AddMessage(t *Tab, by, msg string, auto bool) {
	m.AddMessageFrom(t, by, msg, auto, false)
}

// addMessageFrom is addMessage, the message marked as an agent in a
// sandbox's when sandboxed is set.
func (m *Core) AddMessageFrom(t *Tab, by, msg string, auto, sandboxed bool) {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return
	}
	t.Messages = append(t.Messages, state.Message{Text: msg, Auto: auto, Sandboxed: sandboxed, By: by})
	m.SaveSession()
}

// FindMessage is the index of the first of t's messages equal to msg, or
// -1 when it has gone.
func (t *Tab) FindMessage(msg state.Message) int { return IndexOf(t.Messages, msg) }

// IndexOf is the index of the first message in list equal to msg, or -1.
func IndexOf(list []state.Message, msg state.Message) int {
	return slices.Index(list, msg)
}

// isAsSeen reports whether msg is the message a client saw as seen: one of
// a version before By and Why were kept sends it back without them.
func isAsSeen(msg, seen state.Message) bool {
	if seen.By == "" && seen.Why == "" {
		msg.By, msg.Why = "", ""
	}
	return msg == seen
}

// indexAsSeen is IndexOf for a message as a client saw it.
func indexAsSeen(list []state.Message, seen state.Message) int {
	if i := IndexOf(list, seen); i >= 0 {
		return i
	}
	return slices.IndexFunc(list, func(msg state.Message) bool { return isAsSeen(msg, seen) })
}
