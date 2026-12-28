package app

import (
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/prompts"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Saved prompts are what the user types into agents again and again
// ("commit, push and open a pull request"), kept once and picked from a
// list: the prefix + l, or F3's last view, → from the tasks. Picked,
// one is typed into the agent with the keyboard as a paste, and enter
// pressed after it when the prompt says so; else it waits in the agent's
// prompt to be changed or sent. They are the same in every repository;
// see internal/prompts.

// savedView is the state of F3's view of the saved prompts.
type savedView struct {
	cursor int
	list   []prompts.Prompt
}

// promptEnterMsg presses enter after a saved prompt typed into t's pane;
// not into another program started in t since (see core.PromptEnter).
type promptEnterMsg struct {
	t *core.Tab
	// token is that of the core.TypeIn it follows.
	token string
}

// loadPrompts reads the saved prompts anew, as they may have been changed
// by hand. When the file does not read it says so and keeps the list as
// it was, and false is returned: nothing may then be saved over it.
func (m *Model) loadPrompts() bool {
	ps, err := prompts.Load()
	if err != nil {
		m.toast(err.Error())
		return false
	}
	m.saved.list = ps
	return true
}

// findPrompt reads the file anew and finds in it prompt p, shown at i:
// at i still, or else the one equal to it when there is only one. -1 when
// the file does not read, or p is not in it or not told apart from
// another, which it says.
func (m *Model) findPrompt(i int, p prompts.Prompt) int {
	if !m.loadPrompts() {
		return -1
	}
	if i >= 0 && i < len(m.saved.list) && m.saved.list[i] == p {
		return i
	}
	at := -1
	for j, x := range m.saved.list {
		if x == p {
			if at >= 0 {
				at = -1
				break
			}
			at = j
		}
	}
	if at < 0 {
		m.toast(core.TildePath(prompts.Path(), core.HomeDir()) + " has changed: see the list again, and try once more")
	}
	return at
}

// movePrompt moves saved prompt from to the place of prompt to, those
// between them making room, and returns where it is now. The file is read
// anew first: changed so that they are not as shown, nothing is moved.
func (m *Model) movePrompt(from, to int) int {
	p, over := m.saved.list[from], m.saved.list[to]
	i := m.findPrompt(from, p)
	if i < 0 {
		return max(min(from, len(m.saved.list)-1), 0) // it may be shorter now
	}
	to += i - from
	if to < 0 || to >= len(m.saved.list) || m.saved.list[to] != over {
		m.toast("not moved: " + core.TildePath(prompts.Path(), core.HomeDir()) + " has changed")
		return i
	}
	m.placePrompt(i, to)
	return to
}

// placePrompt moves saved prompt from of the list just read to place to,
// and saves them.
func (m *Model) placePrompt(from, to int) {
	p := m.saved.list[from]
	m.saved.list = slices.Insert(slices.Delete(m.saved.list, from, from+1), to, p)
	m.savePrompts()
}

// savePrompts writes the saved prompts, saying so when it cannot.
func (m *Model) savePrompts() {
	if err := prompts.Save(m.saved.list); err != nil {
		m.toast("the saved prompts were not saved: " + err.Error())
	}
}

// usePrompt types saved prompt p into agent a, and gives it the keyboard.
func (m *Model) usePrompt(a *core.Tab, p prompts.Prompt) tea.Cmd {
	if a == nil {
		return nil
	}
	return m.do(core.TypeIn{A: m.fleet.Ref(a), Text: p.Text, Enter: p.Enter, Token: savedToken + m.newToken()})
}

// savedToken starts the token of a saved prompt's core.TypeIn, to tell it
// from one of a prompt by questions.
const savedToken = "saved:"

// typedIn gives the keyboard to agent a, just typed in to at the TUI's
// request (see core.TypedInMsg), and presses enter after it when enter
// says to.
func (m *Model) typedIn(a *core.Tab, enter bool, token string) tea.Cmd {
	cmd := tea.Batch(m.goToAgent(a), m.resize())
	if !enter {
		m.toast("put in: enter sends it")
		return cmd
	}
	return tea.Batch(cmd, enterAfter(a, token))
}

// enterAfter presses enter after a prompt just typed into agent a: as in
// the queue, once the agent has taken the paste in as text.
func enterAfter(a *core.Tab, token string) tea.Cmd {
	return tea.Tick(core.EnterAfter, func(time.Time) tea.Msg { return promptEnterMsg{t: a, token: token} })
}

// promptEnter presses enter after a saved prompt, if the agent it was
// typed into still runs in t: restarted or switched, the program there
// now never had it.
func (m *Model) promptEnter(t *core.Tab, token string) {
	if m.machineOf(t).Core.Live(t) {
		m.do(core.PromptEnter{A: m.fleet.Ref(t), Token: token})
	}
}

// promptPicker is the list of saved prompts the prefix + l opens: type to
// find one, enter or its number to use it.
type promptPicker struct {
	input  textinput.Model
	cursor int
	// agent is who the prompt picked is typed into: the agent with the
	// keyboard when the list was opened.
	agent *core.Tab
}

func (m *Model) openPromptPicker() tea.Cmd {
	m.loadPrompts()
	in := newInput()
	in.Prompt = "prompt: "
	in.Placeholder = "type to filter…"
	in.Focus()
	m.dialog = &promptPicker{input: in, agent: m.CurAgent()}
	return nil
}

// matches are the indexes of the saved prompts matching what is typed,
// best first; with nothing typed, all of them in order.
func (d *promptPicker) matches(m *Model) []int {
	q := strings.ToLower(strings.TrimSpace(d.input.Value()))
	type hit struct{ i, score int }
	var hits []hit
	for i, p := range m.saved.list {
		if score, ok := fuzzy(q, strings.ToLower(p.Text)); ok {
			hits = append(hits, hit{i, score})
		}
	}
	sort.SliceStable(hits, func(a, b int) bool { return hits[a].score > hits[b].score })
	out := make([]int, len(hits))
	for n, h := range hits {
		out[n] = h.i
	}
	return out
}

func (d *promptPicker) key(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	hits := d.matches(m)
	k := msg.String()
	switch k {
	case "esc", "ctrl+c":
		m.dialog = nil
		return nil
	case "up", "ctrl+p", "ctrl+k", "shift+tab":
		d.cursor = max(d.cursor-1, 0)
		return nil
	case "down", "ctrl+j", "tab":
		d.cursor = min(d.cursor+1, max(len(hits)-1, 0))
		return nil
	case "shift+up", "shift+down":
		to := d.cursor - 1
		if k == "shift+down" {
			to = d.cursor + 1
		}
		switch {
		case d.filtered():
			// In the order they match in, not the list's own.
			m.toast("clear the filter to move a prompt")
		case d.cursor < len(hits) && to >= 0 && to < len(hits):
			d.cursor = m.movePrompt(d.cursor, to)
		}
		return nil
	case "ctrl+n":
		return m.openPromptEdit(-1, d.reopen)
	case "ctrl+e":
		if d.cursor < len(hits) {
			return m.openPromptEdit(hits[d.cursor], d.reopen)
		}
		return nil
	case "enter":
		if d.cursor < len(hits) {
			return d.use(m, hits[d.cursor])
		}
		if len(m.saved.list) == 0 {
			return m.openPromptEdit(-1, d.reopen)
		}
		return nil
	}
	// With nothing typed, a number picks the prompt it is shown with.
	if n, err := strconv.Atoi(k); err == nil && n >= 1 && d.input.Value() == "" {
		if n <= len(hits) {
			return d.use(m, hits[n-1])
		}
		return nil
	}
	var cmd tea.Cmd
	d.input, cmd = d.input.Update(m.typed(msg))
	d.cursor = 0
	return cmd
}

// filtered reports whether something is typed to find a prompt by.
func (d *promptPicker) filtered() bool { return strings.TrimSpace(d.input.Value()) != "" }

// use types saved prompt i into the picker's agent.
func (d *promptPicker) use(m *Model, i int) tea.Cmd {
	m.dialog = nil
	if d.agent == nil || !m.machineOf(d.agent).Core.Live(d.agent) {
		m.toast("no agent to type it into")
		return nil
	}
	return m.usePrompt(d.agent, m.saved.list[i])
}

// reopen is where the edit dialog goes back to: the list, as it was.
func (d *promptPicker) reopen(m *Model) tea.Cmd {
	m.loadPrompts()
	m.dialog = d
	return d.input.Focus()
}

func (d *promptPicker) view(m *Model, w, h int) string {
	sel := lipgloss.NewStyle().Foreground(lipgloss.Color("110")).Bold(true)
	lines := []string{d.input.View(), ""}
	if t := d.agent; t != nil {
		lines = []string{"For " + t.Owner().Name + " (" + m.machineOf(t.Owner()).Core.AgentLabel(t.Owner(), t) + ").", "", d.input.View(), ""}
	}
	hits := d.matches(m)
	switch {
	case len(m.saved.list) == 0:
		lines = append(lines, dim("  No saved prompts yet: ctrl+n saves one, such as"),
			dim("  \"commit, push and open a pull request\"."))
	case len(hits) == 0:
		lines = append(lines, dim("  no prompt matches"))
	}
	room := max(h-13, 3)
	top := max(0, d.cursor-room+1)
	lineW := max(w-12, 30)
	drag := rowDrag{list: rowsPicker, picker: d, prompts: slices.Clone(m.saved.list)}
	for n, i := range hits {
		if n < top || n >= top+room {
			continue
		}
		p := m.saved.list[i]
		num := "  "
		if n < 9 && d.input.Value() == "" {
			num = keyHint(strconv.Itoa(n+1)) + " "
		}
		line := num + promptMark(p) + " " + strings.Join(strings.Fields(p.Text), " ")
		line = ansi.Truncate(line, lineW, "…")
		if d.filtered() {
			lines = append(lines, m.onClick(cursorLine(n == d.cursor, line, sel), func(m *Model) tea.Cmd {
				d.cursor = n
				return d.key(m, keyMsg("enter"))
			}))
			continue
		}
		row := cursorLine(n == d.cursor, line, sel)
		if mark := m.dragMark(rowsPicker, n, 0, 1); mark != "" {
			row = mark + line
		}
		lines = append(lines, m.dragRow(drag, n, row))
	}
	move := m.keys("shift+↓", "move down", "shift+↑", "move up", "", "or drag")
	if d.filtered() {
		move = dim("clear the filter to move prompts")
	}
	lines = append(lines, "", "  "+m.dragNote(rowsPicker, "⏎ sent with enter   ✎ put in for you to send"), "",
		move, m.withMachineKey(m.keys("enter", "use", "", "1-9 pick", "ctrl+n", "new", "ctrl+e", "edit", "esc", "cancel")))
	return box("Saved prompts", lines, w)
}

// promptMark says whether a saved prompt is sent with enter, or put in.
func promptMark(p prompts.Prompt) string {
	if p.Enter {
		return "⏎"
	}
	return "✎"
}

// promptDialog writes a saved prompt, or changes one.
type promptDialog struct {
	// messageDialog's text box, so the two are written in alike.
	text messageDialog
	// editing is the index of the prompt changed, -1 for a new one, and
	// orig the prompt as it was, to find it again in the file.
	editing int
	orig    prompts.Prompt
	enter   bool
	err     string
	// back is where the dialog goes once done: the list it was opened
	// from.
	back func(*Model) tea.Cmd
}

// openPromptEdit opens saved prompt i to be changed, or with -1 a new
// one; back is called once it is saved or left.
func (m *Model) openPromptEdit(i int, back func(*Model) tea.Cmd) tea.Cmd {
	d := &promptDialog{editing: i, enter: true, back: back}
	d.text.input = newTextArea("what to type into the agent…", min(max(m.width-16, 30), 90))
	if i >= 0 && i < len(m.saved.list) {
		d.orig = m.saved.list[i]
		d.text.input.SetValue(d.orig.Text)
		d.enter = d.orig.Enter
	} else {
		d.editing = -1
	}
	d.text.fit(m)
	m.dialog = d
	return nil
}

func (d *promptDialog) key(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "ctrl+c":
		m.dialog = nil
		return d.back(m)
	case "tab", "shift+tab":
		d.enter = !d.enter
		return nil
	case "enter":
		text := strings.TrimSpace(d.text.input.Value())
		if text == "" {
			d.err = "the prompt is empty"
			return nil
		}
		// The file may have been changed by hand since it was read: it is
		// read again, and the prompt changed found in it, before it is
		// written. What is written here stays in the dialog meanwhile.
		p := prompts.Prompt{Text: text, Enter: d.enter}
		var at int
		if d.editing >= 0 {
			at = m.findPrompt(d.editing, d.orig)
		} else if m.loadPrompts() {
			at = len(m.saved.list)
		} else {
			at = -1
		}
		if at < 0 {
			d.err = "not saved: " + core.TildePath(prompts.Path(), core.HomeDir()) + " does not read, or has changed"
			return nil
		}
		if at < len(m.saved.list) {
			m.saved.list[at] = p
		} else {
			m.saved.list = append(m.saved.list, p)
		}
		m.savePrompts()
		m.saved.cursor = at
		m.dialog = nil
		return d.back(m)
	}
	var cmd tea.Cmd
	d.text.input, cmd = d.text.input.Update(m.typed(msg))
	d.text.fit(m)
	return cmd
}

func (d *promptDialog) view(m *Model, w, h int) string {
	lines := []string{d.text.input.View(), "",
		m.onClick(core.Checkbox(d.enter)+" press enter after it, to send it", func(*Model) tea.Cmd {
			d.enter = !d.enter
			return nil
		})}
	if !d.enter {
		lines = append(lines, dim("    else it is put in for you to change or send"))
	}
	lines = append(lines, "", dim("Kept in "+core.TildePath(prompts.Path(), core.HomeDir())+", for every repository."), "",
		m.keys("enter", "save", "", core.NewLineHint, "tab", "enter on/off", "esc", "cancel"))
	if d.err != "" {
		lines = append(lines, "", warn(d.err))
	}
	title := "New saved prompt"
	if d.editing >= 0 {
		title = "Saved prompt"
	}
	return box(title, lines, w)
}

// savedKey handles a key while F3 shows the saved prompts.
func (m *Model) savedKey(msg tea.KeyPressMsg) tea.Cmd {
	s := &m.saved
	k := msg.String()
	switch k {
	case "n", "a":
		return m.openPromptEdit(-1, backToSaved)
	}
	s.cursor = min(max(s.cursor, 0), max(len(s.list)-1, 0))
	i := s.cursor
	has := i < len(s.list)
	if at, ok := listJump(k, i, len(s.list)); ok {
		s.cursor = at
		return nil
	}
	switch k {
	case "up", "k":
		s.cursor = max(i-1, 0)
	case "down", "j":
		s.cursor = min(i+1, max(len(s.list)-1, 0))
	case "K", "shift+up":
		if has && i > 0 {
			s.cursor = m.movePrompt(i, i-1)
		}
	case "J", "shift+down":
		if has && i+1 < len(s.list) {
			s.cursor = m.movePrompt(i, i+1)
		}
	case "space", "x":
		if has {
			if i = m.findPrompt(i, s.list[i]); i >= 0 {
				s.list[i].Enter = !s.list[i].Enter
				s.cursor = i
				m.savePrompts()
			}
		}
	case "enter":
		if has {
			return m.usePrompt(m.CurAgent(), s.list[i])
		}
	case "e":
		if has {
			return m.openPromptEdit(i, backToSaved)
		}
	case "y", "c":
		if has {
			m.copyText(s.list[i].Text)
		}
	case "d", "delete", "backspace":
		if has {
			if i = m.findPrompt(i, s.list[i]); i >= 0 {
				s.list = append(s.list[:i:i], s.list[i+1:]...)
				s.cursor = min(i, max(len(s.list)-1, 0))
				m.savePrompts()
			}
		}
	}
	return nil
}

// backToSaved is where the edit dialog goes back to from F3: the saved
// prompts, with the keyboard.
func backToSaved(m *Model) tea.Cmd {
	m.loadPrompts()
	m.setFocus(core.FocusReview)
	return nil
}

// f3Views is the row over F3's list naming its views, the one shown lit,
// each a button for it, with how many messages of tab o are in it: orange
// when some that others wrote wait for the user.
func (m *Model) f3Views(o *core.Tab) string {
	sel := lipgloss.NewStyle().Foreground(accent).Bold(true)
	view := func(v f3View, name string) string {
		refs := f3Refs(o, v)
		count := ""
		if len(refs) > 0 {
			count = " " + strconv.Itoa(len(refs))
		}
		waits := v == f3Agents && slices.ContainsFunc(refs, func(r core.TaskRef) bool {
			return r.A != nil && !r.A.Messages[r.I].Auto
		})
		label := " " + name + count + " "
		switch {
		case v == m.f3:
			label = sel.Render("[" + name + count + "]")
		case waits:
			label = " " + name + warn(count) + " "
		}
		return m.onClick(label, func(m *Model) tea.Cmd {
			m.showF3(v)
			m.setFocus(core.FocusReview)
			return nil
		})
	}
	return " " + view(f3Mine, "my tasks") + dim(" · ") + view(f3Agents, "from agents") + dim(" · ") +
		view(f3Saved, "saved prompts") + "  " + keyHint("← →") + dim(" view")
}

// savedBody draws the saved prompts, w×h, for the panel's frame.
func (m *Model) savedBody(w, h int) []string {
	s := &m.saved
	textW := max(w-8, 10) // cursor, mark and margins
	sel := lipgloss.NewStyle().Foreground(accent).Bold(true)
	var o *core.Tab
	if a := m.CurAgent(); a != nil {
		o = a.Owner()
	}
	lines := []string{m.f3Views(o), ""}
	if len(s.list) == 0 {
		lines = append(lines, " "+dim("No saved prompts yet."), "",
			" "+dim("Keep what you type into agents again and again, such as"),
			" "+dim("\"commit, push and open a pull request\", and pick it here"),
			" "+dim("or with "+m.pk("p")+" instead of writing it out."))
	}
	s.cursor = min(max(s.cursor, 0), max(len(s.list)-1, 0))
	foot := []string{"",
		" " + m.dragNote(rowsSaved, "⏎ sent with enter   ✎ put in for you to send · "+core.TildePath(prompts.Path(), core.HomeDir())),
	}
	foot = append(foot, m.panelKeys(m.messagesKey, w, "↑↓", "choose", "enter", "use", " ", "enter on/off", "n", "new", "e", "edit", "y", "copy", "d", "delete", "J", "move down", "K", "move up", "", "or drag", "esc", "agent")...)
	room := max(h-len(foot), 1)
	cursorAt, cursorRows := 0, 0
	drag := rowDrag{list: rowsSaved, prompts: slices.Clone(s.list)}
	for i, p := range s.list {
		rows := wrapRows(p.Text, textW, core.MessageRows)
		if i == s.cursor {
			cursorAt = len(lines)
			rows = wrapLines(p.Text, textW, room)
			cursorRows = len(rows)
		}
		on := i == s.cursor && m.focus == core.FocusReview
		mark := "  "
		if on {
			mark = sel.Render("❯ ")
		}
		m.markRow(rowsSaved, i)
		box := m.onClick(promptMark(p), func(m *Model) tea.Cmd {
			m.saved.cursor = i
			return m.savedKey(keyMsg(" "))
		})
		for j, r := range rows {
			if on {
				r = sel.Render(r)
			}
			text := m.dragRow(drag, i, r)
			before, moving := "  ", m.dragMark(rowsSaved, i, j, len(rows))
			if j == 0 {
				before = mark
			}
			if moving != "" {
				before = moving
			}
			if j == 0 {
				lines = append(lines, before+box+" "+text)
			} else {
				lines = append(lines, before+"  "+text)
			}
		}
	}
	if cursorAt+cursorRows > room {
		lines = lines[min(cursorAt+cursorRows-room, len(lines)):]
	}
	body := fitLines(lines, w, room)
	for i := range foot {
		foot[i] = ansi.Truncate(foot[i], w, "…")
	}
	return append(body, foot...)
}
