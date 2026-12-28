package app

import (
	"strconv"

	"github.com/nerdr-dev/nerdr/internal/clean"
	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/state"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// The review panel's F3 screen: the tab's messages for its agents (see
// queue.go). What comes to mind while the agent works is written down
// here, without being sent: once it has finished, and you have answered
// what it said, you put a message in with enter, to change it or send it
// as it is. A message ticked to go by itself is typed in the next time the
// agent is idle, in order, as the queue always was.
//
// They are in two views, for what waits is the user's to decide in one and
// usually goes by itself in the other: the tasks the user wrote, and what
// agents, reviews and nerdr itself wrote (state.Message.By), each with who
// sent it and, when it waits for the user, why. The saved prompts are the
// third view (prompts.go). The views are only how it is shown: each agent
// has one queue, sent in its order whoever wrote what is in it.
//
// Each agent of the tab keeps its own messages, and F3 lists them all,
// agent by agent. Those of an agent whose pane was closed stay, inactive,
// until they are given to another agent (e) or deleted.

// panelMessages reports whether the review panel shows the messages.
func (m *Model) panelMessages() bool { return m.panelShown() && m.review.Messages() }

// f3View is one of F3's views.
type f3View int

const (
	f3Mine   f3View = iota // the tasks the user wrote
	f3Agents               // the messages by anyone else
	f3Saved                // the saved prompts
	f3Count
)

// viewOf is the view msg is in.
func viewOf(msg state.Message) f3View {
	if msg.Mine() {
		return f3Mine
	}
	return f3Agents
}

// f3Refs are the tasks of tab o that F3's view v lists.
func f3Refs(o *core.Tab, v f3View) []core.TaskRef {
	if o == nil || v == f3Saved {
		return nil
	}
	return o.TaskRefsOf(v == f3Mine)
}

// showF3 has F3 show view v, with nothing in it picked when it is another
// than the one shown.
func (m *Model) showF3(v f3View) {
	if v == m.f3 {
		return
	}
	if v == f3Saved {
		m.loadPrompts()
	}
	m.f3, m.msgCursor = v, core.NoMessage
}

// showF3Waiting leaves a view of tasks with none in it for the other, when
// that has some: what waits is then seen by whoever opens F3 for it.
func (m *Model) showF3Waiting() {
	a := m.CurAgent()
	if a == nil || m.f3 == f3Saved || len(f3Refs(a.Owner(), m.f3)) > 0 {
		return
	}
	if other := f3Mine + f3Agents - m.f3; len(f3Refs(a.Owner(), other)) > 0 {
		m.showF3(other)
	}
}

// openMessages shows the messages in the review panel, with the keyboard.
func (m *Model) openMessages() tea.Cmd {
	v := m.f3
	if v == f3Saved {
		v = f3Mine
	}
	cmd := m.openF3(v)
	m.showF3Waiting()
	return cmd
}

// openF3 shows F3's view v, with the keyboard.
func (m *Model) openF3(v f3View) tea.Cmd {
	m.showF3(v)
	m.f3Picked = true
	cmd := m.reviewKey(tea.KeyPressMsg{Code: tea.KeyF3})
	m.setFocus(core.FocusReview)
	return tea.Batch(cmd, m.resize())
}

// messagesKey handles a key while the messages have the keyboard.
func (m *Model) messagesKey(msg tea.KeyPressMsg) tea.Cmd {
	t := m.CurAgent()
	k := msg.String()
	switch k {
	case "f1", "f2", "f3", "f4", "f5", "m":
		// m steps through the panel's screens, as in the others.
		return m.reviewKey(msg)
	case "esc", "q":
		m.setFocus(core.FocusAgent)
		return m.resize()
	case "tab", "right", "l":
		m.showF3((m.f3 + 1) % f3Count)
		return nil
	case "shift+tab", "left", "h":
		m.showF3((m.f3 + f3Count - 1) % f3Count)
		return nil
	}
	if m.f3 == f3Saved {
		return m.savedKey(msg)
	}
	switch k {
	case "n", "a":
		return m.openMessage(false)
	}
	if t == nil {
		return nil
	}
	o := t.Owner()
	refs := f3Refs(o, m.f3)
	m.msgCursor = min(max(m.msgCursor, core.NoMessage), len(refs)-1)
	i := m.msgCursor
	has := i >= 0 && i < len(refs)
	if at, ok := listJump(k, i, len(refs)); ok {
		if len(refs) > 0 {
			m.msgCursor = at
		}
		return nil
	}
	var r core.TaskRef
	var list *[]state.Message
	if has {
		r = refs[i]
		list = r.List(o)
	}
	switch k {
	case "up", "k":
		m.msgCursor = max(i-1, core.NoMessage)
	case "down", "j":
		m.msgCursor = min(i+1, len(refs)-1)
	case "K", "shift+up":
		// Within the agent's own list: which agent it is for is e's.
		if has && i > 0 && refs[i-1].A == r.A {
			return m.moveTask(o, i, i-1, false)
		}
	case "J", "shift+down":
		if has && i+1 < len(refs) && refs[i+1].A == r.A {
			return m.moveTask(o, i, i+1, false)
		}
	case "space", "x":
		switch {
		case has && r.A == nil:
			m.tabOn().Core.InactiveToast(o.Inactive[r.I])
		case has:
			return m.do(core.ToggleAuto{M: m.machineOf(o).Core.MsgRefOf(o, r)})
		}
	case "enter":
		switch {
		case has && r.A == nil:
			m.tabOn().Core.InactiveToast(o.Inactive[r.I])
		case has:
			return m.putIn(r.A, r.I)
		case len(refs) > 0:
			m.toast("no task picked: ↓ picks one, esc goes to the agent")
		}
	case "e":
		if has {
			return m.editMessage(o, r)
		}
	case "y", "c":
		if has {
			m.copyText((*list)[r.I].Text)
		}
	case "d", "delete", "backspace":
		if has {
			m.msgCursor = min(i, len(refs)-2)
			return m.do(core.DropMessage{M: m.machineOf(o).Core.MsgRefOf(o, r)})
		}
	}
	return nil
}

// moveTask moves task from of the view shown of tab o to the place of task
// to, of the same agent, past those between them, the cursor with it.
// Messages in the other view stay where they are in the agent's queue. With
// asSeen, as for one dragged, it is moved only if core has them all where
// they are shown; else, a step by the keys, it is found where it is now.
func (m *Model) moveTask(o *core.Tab, from, to int, asSeen bool) tea.Cmd {
	refs := f3Refs(o, m.f3)
	step := 1
	if to < from {
		step = -1
	}
	item := m.taskRowsShown()[from]
	ref := m.machineOf(o).Core.MsgRefOf(o, refs[from])
	var past []core.MessageAt
	for i := from; i != to; {
		i += step
		past = append(past, core.MessageAt{I: refs[i].I, Msg: (*refs[i].List(o))[refs[i].I]})
	}
	var req core.Request = core.MoveMessagePast{M: ref, Past: past}
	if len(past) == 1 && !asSeen {
		req = core.MoveMessage{M: ref, By: past[0].I - ref.I, Over: &past[0].Msg}
	}
	cmd := m.do(req)
	m.msgCursor = from
	if rows := m.taskRowsShown(); to < len(rows) && rows[to] == item {
		m.msgCursor = to
	}
	return cmd
}

// putIn types message i into t's agent, as a paste and without enter, and
// gives the agent the keyboard: to change it, or send it as it is.
func (m *Model) putIn(t *core.Tab, i int) tea.Cmd {
	return m.do(core.PutIn{M: core.MsgRef{A: m.fleet.Ref(t), Msg: t.Messages[i], I: i}})
}

// editMessage opens task r of tab o to be changed, and given to another
// agent if need be.
func (m *Model) editMessage(o *core.Tab, r core.TaskRef) tea.Cmd {
	cmd := m.openMessage(false)
	d, ok := m.dialog.(*messageDialog)
	if !ok {
		return cmd
	}
	msg := (*r.List(o))[r.I]
	d.editing, d.editAt, d.from = &msg, r.I, r.A
	if r.A != nil {
		d.agent = r.A
	} // an inactive one goes to the agent with the keyboard, unless changed
	d.auto = msg.Auto
	d.input.SetValue(msg.Text)
	d.fit(m)
	return cmd
}

// queueHeld is why agent a's queue, with messages in it to be sent by
// themselves, is not sent even when a is idle; "" when it is.
func queueHeld(a *core.Tab) string {
	switch {
	case a == nil || a.AutoCount() == 0:
		return ""
	case a.QueuePaused:
		return "paused: the agent did not take the last one up — look at its pane"
	case a.ReviewHolds():
		return "sent once the code review is done"
	}
	return ""
}

// aboutMessage are the rows over message msg, task r of tab o, which the
// user did not write: who sent it, and why it waits when it does.
func (m *Model) aboutMessage(o *core.Tab, r core.TaskRef, msg state.Message, w int) []string {
	from := "from " + clean.Line(msg.Sender())
	if msg.Origin != "" {
		from = "by nerdr, to " + msg.Origin + " · it may quote what others wrote"
	}
	rows := []string{dim(ansi.Truncate(from, w, "…"))}
	if r.A == nil || msg.Auto {
		return rows
	}
	waits := "waits for you"
	if why := m.machineOf(o).Core.WaitsWhy(r.A, msg); why != "" {
		waits += ": " + clean.Line(why)
	}
	for _, row := range wrapRows(waits, w, 2) {
		rows = append(rows, warn(row))
	}
	return rows
}

// messagesBody draws the tasks of tab o in the view shown, w×h, for the
// panel's frame: under the label of the agent each is for when the tab has
// several.
func (m *Model) messagesBody(o *core.Tab, w, h int) []string {
	textW := max(w-8, 10) // cursor, box and margins
	sel := lipgloss.NewStyle().Foreground(accent).Bold(true)
	lines := []string{m.f3Views(o), ""}
	refs := f3Refs(o, m.f3)
	drag := rowDrag{list: rowsTasks, owner: o, view: m.f3, tasks: m.taskRowsShown()}
	switch {
	case len(refs) == 0 && m.f3 == f3Agents:
		lines = append(lines, "", " "+dim("Nothing from agents."), "",
			" "+dim("Messages from other agents, a review's findings and what nerdr"),
			" "+dim("itself tells the agent come here. Most are sent by themselves."))
	case len(refs) == 0:
		lines = append(lines, "", " "+dim("No tasks yet."), "",
			" "+dim("Line up tasks for the agent while it works."),
			" "+dim("Send them yourself, or let nerdr send them when the agent is idle."))
	}
	m.msgCursor = min(max(m.msgCursor, core.NoMessage), len(refs)-1)
	if len(refs) > 0 {
		mark := "  "
		if m.msgCursor == core.NoMessage && m.focus == core.FocusReview {
			mark = sel.Render("❯ ")
		}
		lines = append(lines, m.onClick(mark, func(m *Model) tea.Cmd {
			m.msgCursor = core.NoMessage
			m.setFocus(core.FocusReview)
			return nil
		}))
	}
	foot := []string{"",
		" " + m.dragNote(rowsTasks, core.Checkbox(true)+" sent by itself, in order, when the agent is idle"),
	}
	foot = append(foot, m.panelKeys(m.messagesKey, w, "↑↓", "choose", "enter", "put in", " ", "by itself", "n", "new", "e", "edit", "y", "copy", "d", "delete", "J", "move down", "K", "move up", "", "or drag", "esc", "agent")...)
	room := max(h-len(foot), 1)
	headed := len(o.ExtraAgents()) > 0 || len(o.Inactive) > 0
	cursorAt, cursorRows := 0, 0
	for n, r := range refs {
		var msg state.Message
		if r.A == nil {
			msg = o.Inactive[r.I]
		} else {
			msg = r.A.Messages[r.I]
		}
		if headed && (n == 0 || refs[n-1].A != r.A) {
			if n > 0 {
				lines = append(lines, "")
			}
			if r.A == nil {
				lines = append(lines, " "+warn("inactive")+dim(" · their agent's pane was closed · e gives one to another"))
			} else {
				lines = append(lines, " "+light(r.A.Light)+" "+lipgloss.NewStyle().Bold(true).Render(m.machineOf(o).Core.AgentLabel(o, r.A)))
			}
		}
		if n == 0 || refs[n-1].A != r.A {
			if why := queueHeld(r.A); why != "" {
				for _, row := range wrapRows(why, textW, 2) {
					lines = append(lines, "      "+warn(row))
				}
			}
		}
		var about []string
		if m.f3 == f3Agents {
			about = m.aboutMessage(o, r, msg, textW)
			if n > 0 && refs[n-1].A == r.A {
				lines = append(lines, "") // who sent it is over it, not under the last
			}
		}
		rows := wrapRows(msg.Text, textW, core.MessageRows)
		if n == m.msgCursor {
			cursorAt = len(lines)
			rows = wrapLines(msg.Text, textW, max(room-len(about), 1))
			cursorRows = len(about) + len(rows)
		}
		for _, row := range about {
			lines = append(lines, "      "+row)
		}
		on := n == m.msgCursor && m.focus == core.FocusReview
		mark := "  "
		if on {
			mark = sel.Render("❯ ")
		}
		m.markRow(rowsTasks, n)
		box := m.onClick(core.Checkbox(msg.Auto), func(m *Model) tea.Cmd {
			m.msgCursor = n
			return m.messagesKey(keyMsg(" "))
		})
		if r.A == nil {
			box = dim("→" + strconv.Itoa(msg.Gone) + " ")
		}
		for j, row := range rows {
			switch {
			case on:
				row = sel.Render(row)
			case r.A == nil:
				row = dim(row)
			}
			text := m.dragRow(drag, n, row)
			before, moving := "  ", m.dragMark(rowsTasks, n, j, len(rows))
			if j == 0 {
				before = mark
			}
			if moving != "" {
				before = moving
			}
			if j == 0 {
				lines = append(lines, before+box+" "+text)
			} else {
				lines = append(lines, before+"    "+text)
			}
		}
	}
	// Keep the message under the cursor in sight above the keys.
	if cursorAt+cursorRows > room {
		lines = lines[min(cursorAt+cursorRows-room, len(lines)):]
	}
	body := fitLines(lines, w, room)
	for i := range foot {
		foot[i] = ansi.Truncate(foot[i], w, "…")
	}
	return append(body, foot...)
}
