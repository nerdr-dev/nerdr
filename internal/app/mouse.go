package app

import (
	"encoding/base64"
	"os"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/review"
	"github.com/nerdr-dev/nerdr/internal/term"

	tea "charm.land/bubbletea/v2"
	"github.com/atotto/clipboard"
)

// The mouse: click a group or a tab to go to it, right-
// click one for what can be done to it, ? commands (or a right-click on
// the agent) for everything else, + for a new tab. Every dialog's keys are buttons, its lists can be clicked, and a
// click outside a menu closes it. The wheel scrolls whatever it is over;
// the rule between the agent and the review panel can be dragged.
//
// An agent that asks for the mouse (opencode does) gets what lands on it,
// in its own coordinates. For one that does not, the wheel scrolls back
// through its output and dragging selects text, which is copied when the
// button is let go — the terminal's own selection is still there with
// shift held.

// dragKind is what a held button is dragging.
type dragKind int

const (
	dragNone   dragKind = iota
	dragRule            // the rule between agent and review panel
	dragAgent           // a press passed to the pane with the keyboard; so is the rest
	dragSelect          // selecting text in the output of the pane with the keyboard
	dragReview          // a press in the review panel's dialog: a scrollbar may be dragged
	dragView            // the same in a view pane's panel (dragView)
	dragSide            // the sidebar's edge, setting its width
	dragPanes           // the divider between two panes
	dragText            // selecting text in a dialog
	dragRows            // a row of a list, to another place in it (rowdrag.go)
)

// mouseMode is which mouse reports the terminal is asked for.
type mouseMode int

const (
	mouseOff mouseMode = iota
	mouseCells
	mouseAll
)

// wantMouse is the reporting nerdr needs now: what the editor asks for
// while it is up, else every movement, for the tooltips and for what
// needAllMotion says wants it.
func (m *Model) wantMouse() mouseMode {
	if !m.mouseOn() {
		return mouseOff
	}
	if m.editor != nil {
		if m.editor.WantsAllMotion() {
			return mouseAll
		}
		return mouseCells
	}
	return mouseAll
}

// needAllMotion reports whether anything but the tooltips wants to hear
// of the pointer moving with no button held: a menu (to follow the
// pointer), or an agent that asked for it.
func (m *Model) needAllMotion() bool {
	if _, ok := m.dialog.(*menu); ok {
		return true
	}
	p := m.keyPane()
	return p != nil && p.WantsAllMotion()
}

func (m *Model) mouseOn() bool { return m.cfg().Mouse != nil && *m.cfg().Mouse }

// syncMouse notes the reports wantMouse says, for View to ask the
// terminal for.
func (m *Model) syncMouse() {
	m.mouse = m.wantMouse()
}

// teaMouse is the bubbletea mouse mode for mode.
func teaMouse(mode mouseMode) tea.MouseMode {
	switch mode {
	case mouseAll:
		return tea.MouseModeAllMotion
	case mouseCells:
		return tea.MouseModeCellMotion
	}
	return tea.MouseModeNone
}

func (m *Model) handleMouse(ev tea.MouseMsg) tea.Cmd {
	// Where the pointer is, for the tips and its shape: an event of any
	// kind says, a drag's too.
	m.hover.x, m.hover.y, m.hover.seen = ev.Mouse().X, ev.Mouse().Y, true
	if m.editor != nil {
		m.sendMouse(m.editor, ev, 0, 0)
		return nil
	}
	if m.drag != dragNone {
		return m.dragMouse(ev)
	}
	if isWheel(ev) && !m.wheelHeard() {
		m.quiet = true // the screen is as it was
		return nil
	}
	before := m.hover
	tip := m.hoverMouse(ev)
	h := m.hover
	noTip := !before.shown && !h.shown
	if plainMotion(ev) && !m.needAllMotion() {
		// A tip that is up follows the pointer, so only with none up does
		// the screen stay as it was.
		m.sameFrame = noTip && h.tip == before.tip && h.seq == before.seq
		return tip
	}
	m.wheelSkipped = false
	cmd := tea.Batch(tip, m.routeMouse(ev))
	if m.wheelSkipped && noTip {
		// A turn of the wheel held back by wheelStep changes nothing, and
		// is not drawn again: drawing takes time, and the turns that come
		// meanwhile would queue up behind it, each a step when its turn
		// came, long after the hand had stopped.
		m.quiet = true
	}
	return cmd
}

// routeMouse passes a mouse event on to what is under it.
func (m *Model) routeMouse(ev tea.MouseMsg) tea.Cmd {
	press := clicked(ev)
	if press && m.prefix {
		// A click puts the prefix hint away, unless it is on one of its
		// commands.
		if id := m.zoneAt(ev.Mouse().X, ev.Mouse().Y); id < 0 || id < m.hintZones {
			m.prefix, m.nav = false, false
		}
	}

	if m.dialog != nil {
		return m.inDialogView(func() tea.Cmd { return m.dialogMouse(ev) })
	}
	// The wheel over the bars steps through the groups and the tabs,
	// wherever on them it is.
	if isWheel(ev) && ev.Mouse().Y < m.tabRow() {
		if !m.wheelStep() {
			return nil
		}
		return m.stepGroup(wheelDir(ev))
	}
	if isWheel(ev) && ev.Mouse().Y < m.barRows() {
		if !m.wheelStep() {
			return nil
		}
		return m.stepTab(wheelDir(ev))
	}
	if isWheel(ev) && m.panelSkills() && ev.Mouse().X >= m.sideW() {
		// Anywhere on F4, the list's rows included, the wheel scrolls the
		// skill's text, as pgup and pgdown do.
		if m.panelDlg {
			m.skills.scroll = max(m.skills.scroll+3*wheelDir(ev), 0)
			return nil
		}
	}
	if press && ev.Mouse().Y >= m.barRows() && m.onSideEdge(ev.Mouse().X) {
		switch ev.Mouse().Button {
		case tea.MouseLeft:
			m.drag = dragSide
		case tea.MouseRight:
			// Back to as wide as the names need.
			m.sideWidth = 0
			m.saveLayout()
			return m.resize()
		}
		return nil
	}
	if id := m.zoneAt(ev.Mouse().X, ev.Mouse().Y); id >= 0 {
		return m.zoneFns[id](m, ev)
	}
	if ev.Mouse().Y < m.barRows() {
		return nil
	}
	if ev.Mouse().X < m.sideW() {
		return m.sideWheel(ev)
	}

	if m.global.shown && ev.Mouse().Y >= m.barRows() && ev.Mouse().X >= m.sideW() && ev.Mouse().X < m.sideW()+m.mainW() {
		return m.globalMouse(ev)
	}
	if m.panelDlg && ev.Mouse().Y >= m.barRows() && ev.Mouse().X >= m.sideW() && ev.Mouse().X < m.sideW()+m.mainW() {
		return m.dialogPanelMouse(ev)
	}
	area, x := m.areaAt(ev.Mouse().X)
	y := ev.Mouse().Y - m.barRows()
	switch area {
	case areaRule:
		if press && ev.Mouse().Button == tea.MouseLeft {
			m.drag = dragRule
		}
		return nil
	case areaSplit:
		_, r := m.sides()
		return m.sideMouse(r, ev, x, y)
	case areaRail:
		m.keyWheel(ev)
		return nil
	}
	l, _ := m.sides()
	return m.sideMouse(l, ev, x, y)
}

// sideMouse handles the mouse over tab t, at (x, y) in its area. Over a
// pane without the keyboard — of the tab of the split without it, or of
// this one — a click or the wheel gives it the keyboard first, and the
// pointer merely passing over it is ignored.
//
// On a pane's frame, or the panel above its agent, a click only gives the
// pane the keyboard.
func (m *Model) sideMouse(t *core.Tab, ev tea.MouseMsg, x, y int) tea.Cmd {
	if t == nil {
		return nil
	}
	if d, ok := m.dividerAt(t, x, y); ok && pressed(ev) && !isWheel(ev) {
		switch ev.Mouse().Button {
		case tea.MouseLeft:
			m.drag, m.dragTab, m.dragDiv = dragPanes, t, d
			if p, _, _, _ := m.paneAt(t, x, y); d.row && p == d.b {
				// The lower pane's edge has its name: a click there
				// goes to it too, as on any other.
				return m.goToPane(t, p)
			}
		case tea.MouseRight:
			m.evenDivider(t, d)
		}
		return nil
	}
	p, px, py, inside := m.paneAt(t, x, y)
	if p == nil {
		return nil
	}
	var cmd tea.Cmd
	if p.Kind == core.PaneView {
		// The panel's, frame and all, from the first click on.
		if t != m.Cur() || p != m.focused(t) || m.focus != core.FocusAgent {
			if !pressed(ev) {
				return nil
			}
			if t != m.Cur() {
				cmd = m.selectTab(m.fleet.TabIndex(t))
			}
			cmd = tea.Batch(cmd, m.focusPane(t, p))
		}
		return tea.Batch(cmd, m.viewMouse(t, p, ev, px+1, py+1))
	}
	if t != m.Cur() || p != m.focused(t) || m.focus != core.FocusAgent {
		if !pressed(ev) {
			return nil
		}
		if t != m.Cur() {
			cmd = m.selectTab(m.fleet.TabIndex(t))
		}
		cmd = tea.Batch(cmd, m.focusPane(t, p))
		if !isWheel(ev) || !inside {
			return cmd
		}
	}
	if !inside || m.program(p) == nil {
		return cmd
	}
	return tea.Batch(cmd, m.agentMouse(ev, px, py))
}

// dialogMouse handles the mouse while a dialog is open: its zones work, a
// wheel moves its cursor, and a click outside closes it when that loses
// nothing.
func (m *Model) dialogMouse(ev tea.MouseMsg) tea.Cmd {
	press := clicked(ev)
	switch d := m.dialog.(type) {
	case *summaryDialog:
		if press {
			m.dialog = nil // any key closes it, and so does any click
			return nil
		}
	case *closeTab:
		if d.hidden() {
			// Not drawn yet, so it has no zones: a click is one outside.
			if press {
				m.dialog = nil
			}
			return nil
		}
	}
	id := m.zoneAt(ev.Mouse().X, ev.Mouse().Y)
	switch {
	case ev.Mouse().Button == tea.MouseWheelUp:
		return m.dialog.key(m, keyMsg("up"))
	case ev.Mouse().Button == tea.MouseWheelDown:
		return m.dialog.key(m, keyMsg("down"))
	case id >= m.dialogZones:
		return m.zoneFns[id](m, ev)
	case press:
		switch m.dialog.(type) {
		case *wizard, *messageDialog, *renamer, *noteDialog, *commitDialog, *briefForm:
			// Holds something typed; esc it is.
		case *reviewDoneDialog:
			// Told of once: a stray click would lose it unread.
		default:
			if c, ok := m.dialog.(*confirm); ok && c.later != nil {
				c.later(m)
			}
			m.dialog = nil
		}
	}
	return nil
}

// dragMouse carries on what a press started, until the button is let go.
func (m *Model) dragMouse(ev tea.MouseMsg) tea.Cmd {
	release := released(ev)
	switch m.drag {
	case dragRule:
		if release {
			m.drag = dragNone
			return nil
		}
		bw := m.mainW()
		pct := ((m.sideW()+bw-ev.Mouse().X-1)*100 + bw/2) / max(bw, 1)
		pct = min(max(pct, 20), 80)
		width := &m.splitWidth
		if pct == *width {
			return nil
		}
		*width = pct
		return m.resize()

	case dragSide:
		if release {
			m.drag = dragNone
			m.saveLayout()
			return nil
		}
		return m.dragSideTo(ev.Mouse().X)

	case dragPanes:
		if release {
			m.drag, m.dragTab = dragNone, nil
			return nil
		}
		ax, _, _ := m.tabArea(m.dragTab)
		return m.dragDivider(m.dragTab, m.dragDiv, ev.Mouse().X-ax, ev.Mouse().Y-m.barRows())

	case dragAgent:
		if release {
			m.drag = dragNone
		}
		if t := m.Cur(); t != nil && m.screen(t) != nil {
			rx, ry, rw, rh := m.paneRect(t, m.focused(t))
			x := min(max(ev.Mouse().X-rx, 0), rw-1)
			y := min(max(ev.Mouse().Y-ry, 0), rh-1)
			m.sendMouse(m.screen(t), ev, x, y)
		}
		return nil

	case dragReview:
		if release {
			m.drag = dragNone
		}
		rx, ry := m.reviewXY(ev.Mouse().X, ev.Mouse().Y)
		ev = mouseAt(ev, rx, ry)
		rm, cmd := m.review.Update(ev)
		m.review = rm.(review.Model)
		return cmd

	case dragView:
		if release {
			m.drag = dragNone
		}
		p := m.dragView
		t := m.viewHome(p)
		if t == nil {
			m.drag = dragNone
			return nil
		}
		x, y := m.viewXY(t, p, ev.Mouse().X, ev.Mouse().Y)
		ev = mouseAt(ev, max(x, 0), y)
		return m.inView(t, p, func() tea.Cmd {
			rm, cmd := m.review.Update(ev)
			m.review = rm.(review.Model)
			return cmd
		})

	case dragText:
		m.dragText(ev)
		return nil

	case dragRows:
		return m.dragRowTo(ev)

	case dragSelect:
		t := m.Cur()
		if t == nil || m.screen(t) == nil || m.screen(t) != m.selPane {
			m.drag = dragNone
			return nil
		}
		p := m.screen(t)
		rx, ry, aw, ah := m.paneRect(t, m.focused(t))
		x := min(max(ev.Mouse().X-rx, 0), aw-1)
		y := ev.Mouse().Y - ry
		// Dragging past the top or bottom scrolls on.
		if y < 0 && m.scrolling {
			m.tl(t).scroll = min(m.tl(t).scroll+1, p.ScrollbackLen())
		} else if y >= ah && m.scrolling {
			m.tl(t).scroll = max(m.tl(t).scroll-1, 0)
		}
		y = min(max(y, 0), ah-1)
		m.sel.To = term.Point{Line: p.TopAt(m.shownScroll(t)) + y, Col: x}
		m.selShown = true
		if release {
			m.drag = dragNone
			m.copySelection(p)
		}
		return nil
	}
	m.drag = dragNone
	return nil
}

// agentMouse handles the mouse over the agent (or its shell), at (x, y)
// in the pane.
func (m *Model) agentMouse(ev tea.MouseMsg, x, y int) tea.Cmd {
	t := m.Cur()
	press := clicked(ev)
	var cmd tea.Cmd
	if press && m.focus != core.FocusAgent {
		m.setFocus(core.FocusAgent)
		cmd = m.resize()
	}
	if t == nil || m.screen(t) == nil {
		return cmd
	}
	p := m.screen(t)
	if press && p == m.selPane {
		m.selShown = false
	}
	// With shift held, a program that has the mouse still lets nerdr
	// select: that is how terminals do it.
	if !m.scrolling && !ev.Mouse().Mod.Contains(tea.ModShift) && m.sendMouse(p, ev, x, y) {
		if press {
			m.drag = dragAgent
		}
		return cmd
	}

	switch {
	case ev.Mouse().Button == tea.MouseWheelUp:
		m.wheelScroll(t, 3)
	case ev.Mouse().Button == tea.MouseWheelDown:
		m.wheelScroll(t, -3)
	case press && ev.Mouse().Button == tea.MouseLeft:
		pt := term.Point{Line: p.TopAt(m.shownScroll(t)) + y, Col: x}
		m.sel = term.Selection{From: pt, To: pt}
		m.selPane = p
		m.drag = dragSelect
	case press && ev.Mouse().Button == tea.MouseRight:
		cmd = tea.Batch(cmd, m.openPalette())
	}
	return cmd
}

// wheelScroll scrolls the tab's output by n lines (up when positive). A
// program on the alternate screen has no scrollback: it gets the arrow
// keys, as terminals do for the wheel there.
func (m *Model) wheelScroll(t *core.Tab, n int) {
	p := m.screen(t)
	sb := p.ScrollbackLen()
	if sb == 0 {
		if p.AltScreen() {
			k := "\x1b[A"
			if n < 0 {
				k, n = "\x1b[B", -n
			}
			for range n {
				p.Input([]byte(k))
			}
		}
		return
	}
	m.tl(t).scroll = min(max(m.tl(t).scroll+n, 0), sb)
	m.scrolling = m.tl(t).scroll > 0
}

// shownScroll is how far back the tab is shown.
func (m *Model) shownScroll(t *core.Tab) int {
	if m.scrolling && t == m.Cur() {
		return m.tl(t).scroll
	}
	return 0
}

// copySelection puts the selected text on the clipboard: through the
// terminal (OSC 52, which reaches the clipboard of the machine in front of
// you over SSH and through tmux), and the local clipboard's own way too
// where there is one.
func (m *Model) copySelection(p core.Program) {
	if c, ok := p.(*term.Copy); ok && m.someScreens() != nil {
		m.copyFromCopy(c)
	} else {
		m.copyText(selectedText(p, m.sel))
	}
	if p == m.selPane {
		m.selShown = false
	}
}

// copyFromCopy is copySelection from the copy of a screen of core's in
// another process: lines it does not have, scrolled past, are asked of
// core, and the text is copied when they come (selectionMsg), the TUI
// waiting for nothing meanwhile.
func (m *Model) copyFromCopy(c *term.Copy) {
	sel := m.sel
	screens := m.someScreens()
	from, to := sel.From.Line, sel.To.Line
	if to < from {
		from, to = to, from
	}
	var mu sync.Mutex
	asked := false
	var now *string
	c.RowsLater(from, to, func(first int, rows [][]term.Cell) {
		text := term.SelectedText(first, rows, sel)
		mu.Lock()
		later := asked
		if !later {
			now = &text
		}
		mu.Unlock()
		if later {
			screens.Tell(selectionMsg{text: text, whole: rows != nil})
		}
	})
	mu.Lock()
	asked = true
	got := now
	mu.Unlock()
	if got != nil {
		m.copyText(*got)
	}
}

// someScreens is a machine's copies of its core's screens, nil when no
// machine's are copies: what tells the TUI of a selection read later, of
// whichever machine.
func (m *Model) someScreens() *core.ScreenClient {
	for _, mc := range m.fleet.Machines() {
		if mc.Screens != nil {
			return mc.Screens
		}
	}
	return nil
}

// selectionMsg is the text chosen in a copy of a screen, once the lines
// asked for have come; whole is unset when they did not.
type selectionMsg struct {
	text  string
	whole bool
}

// copyText puts text on the clipboard, as copySelection does.
func (m *Model) copyText(text string) {
	if text == "" {
		return
	}
	n := core.Plural(utf8.RuneCountInString(text), "character")
	if toClipboard(text) {
		m.toast("copied " + n)
		return
	}
	// Only the terminal can put it there, and many (GNOME Terminal,
	// Terminal.app) leave OSC 52 alone, so do not claim it got there.
	m.toast("sent " + n + " to the terminal's clipboard; if it is not there, install xclip, xsel or wl-clipboard")
}

// copyWindow is how soon after the user clicked in or typed to a
// program its OSC 52 is put on the clipboard. The clipboard keeps what it
// got as long as ever.
const copyWindow = term.CopyWindow

// sendMouse passes ev, at (x, y) in p, to p, and reports whether p takes
// the mouse, as SendMouse. A button pressed or let go that p is told of
// is noted, for checkCopied: an agent that has the mouse selects and
// copies itself. One it takes the mouse for but is not told of (a release
// in X10 mode, say) is not.
func (m *Model) sendMouse(p core.Program, ev tea.MouseMsg, x, y int) bool {
	pe := paneMouse(ev, x, y)
	// Timed before it is sent: the program may copy before SendMouse is
	// back.
	now := time.Now()
	told := term.IsClick(pe) && p.ReportsMouse(pe)
	if !p.SendMouse(pe) {
		return false
	}
	if told {
		m.clicks.Note(p, now)
	}
	return true
}

// checkCopied puts on the clipboard what a program has copied with OSC 52
// — what is selected in an agent that has the mouse, or its own copy
// command — but only from the program with the keyboard, and only just
// after the user clicked in it or typed to it: a copy is theirs to make.
// Any program can print OSC 52 (an agent, one in a sandbox among them, or
// a file it shows), and what is put on the clipboard unasked is what the
// user pastes next, into a shell perhaps. Moving the mouse over a program
// is not asking, nor is focus alone. The rest is let go.
func (m *Model) checkCopied() {
	var from core.Program
	if m.editor != nil {
		from = m.editor
	} else if m.dialog == nil {
		from = m.keyPane()
	}
	var panes []core.Program
	if m.editor != nil {
		panes = append(panes, m.editor)
	}
	for _, t := range m.fleet.Tabs() {
		for _, p := range t.Panes() {
			panes = append(panes, m.program(p))
		}
	}
	for _, p := range panes {
		if p == nil {
			continue
		}
		text, at := p.TakeCopiedAt()
		if text == "" {
			continue
		}
		// A click passed to it or keys typed to it — not to what has the
		// keyboard now — must have come before the copy: input after one
		// made unasked does not make it asked.
		clicked := m.clicks.To(p, at, copyWindow)
		typed := m.router != nil && m.router.TypedTo(p, at, copyWindow)
		if p == from && (typed || clicked) {
			m.copyText(text)
			continue
		}
		core.Debugf("osc 52: %d bytes from a program not asked to copy, not put on the clipboard", len(text))
	}
}

// toClipboard is how copyText reaches the clipboard, and reports whether
// it reached the local clipboard as well as the terminal's; tests put their
// own. Without xclip, xsel or wl-copy on Linux there is no local one.
var toClipboard = func(text string) bool {
	_, _ = os.Stdout.WriteString("\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(text)) + "\x07")
	if os.Getenv("SSH_CONNECTION") != "" || clipboard.Unsupported {
		return false
	}
	go func() { _ = clipboard.WriteAll(text) }()
	return true
}

// screenArea is a part of the body.
type screenArea int

const (
	areaAgent screenArea = iota // the agent, or the left of the split
	areaRule
	areaSplit // the right of the split
	areaRail  // the key panel, and the column before it
)

// areaAt is the part of the body at column x of the screen, and x within
// it. Left of the body, over the sidebar, it is the agent's, at its edge.
func (m *Model) areaAt(x int) (screenArea, int) {
	x = max(x-m.sideW(), 0)
	if mw := m.mainW(); x >= mw && m.railShown() {
		return areaRail, x - mw
	}
	switch {
	case m.splitShown():
		lw, _ := m.splitWidths()
		switch {
		case x < lw:
			return areaAgent, x
		case x == lw:
			return areaRule, 0
		}
		return areaSplit, x - lw - 1
	}
	return areaAgent, x
}

// agentWidth is the columns of the active tab's area, its frame included.
func (m *Model) agentWidth() int {
	w, _ := m.agentArea()
	return w
}

// wheelGap is the least time between two tabs or groups the wheel steps
// to. A wheel that spins on, or a trackpad still gliding — which macOS
// may send on to a window the pointer is over, nerdr's in the background
// too — reports far more often, and each step is a whole tab switch: they
// would pile up and go on long after the hand has stopped.
const wheelGap = 80 * time.Millisecond

// wheelStep reports whether the wheel may step to another tab or group
// now, and if so counts the step. The gap is from when the step was
// drawn (see View), not from when it began: a step can take longer than
// wheelGap to draw, and the turns that queued up meanwhile would each be
// a step of their own, going on long after the wheel has stopped.
func (m *Model) wheelStep() bool {
	now := time.Now()
	if now.Sub(m.lastWheelStep) < wheelGap {
		m.wheelSkipped = true
		return false
	}
	m.lastWheelStep, m.wheelStepped = now, true
	return true
}

// wheelQuiet is how long the wheel must be still, after nerdr gets the
// focus back, before it is heard again.
const wheelQuiet = 250 * time.Millisecond

// wheelHeard reports whether a turn of the wheel counts. Not while nerdr
// is in the background — macOS sends the wheel on to the window under the
// pointer whichever has the focus — and, once it has the focus again, not
// until the wheel has been still a moment: what is still coming then is a
// glide begun elsewhere, not a hand on nerdr.
func (m *Model) wheelHeard() bool {
	now := time.Now()
	last := m.lastWheel
	m.lastWheel = now
	if m.blurred {
		return false
	}
	if m.wheelHeld {
		if now.Sub(last) < wheelQuiet {
			return false
		}
		m.wheelHeld = false
	}
	return true
}

func isWheel(ev tea.MouseMsg) bool {
	_, ok := ev.(tea.MouseWheelMsg)
	return ok
}

// clicked reports whether ev is a button pressed.
func clicked(ev tea.MouseMsg) bool {
	_, ok := ev.(tea.MouseClickMsg)
	return ok
}

// leftClick reports whether ev is the left button pressed.
func leftClick(ev tea.MouseMsg) bool {
	return clicked(ev) && ev.Mouse().Button == tea.MouseLeft
}

// pressed reports whether ev is a button pressed or the wheel turned.
func pressed(ev tea.MouseMsg) bool { return clicked(ev) || isWheel(ev) }

// released reports whether ev is a button let go.
func released(ev tea.MouseMsg) bool {
	_, ok := ev.(tea.MouseReleaseMsg)
	return ok
}

// moved reports whether ev is the pointer moving, a button held or not.
func moved(ev tea.MouseMsg) bool {
	_, ok := ev.(tea.MouseMotionMsg)
	return ok
}

// mouseAt is ev at (x, y).
func mouseAt(ev tea.MouseMsg, x, y int) tea.MouseMsg {
	switch e := ev.(type) {
	case tea.MouseClickMsg:
		e.X, e.Y = x, y
		return e
	case tea.MouseReleaseMsg:
		e.X, e.Y = x, y
		return e
	case tea.MouseWheelMsg:
		e.X, e.Y = x, y
		return e
	case tea.MouseMotionMsg:
		e.X, e.Y = x, y
		return e
	}
	return ev
}

func wheelDir(ev tea.MouseMsg) int {
	if ev.Mouse().Button == tea.MouseWheelUp || ev.Mouse().Button == tea.MouseWheelLeft {
		return -1
	}
	return 1
}

// paneMouse is ev for a pane, at (x, y) in it.
func paneMouse(ev tea.MouseMsg, x, y int) term.MouseEvent {
	mouse := ev.Mouse()
	out := term.MouseEvent{
		Button: mouse.Button,
		X:      x, Y: y,
		Shift: mouse.Mod.Contains(tea.ModShift), Alt: mouse.Mod.Contains(tea.ModAlt), Ctrl: mouse.Mod.Contains(tea.ModCtrl),
	}
	switch {
	case released(ev):
		out.Kind = term.MouseRelease
	case moved(ev):
		out.Kind = term.MouseMotion
	}
	return out
}

// The helpers dialogs draw clickable things with.

// onClick is a zone that runs fn when clicked with the left button.
func (m *Model) onClick(s string, fn func(m *Model) tea.Cmd) string {
	return m.zone(s, func(m *Model, ev tea.MouseMsg) tea.Cmd {
		if leftClick(ev) {
			return fn(m)
		}
		return nil
	})
}

// press is a click that does what key k does in the open dialog.
func press(k string) func(m *Model) tea.Cmd {
	return func(m *Model) tea.Cmd {
		if m.dialog == nil {
			return nil
		}
		return m.dialog.key(m, keyMsg(k))
	}
}

// keys draws a dialog's row of keys, "enter continue · esc cancel", each
// a button for its key. The pairs are key, what it does; a key of "" is a
// note that is only text (alt+enter is no use as a button).
func (m *Model) keys(pairs ...string) string {
	var out string
	for i := 0; i+1 < len(pairs); i += 2 {
		if out != "" {
			out += dim(" · ")
		}
		k, what := pairs[i], pairs[i+1]
		if k == "" {
			out += dim(what)
			continue
		}
		label := k
		if k == " " {
			label = "space"
		}
		out += m.onClick(keyHint(label)+" "+dim(what), press(k))
	}
	return out
}

// button is key k's hint followed by what it does, a button for it.
func (m *Model) button(k, what string) string {
	return m.onClick(keyHint(k)+" "+what, press(k))
}
