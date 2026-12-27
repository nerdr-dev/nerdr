package app

import (
	"strings"
	"time"

	"github.com/nerdr-dev/nerdr/internal/brief"
	"github.com/nerdr-dev/nerdr/internal/core"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// A prompt can be written by answering questions — the goal, whether to
// make a plan first, how to verify the work — rather than in an empty text
// box: the prefix + y for the agent with the keyboard, or ctrl+r where a
// task is written, in the new-tab dialog and in a task for an agent. All
// the questions are on one screen, a row each, and none has to be
// answered: the goal and enter is as quick as typing it to the agent. See
// internal/brief for the questions and the prompt they make.

// briefForm asks the questions.
type briefForm struct {
	ans    brief.Answers
	inputs [brief.Count]textarea.Model // of the questions answered in words
	cur    brief.ID
	fitted briefFit
	// preview shows the prompt in full, scrolled to row top.
	preview bool
	top     int
	err     string
	// intro says who the prompt is for, "" where the dialog around does.
	intro func(*Model) string
	// use takes the prompt, to send it when send is set, and says what
	// went wrong, the form staying then. toSend is whether there is a
	// choice: else the prompt goes back to the dialog it is for.
	use    func(m *Model, text string, send bool) (tea.Cmd, string)
	toSend bool
	// opening counts the times it was opened for an agent, to tell an
	// answer to one from the next.
	opening int
	leave   func(*Model) tea.Cmd
}

func newBriefForm(goal string) *briefForm {
	f := &briefForm{}
	for id, q := range brief.Questions {
		if q.Choices != nil {
			continue
		}
		in := newTextArea(q.Hint, 40)
		in.Prompt = ""
		in.Blur()
		f.inputs[id] = in
	}
	f.inputs[brief.Goal].SetValue(goal)
	f.focus(brief.Goal)
	return f
}

func inWords(id brief.ID) bool { return brief.Questions[id].Choices == nil }

// focus moves the keyboard to question id.
func (f *briefForm) focus(id brief.ID) tea.Cmd {
	if inWords(f.cur) {
		f.inputs[f.cur].Blur()
	}
	f.cur = id
	if inWords(id) {
		return f.inputs[id].Focus()
	}
	return nil
}

// step moves the keyboard by questions on, round the ends.
func (f *briefForm) step(by int) tea.Cmd {
	return f.focus((f.cur + brief.ID(by) + brief.Count) % brief.Count)
}

// pick has the choice n of question id picked, or none with 0.
func (f *briefForm) pick(id brief.ID, n int) {
	f.ans.Pick[id] = n
}

// answers are the answers as they are now.
func (f *briefForm) answers() brief.Answers {
	for id := range brief.Count {
		if inWords(id) {
			f.ans.Text[id] = f.inputs[id].Value()
		}
	}
	return f.ans
}

func (f *briefForm) done(m *Model, send bool) tea.Cmd {
	text := f.answers().Prompt()
	if text == "" {
		f.err = "answer at least one question"
		return nil
	}
	var cmd tea.Cmd
	cmd, f.err = f.use(m, text, send)
	return cmd
}

func (f *briefForm) key(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	switch k {
	case "ctrl+c":
		return f.leave(m)
	case "esc":
		if f.preview {
			f.preview = false
			return nil
		}
		return f.leave(m)
	case "ctrl+l":
		f.preview, f.top = !f.preview, 0
		return nil
	case "enter":
		return f.done(m, true)
	case "ctrl+s":
		if f.toSend {
			return f.done(m, false)
		}
		return nil
	}
	if f.preview {
		switch k {
		case "up":
			f.top = max(f.top-1, 0)
		case "down":
			f.top++ // held to the last row as it is drawn
		}
		return nil
	}
	f.err = ""
	switch k {
	case "tab":
		return f.step(1)
	case "shift+tab":
		return f.step(-1)
	}
	if !inWords(f.cur) {
		n := len(brief.Questions[f.cur].Choices) + 1
		switch k {
		case "up":
			return f.step(-1)
		case "down":
			return f.step(1)
		case "right", "space":
			f.pick(f.cur, (f.ans.Pick[f.cur]+1)%n)
		case "left":
			f.pick(f.cur, (f.ans.Pick[f.cur]+n-1)%n)
		case "backspace", "delete":
			f.pick(f.cur, 0)
		}
		return nil
	}
	// The arrows move in the text while it has a row that way.
	in := &f.inputs[f.cur]
	at := in.LineInfo()
	switch {
	case k == "up" && in.Line() == 0 && at.RowOffset == 0:
		return f.step(-1)
	case k == "down" && in.Line() == in.LineCount()-1 && at.RowOffset >= at.Height-1:
		return f.step(1)
	}
	var cmd tea.Cmd
	*in, cmd = in.Update(m.typed(msg))
	return cmd
}

// briefLabelW is the width of the questions' names, with room after them.
const briefLabelW = 13

func (f *briefForm) view(m *Model, w, h int) string {
	var lines []string
	if f.intro != nil {
		lines = append(lines, f.intro(m), "")
	}
	inner := min(boxInner(w), 96)
	var list scrollList
	if f.preview {
		rows := strings.Split(ansi.Wrap(f.answers().Prompt(), inner, ""), "\n")
		f.top = min(f.top, len(rows)-1)
		list = scrollList{start: len(lines), n: len(rows), cursor: f.top}
		lines = append(lines, rows...)
	} else {
		list.start = len(lines)
		for id := range brief.Count {
			if id == f.cur {
				list.cursor = len(lines) - list.start
				if inWords(id) {
					in := &f.inputs[id]
					f.fit(in, inner-briefLabelW-2, h)
					list.cursor += cursorRow(in)
				}
			}
			lines = append(lines, f.row(m, id, inner-briefLabelW-2)...)
		}
		list.n = len(lines) - list.start
		// What the row adds, in as many rows for each, so the box does
		// not change its size as the keyboard moves.
		lines = append(lines, "")
		says := strings.Split(ansi.Wrap(f.says(), inner, ""), "\n")
		for i := range max(3, len(says)) {
			if i < len(says) {
				lines = append(lines, dim(says[i]))
			} else {
				lines = append(lines, "")
			}
		}
	}
	if f.err != "" {
		lines = append(lines, "", warn(f.err))
	}
	lines = append(lines, "", f.keys(m))
	title := "Prompt by questions"
	if f.preview {
		title = "The prompt"
	}
	return box(title, fitLists(lines, []scrollList{list}, h-4, boxInner(w)), w)
}

func (f *briefForm) keys(m *Model) string {
	var keys []string
	if f.toSend {
		keys = []string{"enter", "send", "ctrl+s", "put in, not sent"}
	} else {
		keys = []string{"enter", "use"}
	}
	if f.preview {
		return m.keys(append(keys, "↑↓", "scroll", "ctrl+l", "questions", "esc", "back")...)
	}
	keys = append(keys, "ctrl+l", "see the prompt", "tab", "next")
	if inWords(f.cur) {
		keys = append(keys, "", core.NewLineHint)
	} else {
		keys = append(keys, "← →", "choose")
	}
	return m.keys(append(keys, "esc", "back")...)
}

// says is the line under the questions: what the row with the keyboard
// adds to the prompt, or what it asks.
func (f *briefForm) says() string {
	q := brief.Questions[f.cur]
	switch {
	case f.ans.Unused(f.cur):
		return "Left out: no files are to be changed (Approach)."
	case f.ans.Says(f.cur) != "":
		return "Adds: " + f.ans.Says(f.cur)
	case inWords(f.cur):
		return q.Label + ": " + q.Hint + "."
	}
	return q.Label + ": " + q.Hint + ". Nothing picked adds nothing."
}

// cursorRow is the row of in's box the cursor is on, as in itself has it.
func cursorRow(in *textarea.Model) int {
	c := *in
	c.SetVirtualCursor(false) // else it does not say
	if at := c.Cursor(); at != nil {
		return min(max(at.Y, 0), in.Height()-1)
	}
	return 0
}

// briefFit is what a text box was last scrolled to its cursor for.
type briefFit struct {
	id   brief.ID
	w, h int
	text string
}

// fit makes in w wide, and as tall as its text up to a third of h rows.
func (f *briefForm) fit(in *textarea.Model, w, h int) {
	in.SetWidth(max(w, 10))
	width, most := max(in.Width(), 1), max(h/3, 3)
	rows := 0
	for l := range strings.SplitSeq(in.Value(), "\n") {
		if rows >= most {
			break
		}
		wrapped := ansi.Wrap(l, width, "")
		rows += strings.Count(wrapped, "\n") + 1
		if ansi.StringWidth(wrapped[strings.LastIndex(wrapped, "\n")+1:]) >= width {
			rows++ // a full row has the cursor's place on the next
		}
	}
	in.SetHeight(min(rows, most))
	// Scrolled to the cursor among the rows drawn, which are those of the
	// text and size it has now only once drawn. That is slow for a long
	// text, so only when they are others than the last time.
	if now := (briefFit{f.cur, in.Width(), in.Height(), in.Value()}); now != f.fitted {
		f.fitted = now
		in.View()
		in.SetHeight(in.Height())
	}
}

// row is question id with its answer, w columns for the answer.
func (f *briefForm) row(m *Model, id brief.ID, w int) []string {
	sel := lipgloss.NewStyle().Foreground(accent).Bold(true)
	q := brief.Questions[id]
	label := "  " + padTo(q.Label, briefLabelW)
	if id == f.cur {
		label = sel.Render("❯ " + padTo(q.Label, briefLabelW))
	}
	toRow := func(*Model) tea.Cmd { return f.focus(id) }
	if !inWords(id) {
		return []string{m.onClick(label, toRow) + f.choices(m, id, w)}
	}
	if id == f.cur {
		rows := strings.Split(f.inputs[id].View(), "\n")
		for i := range rows {
			if i == 0 {
				rows[i] = label + rows[i]
			} else {
				rows[i] = strings.Repeat(" ", briefLabelW+2) + rows[i]
			}
		}
		return rows
	}
	text := strings.Join(strings.Fields(f.inputs[id].Value()), " ")
	switch {
	case text == "":
		text = dim(ansi.Truncate(q.Hint, w, "…"))
	case f.ans.Unused(id):
		text = dim(ansi.Truncate(text, w, "…"))
	default:
		text = ansi.Truncate(text, w, "…")
	}
	return []string{m.onClick(label+text, toRow)}
}

// choices are question id's choices beside each other, the one picked
// marked; a click picks one, or takes the pick away. Where they do not
// fit w columns, only the one picked shows.
func (f *briefForm) choices(m *Model, id brief.ID, w int) string {
	on := lipgloss.NewStyle().Foreground(lipgloss.Color("110")).Bold(true)
	if f.ans.Unused(id) {
		on = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	}
	cs := brief.Questions[id].Choices
	picked := f.ans.Pick[id]
	var parts []string
	total := 0
	for i, c := range cs {
		n := i + 1
		s := dim(" " + c.Label + " ")
		if n == picked {
			s = on.Render("[" + c.Label + "]")
		}
		total += ansi.StringWidth(s) + 1
		parts = append(parts, m.onClick(s, func(*Model) tea.Cmd {
			if f.ans.Pick[id] == n {
				f.pick(id, 0)
			} else {
				f.pick(id, n)
			}
			return f.focus(id)
		}))
	}
	if total-1 <= w {
		return strings.Join(parts, " ")
	}
	s := dim("‹ not picked ›")
	if picked > 0 {
		s = on.Render("‹ " + cs[picked-1].Label + " ›")
	}
	return m.onClick(s, func(*Model) tea.Cmd {
		f.pick(id, (picked+1)%(len(cs)+1))
		return f.focus(id)
	})
}

// openBrief opens the questions for the agent with the keyboard. Left
// without sending, the answers are there the next time; once sent, it
// starts empty: what was picked for one task is not for the next.
func (m *Model) openBrief() tea.Cmd {
	a := m.CurAgent()
	if a == nil {
		return nil
	}
	f := m.briefDraft
	if f == nil {
		f = newBriefForm("")
	}
	f.err, f.preview, f.toSend = "", false, true
	f.opening++
	f.intro = func(m *Model) string {
		return "For " + a.Owner().Name + " (" + m.machineOf(a.Owner()).Core.AgentLabel(a.Owner(), a) + ")."
	}
	f.leave = func(m *Model) tea.Cmd {
		m.dialog = nil
		if !f.answers().Empty() {
			m.toast("your answers are kept: " + m.pk("y") + " goes on with them")
		}
		return nil
	}
	f.use = func(m *Model, text string, send bool) (tea.Cmd, string) {
		// Core turns these down too, but the answers would be gone.
		switch {
		case !m.machineOf(a).Core.Live(a):
			return nil, "the agent is not running"
		case a.Light == core.StBlocked:
			return nil, "the agent is asking something: esc keeps your answers here while you answer it"
		case m.cutOff(m.machineOf(a)):
			return nil, "not sent: " + m.goneToast(m.machineOf(a))
		}
		token := m.newToken()
		if m.briefTries == nil {
			m.briefTries = map[string]briefTry{}
		}
		m.briefTries[token] = briefTry{form: f, opening: f.opening, text: text}
		m.typedInto = nil
		cmd, done := m.doChecked(core.TypeIn{A: m.fleet.Ref(a), Text: text, Enter: send, Token: token})
		if _, waiting := m.briefTries[token]; !waiting {
			return cmd, "" // typed in: see briefTyped
		}
		if m.dialog == nil {
			m.dialog = f
		}
		if done {
			delete(m.briefTries, token) // no other answer comes
		} else {
			// No answer in time, which may still come.
			cmd = tea.Batch(cmd, tea.Tick(briefTryFor, func(time.Time) tea.Msg { return briefLateMsg{token} }))
		}
		if done && m.typedInto == nil {
			// Core did it and said nothing of typing it in: the agent has
			// exited, asks something this TUI has not heard of yet, or is
			// being sent a task from its queue.
			return cmd, "not sent: the agent is not running, or cannot take it now; your answers are kept"
		}
		// Not answered, or by a core older than the tokens, which does not
		// say what the answer is for.
		return cmd, "not known to be sent: look at the agent before you send it again; your answers are kept"
	}
	m.dialog, m.briefDraft = f, f
	return f.focus(f.cur)
}

// briefTry is a prompt by questions on its way to an agent: the text, and
// the form it was made in, as opened that time.
type briefTry struct {
	form    *briefForm
	opening int
	text    string
}

// briefTryFor is how long a briefTry not answered for is kept: the answer
// may be lost with the connection, and the try holds the whole text.
const briefTryFor = 10 * time.Minute

// briefLateMsg is the moment to give up waiting for the answer for token.
type briefLateMsg struct{ token string }

// briefTyped is core saying it typed try in to agent a, in time or after
// the form had given up waiting. With the form still open as it was sent
// from, it closes, and the keyboard goes to the agent. Left meanwhile, or
// its answers changed, the user is at something else: nothing on the
// screen moves then, and it is only said that the prompt arrived.
func (m *Model) briefTyped(a *core.Tab, try briefTry, ev core.TypedInMsg) tea.Cmd {
	f := try.form
	open := m.dialog == f
	same := f.answers().Prompt() == try.text
	if open && same && f.opening == try.opening {
		m.dialog, m.briefDraft = nil, nil
		return m.typedIn(a, ev.Enter, ev.Token)
	}
	said := "the prompt you sent before has reached " + a.Owner().Name
	if m.briefDraft == f {
		if !same {
			said += "; what you changed since is not sent"
		} else if !open {
			m.briefDraft = nil // sent: not there the next time
		}
	}
	if open {
		f.err = said
	}
	m.toast(said)
	if !ev.Enter {
		return nil
	}
	return enterAfter(a, ev.Token)
}

// briefIn is the questions inside a dialog with a text to write: they are
// asked in its place, and what they make becomes its text.
type briefIn struct {
	form *briefForm
	open bool
	// text is the dialog's when the questions were last left: changed by
	// hand since, it is no longer what the answers make.
	text string
}

// start asks the questions for text in, which is the goal to begin with,
// or, made by the questions and not changed since, has its answers back.
func (b *briefIn) start(in *textarea.Model, fit func(*Model)) tea.Cmd {
	if b.form == nil || in.Value() != b.text {
		b.form = newBriefForm(in.Value())
	}
	f := b.form
	f.err, f.preview, b.open = "", false, true
	f.leave = func(*Model) tea.Cmd {
		b.open, b.text = false, in.Value()
		return in.Focus()
	}
	f.use = func(m *Model, text string, _ bool) (tea.Cmd, string) {
		in.SetValue(text)
		if fit != nil {
			fit(m)
		}
		return f.leave(m), ""
	}
	return f.focus(f.cur)
}
