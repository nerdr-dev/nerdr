package app

import (
	"image/color"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nerdr-dev/nerdr/internal/core"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// A tab is a worktree, and it can have several panes working in it side by
// side: its own agent, which it starts with, and any number of terminals,
// other agents and code reviews of an agent's work. A new one goes last,
// and they can be moved along; its own agent stays first. With more than one, each frame names its
// pane, with its agent's light: the tab's light in the tab list is the
// one of them that most wants a look.
//
// The panes are shown as columns, each in its frame. When there are more
// than the tab has room for at pane_min_width columns each, the columns
// are split in two, one pane over the other, from the right, where each
// half gets pane_min_height rows; pane_stack off, they never are. When
// that is not room enough either, the ones used
// longest ago are folded into a row over the others (shown "minimised"),
// and the one the keyboard is in is always shown. A pane can be minimised
// by hand too; a click on it in the row, or the keyboard going to it,
// brings it back. The row is there only while a pane is in it.
//
// A review pane reviews the agent of the pane it was opened from: the
// findings go back to that agent, which is what it is for. Its other
// agents are tabs of their own as far as running them goes (started,
// read off the screen and sent messages as a tab's agent is), but are not
// in the tab list: they belong to the tab, and go with it. They are kept
// with it, and resumed when nerdr starts again. Terminals are not: what
// runs in them stops with nerdr.

// rowShown reports whether t has the row over its panes: while one of
// them is minimised, there to be brought back.
func (m *Model) rowShown(t *core.Tab) bool {
	return len(m.paneCols(t)) < len(t.Panes())
}

// rowH is the rows the pane row takes over t's panes.
func (m *Model) rowH(t *core.Tab) int {
	if m.rowShown(t) {
		return 1
	}
	return 0
}

// paneDiv is a divider between t's panes: the one between two columns, or
// with row the one between the two panes of a column.
type paneDiv struct {
	a, b *core.PaneTab // the top panes of the columns, or the upper and the lower
	row  bool
	off  int // how far from the edge of a the press on it was
}

// dividerAt is the divider between t's panes at (x, y) of its area: the
// column between two of theirs, or the frame either side of it; or the
// edges of two panes where they meet, one over the other. The upper edge
// of a view pane is its own.
func (m *Model) dividerAt(t *core.Tab, x, y int) (paneDiv, bool) {
	_, _, ah := m.tabArea(t)
	if y < m.rowH(t) || y >= ah {
		return paneDiv{}, false
	}
	y -= m.rowH(t)
	cols := m.paneCols(t)
	tops := topPanes(cols)
	for i := 0; i+1 < len(tops); i++ {
		if gap := tops[i].X + tops[i].W; x >= gap-1 && x <= gap+1 {
			return paneDiv{a: tops[i].P, b: tops[i+1].P, off: x - gap}, true
		}
	}
	for i := 0; i+1 < len(cols); i++ {
		a, b := cols[i], cols[i+1]
		if a.X != b.X || x < a.X || x >= a.X+a.W {
			continue
		}
		if y == b.Y-1 || y == b.Y && b.P.Kind != core.PaneView {
			return paneDiv{a: a.P, b: b.P, row: true, off: y - b.Y}, true
		}
	}
	return paneDiv{}, false
}

// dragDivider moves divider d of t's to (x, y) of its area: the two
// columns, or panes, either side of it share their room anew, and the
// others keep theirs.
func (m *Model) dragDivider(t *core.Tab, d paneDiv, x, y int) tea.Cmd {
	cols := m.paneCols(t)
	find := func(p *core.PaneTab) int {
		return slices.IndexFunc(cols, func(c paneCol) bool { return c.P == p })
	}
	i, j := find(d.a), find(d.b)
	if i < 0 || j < 0 {
		return nil
	}
	a, b := cols[i], cols[j]
	if d.row {
		if a.X != b.X {
			return nil // no longer one over the other
		}
		both := a.H + b.H
		h := min(max(y-m.rowH(t)-d.off-a.Y, core.PaneMinShareH), both-core.PaneMinShareH)
		if h == a.H {
			return nil
		}
		m.pl(a.P).tall = float64(h) / float64(both)
		m.resizePanes()
		return nil
	}
	both := a.W + b.W
	w := min(max(x-d.off-a.X, core.PaneMinShare), both-core.PaneMinShare)
	if w == a.W || a.X == b.X {
		return nil
	}
	for _, c := range cols {
		switch c.X {
		case a.X:
			m.pl(c.P).weight = float64(w)
		case b.X:
			m.pl(c.P).weight = float64(both - w)
		default:
			m.pl(c.P).weight = float64(c.W)
		}
	}
	m.resizePanes()
	return nil
}

// evenDivider has the panes either side of divider d of t's share the
// room evenly again: all the columns, or the two panes of one.
func (m *Model) evenDivider(t *core.Tab, d paneDiv) {
	if d.row {
		m.pl(d.a).tall = 0
	} else {
		for _, p := range t.Panes() {
			m.pl(p).weight = 0
		}
	}
	m.resizePanes()
}

// paneShown reports whether p, one of t's panes, is on screen when t is.
func (m *Model) paneShown(t *core.Tab, p *core.PaneTab) bool {
	for _, c := range m.paneCols(t) {
		if c.P == p {
			return true
		}
	}
	return false
}

// tabArea is where tab t is drawn, its panes and their row: the column it
// starts at, and its width and height. A tab not on screen is given the
// active tab's, where it appears when gone to.
func (m *Model) tabArea(t *core.Tab) (x, w, h int) {
	aw, ah := m.agentArea()
	x = m.agentX()
	if t != nil && m.splitShown() && t == m.split {
		lw, rw := m.splitWidths()
		x, aw = m.sideW()+lw+1, rw
		if m.splitLeft {
			x, aw = m.sideW(), lw
		}
	}
	return x, aw, ah
}

// paneTop is the rows above the program in pane p, inside its frame of
// w×h: an agent's task panel, a review's state and keys.
func (m *Model) paneTop(p *core.PaneTab, w, h int) int {
	switch {
	case p.Kind == core.PaneAgent:
		return len(m.taskRows(p.A, w, h))
	case p.Kind == core.PaneReview && p.A != nil:
		return reviewerHeadRows
	}
	return 0
}

// paneRect is where the program in t's pane p is drawn on the screen: its
// top-left corner and its size. One not on screen is given the size it
// would have in place of the pane with the keyboard.
func (m *Model) paneRect(t *core.Tab, p *core.PaneTab) (x, y, w, h int) {
	ax, _, _ := m.tabArea(t)
	cols := m.paneCols(t)
	c := cols[0]
	if i := slices.IndexFunc(cols, func(o paneCol) bool { return o.P == p }); i >= 0 {
		c = cols[i]
	} else if i := slices.IndexFunc(cols, func(o paneCol) bool { return o.P == m.focused(t) }); i >= 0 {
		c = cols[i]
	}
	iw, ih := max(c.W-2, 1), max(c.H-2, 1)
	top := m.paneTop(p, iw, ih)
	return ax + c.X + 1, m.barRows() + m.rowH(t) + c.Y + 1 + top, iw, max(ih-top, 1)
}

// paneSize is the size of the program in agent a's pane.
func (m *Model) paneSize(a *core.Tab) (int, int) {
	o := a.Owner()
	p := a.PaneOf()
	if p == nil {
		p = m.focused(o)
	}
	_, _, w, h := m.paneRect(o, p)
	return w, h
}

// shellSize is the size of the terminal in t's pane p: a column narrower
// than the pane, so the end of a long prompt and the cursor at it are not
// against the frame, nor cut off where the terminal draws a character
// (an icon in the prompt) wider than nerdr counts it.
func (m *Model) shellSize(t *core.Tab, p *core.PaneTab) (int, int) {
	_, _, w, h := m.paneRect(t, p)
	return max(w-core.ShellMargin, 1), h
}

// focusPane gives p, one of t's panes, the keyboard: it is shown, and
// counts as used now.
func (m *Model) focusPane(t *core.Tab, p *core.PaneTab) tea.Cmd {
	if m.tl(t).on != p {
		m.scrolling = false
		m.tl(t).scroll = 0
	}
	m.tl(t).on = p
	m.pl(p).small = false
	m.pl(p).used = time.Now()
	var seen tea.Cmd
	if a := p.A; a != nil && p.Kind != core.PaneShell {
		seen = m.do(core.SeeAgent{A: m.fleet.Ref(a)})
	}
	m.setFocus(core.FocusAgent)
	m.focusTerms(t)
	return tea.Batch(seen, m.resize())
}

// focusTerms tells t's programs which of them has the keyboard, for those
// that draw it (a cursor, a focus ring).
func (m *Model) focusTerms(t *core.Tab) {
	f := m.focused(t)
	for _, p := range t.Panes() {
		if pr := m.program(p); pr != nil {
			pr.Focus(p == f && t == m.Cur() && !m.blurred)
		}
	}
}

// paneClosed is p taken out of t's panes by core: the keyboard goes to the
// one used last when p had it, mostly the one it was opened from.
func (m *Model) paneClosed(t *core.Tab, p core.PaneRef) {
	if m.reviewPick != nil && m.reviewPick.pane != nil && m.fleet.PaneRef(m.reviewPick.pane) == p {
		m.reviewPick = nil // the model was being picked in it
	}
	for q := range m.paneLooks {
		if m.fleet.PaneRef(q) == p {
			delete(m.paneLooks, q)
		}
	}
	if on := m.tl(t).on; on != nil && m.fleet.PaneRef(on) == p {
		var next *core.PaneTab
		for _, q := range t.Panes() {
			if next == nil || m.pl(q).used.After(m.pl(next).used) {
				next = q
			}
		}
		m.tl(t).on = next
		m.pl(next).used = time.Now()
		m.pl(next).small = false
		m.scrolling = false
		m.tl(t).scroll = 0
	}
	m.focusTerms(t)
	m.resizePanes()
}

// minimisePane folds p into the row, the keyboard going to the next pane
// shown; the tab's last pane shown stays.
func (m *Model) minimisePane(t *core.Tab, p *core.PaneTab) tea.Cmd {
	if m.pl(p).small {
		return m.focusPane(t, p)
	}
	var other *core.PaneTab
	for _, c := range m.paneCols(t) {
		if c.P != p {
			other = c.P
		}
	}
	if other == nil {
		for _, q := range t.Panes() {
			if q != p && !m.pl(q).small {
				other = q
			}
		}
	}
	if other == nil {
		m.toast("the last pane shown stays · " + m.pk("t t") + " opens a terminal beside it")
		return nil
	}
	m.pl(p).small = true
	if m.focused(t) == p {
		return m.focusPane(t, other)
	}
	return m.resize()
}

// showAllPanes brings back the panes of the active tab minimised by hand.
// Those there is no room for stay in the row, which it says.
func (m *Model) showAllPanes() tea.Cmd {
	t := m.Cur()
	if t == nil {
		return nil
	}
	for _, p := range t.Panes() {
		m.pl(p).small = false
	}
	if n := len(t.Panes()) - len(m.paneCols(t)); n > 0 {
		m.toast("no room for " + strconv.Itoa(n) + " more: the panes used longest ago stay minimised")
	}
	return m.resize()
}

// askClosePane closes the pane with the keyboard, asking first when an
// agent in it is at work or a terminal has a foreground command.
func (m *Model) askClosePane() tea.Cmd {
	t := m.Cur()
	if t == nil {
		return nil
	}
	p := m.focused(t)
	if pr := m.program(p); p.Kind == core.PaneShell && pr != nil && pr.Busy() {
		m.dialog = &confirm{
			title:     "Stop the process and close the terminal?",
			lines:     []string{"A process is still running in this terminal."},
			defaultNo: true,
			yesLabel:  "Stop and close", noLabel: "Cancel",
			yes: func(m *Model) tea.Cmd {
				if m.fleet.TabIndex(t) < 0 || !slices.Contains(t.Panes(), p) {
					return nil
				}
				return m.do(core.ClosePane{P: m.fleet.PaneRef(p)})
			},
		}
		return nil
	}
	if p.Kind == core.PaneShell || p.A == nil || !p.A.Light.AtWork() || p == t.OwnPane() {
		return m.do(core.ClosePane{P: m.fleet.PaneRef(p)})
	}
	m.dialog = &confirm{
		title: "Stop " + m.machineOf(t).Core.PaneName(t, p) + "?",
		lines: []string{closeLine(p.A)},
		yes: func(m *Model) tea.Cmd {
			if m.fleet.TabIndex(t) < 0 || !slices.Contains(t.Panes(), p) {
				return nil
			}
			return m.do(core.ClosePane{P: m.fleet.PaneRef(p)})
		},
	}
	return nil
}

// openNewAgent offers the agents on PATH to start beside the active tab's,
// in the same worktree.
func (m *Model) openNewAgent() tea.Cmd {
	t := m.Cur()
	if t == nil {
		return nil
	}
	var items []menuItem
	for _, k := range m.machineOf(t).Core.Available() {
		items = append(items, menuItem{label: string(k), key: strconv.Itoa(len(items) + 1),
			run: func(m *Model) tea.Cmd { return m.do(core.NewAgent{T: m.fleet.Ref(t), Kind: k}) }})
	}
	if len(items) == 0 {
		m.toast("no agent on PATH")
		return nil
	}
	items = append([]menuItem{{label: "A new conversation in " + filepath.Base(t.Dir) + ", beside " + string(t.Agent)}}, items...)
	m.dialog = &menu{title: "New agent in " + t.Name, items: items, x: m.width / 3, y: m.height / 3, hi: 1}
	return nil
}

// paneRow is the row over t's panes, w wide: how many are minimised, and
// each of them with its light, to be brought back, set off from the row as
// chips with □ on them, red when its agent waits for you; and the buttons
// for new panes on the right, if the frame in the top right corner has no
// room for them. The panes shown are named in their frames.
func (m *Model) paneRow(t *core.Tab, w int) string {
	bar := lipgloss.NewStyle().Background(tabBarBg)
	cols := m.paneCols(t)
	var small []*core.PaneTab
	for _, p := range t.Panes() {
		if !slices.ContainsFunc(cols, func(c paneCol) bool { return c.P == p }) {
			small = append(small, p)
		}
	}
	var items []barItem
	for _, p := range small {
		s, ok := p.Status()
		bg := minChipBg
		if ok && s == core.StBlocked {
			bg = minChipWaitBg
		}
		st := lipgloss.NewStyle().Background(bg).Foreground(lipgloss.Color("255")).Bold(true)
		tip := m.machineOf(t).Core.PaneName(t, p) + " · minimised"
		part := st.Render(" ")
		switch {
		case ok:
			part += m.lightTip(s, bg, "") + st.Render(" ")
		case p.Kind == core.PaneShell:
			part += lipgloss.NewStyle().Background(bg).Foreground(lipgloss.Color("114")).Render("$") + st.Render(" ")
		}
		part += st.Render(m.machineOf(t).Core.PaneName(t, p)+" ") + minChipIcon(bg)
		part = m.tip(part, tip+" · click: go there · right-click: more · middle-click: close")
		items = append(items, barItem{st: s, s: m.zone(part, func(m *Model, ev tea.MouseMsg) tea.Cmd { return m.paneMouse(t, p, ev) })})
	}
	if m.paneBars == nil {
		m.paneBars = map[*core.Tab]*barRow{}
	}
	row := m.paneBars[t]
	if row == nil {
		row = &barRow{}
		m.paneBars[t] = row
	}
	right := ""
	if m.mouseOn() && m.btnsOut {
		right = m.newPaneButtons(t, tabBarBg)
	}
	head := bar.Foreground(lipgloss.Color("250")).Render(" " + strconv.Itoa(len(small)) + " minimised: ")
	if w-lipgloss.Width(right)-lipgloss.Width(head) < 30 {
		head = "" // the panes themselves need the room
	}
	left := head + m.scrollBar(items, 0, row, w-lipgloss.Width(right)-lipgloss.Width(head), "pane", func(m *Model, i int) tea.Cmd {
		if i < len(small) {
			return m.goToPane(t, small[i])
		}
		return nil
	})
	return joinBar(left, right, w, bar)
}

// newPaneButtons are the buttons that open a terminal, an agent or a code
// review in a new pane, and the code changes or the plugins in the
// panel's pane, last, on background bg.
func (m *Model) newPaneButtons(t *core.Tab, bg color.Color) string {
	st := lipgloss.NewStyle().Background(bg).Foreground(lipgloss.Color("81")).Bold(true)
	sp := lipgloss.NewStyle().Background(bg).Render(" ")
	btn := func(label, keys, tip string, run func(m *Model) tea.Cmd) string {
		return m.tip(m.onClick(st.Render("+"+label), func(m *Model) tea.Cmd {
			if m.fleet.TabIndex(t) >= 0 && t != m.Cur() {
				m.selectTab(m.fleet.TabIndex(t))
			}
			return run(m)
		}), tip+" · "+m.pk(keys))
	}
	return btn("terminal", "t t", "A terminal in the worktree, in a new pane", func(m *Model) tea.Cmd { return m.newShell() }) + sp +
		btn("agent", "t a", "Another agent in the same worktree, in a new conversation", (*Model).openNewAgent) + sp +
		btn("review", "t r", "A second agent reviews the work of the agent whose pane has the keyboard", (*Model).newReviewPane) + sp +
		btn("tester", "t e", m.testerTip(t), (*Model).startTester) + sp +
		btn("changes", "t c", "The code changes in a new pane, with a file and diff of its own; F1 alone is a dialog", func(m *Model) tea.Cmd { return m.newView(core.ViewChanges) }) + sp +
		btn("plugins", "t p", "The plugins in a new pane, with a plugin of its own", func(m *Model) tea.Cmd { return m.newView(core.ViewPlugins) }) + sp
}

// goToPane goes to tab t and gives its pane p the keyboard.
func (m *Model) goToPane(t *core.Tab, p *core.PaneTab) tea.Cmd {
	var cmd tea.Cmd
	if i := m.fleet.TabIndex(t); i >= 0 && t != m.Cur() {
		cmd = m.selectTab(i)
	}
	return tea.Batch(cmd, m.focusPane(t, p))
}

// goToAgent goes to agent a, a tab's own or another in one of its panes:
// its tab, with its pane given the keyboard.
func (m *Model) goToAgent(a *core.Tab) tea.Cmd {
	o := a.Owner()
	m.asksAgain(a)
	p := a.PaneOf()
	if p == nil {
		return m.selectTab(m.fleet.TabIndex(o))
	}
	return m.goToPane(o, p)
}

// paneMouse handles the mouse on pane p in t's row: a click goes to it, a
// middle click closes it, a right click shows what can be done to it.
func (m *Model) paneMouse(t *core.Tab, p *core.PaneTab, ev tea.MouseMsg) tea.Cmd {
	if !clicked(ev) {
		return nil
	}
	switch ev.Mouse().Button {
	case tea.MouseLeft:
		return m.goToPane(t, p)
	case tea.MouseMiddle:
		return tea.Batch(m.goToPane(t, p), m.askClosePane())
	case tea.MouseRight:
		cmd := m.goToPane(t, p)
		m.openPaneMenu(t, p, ev.Mouse().X, ev.Mouse().Y+1)
		return cmd
	}
	return nil
}

// openPaneMenu shows what can be done to pane p of t's, at (x, y).
func (m *Model) openPaneMenu(t *core.Tab, p *core.PaneTab, x, y int) {
	small := "Minimise"
	if m.pl(p).small {
		small = "Show"
	}
	items := []menuItem{
		{label: m.machineOf(t).Core.PaneName(t, p)},
		{label: small, key: "t m", run: func(m *Model) tea.Cmd { return m.minimisePane(t, p) }},
		{label: "Close", key: "t x", run: func(m *Model) tea.Cmd { return m.askClosePane() }},
		{label: "New panes"},
		{label: "Terminal", key: "t t", run: func(m *Model) tea.Cmd { return m.newShell() }},
		{label: "Agent…", key: "t a", run: func(m *Model) tea.Cmd { return m.openNewAgent() }},
		{label: "Code review", key: "t r", run: func(m *Model) tea.Cmd { return m.newReviewPane() }, off: m.commandOff("t r")},
		{label: "Tester", key: "t e", run: func(m *Model) tea.Cmd { return m.startTester() }, off: m.commandOff("t e")},
	}
	if p == t.OwnPane() {
		items[2].off = "the tab's first agent stays as long as the tab"
	}
	m.dialog = &menu{title: "Pane", items: items, x: x, y: y, hi: 1}
}

// paneEnd is the buttons at the right of pane p's frame, room wide at
// most: minimise and close, but on a tab's only pane; and those for new
// panes on the pane in the top right corner, where they fit.
func (m *Model) paneEnd(t *core.Tab, p *core.PaneTab, room int) string {
	if !m.mouseOn() {
		return ""
	}
	if len(t.Panes()) == 1 {
		return m.newPaneButtons(t, lipgloss.NoColor{})
	}
	ctl := m.paneControls(t, p)
	if tops := topPanes(m.paneCols(t)); tops[len(tops)-1].P == p {
		// the buttons for new panes, where they fit beside − and ×; else
		// in the row over the panes, while there is one
		if b := m.newPaneButtons(t, lipgloss.NoColor{}) + " " + ctl; lipgloss.Width(b) <= room {
			return b
		}
		m.btnsOut = true
	}
	return ctl
}

// paneControls are pane p's − and ×, for minimise and close; no × on the
// tab's own pane.
func (m *Model) paneControls(t *core.Tab, p *core.PaneTab) string {
	out := ""
	st := lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	out += m.tip(m.onClick(st.Render("−"), func(m *Model) tea.Cmd { return m.minimisePane(t, p) }), "Minimise · "+m.pk("t m"))
	if p != t.OwnPane() {
		out += " " + m.tip(m.onClick(st.Render("×"), func(m *Model) tea.Cmd {
			cmd := m.goToPane(t, p)
			return tea.Batch(cmd, m.askClosePane())
		}), "Close · "+m.pk("t x"))
	}
	return out
}

// tabLines draws tab t into a w×h area: the row of its minimised panes
// when it has any, and the panes shown, each in its frame.
func (m *Model) tabLines(t *core.Tab, w, h int) []string {
	if t == nil {
		return framed(m.paneLines(nil, nil, w-2, h-2), w, h, "", m.focus == core.FocusAgent)
	}
	if mc := m.machineOf(t); mc != nil && grey(mc) {
		return m.greyLines(mc, w, h)
	}
	if !m.rowShown(t) {
		m.btnsOut = false
		return m.tabBody(t, w, h)
	}
	// The panes first: the row has the buttons that do not fit in them.
	m.btnsOut = false
	body := m.tabBody(t, w, h-1)
	return append([]string{m.paneRow(t, w)}, body...)
}

// tabBody is tab t's panes, w×ch, under the row over them: side by side,
// and in a column split in two one over the other.
func (m *Model) tabBody(t *core.Tab, w, ch int) []string {
	cols := m.paneCols(t)
	var body []string
	for i := 0; i < len(cols); i++ {
		c := cols[i]
		var lines []string
		if i+1 < len(cols) && cols[i+1].X == c.X {
			lines = m.paneColumn(t, c.P, c.W, c.H)
			i++
		}
		lines = append(lines, m.paneColumn(t, cols[i].P, c.W, ch-len(lines))...)
		if body == nil {
			body = lines
			continue
		}
		body = besides(body, " ", lines)
	}
	return body
}

// paneColumn draws t's pane p in its frame, w×h.
func (m *Model) paneColumn(t *core.Tab, p *core.PaneTab, w, h int) []string {
	if p.Kind == core.PaneView {
		return m.viewLines(t, p, w, h) // framed by the panel itself
	}
	title := m.paneTitle(t, p)
	active := m.focus == core.FocusAgent && t == m.Cur() && p == m.focused(t)
	iw, ih := w-2, h-2
	var body []string
	switch p.Kind {
	case core.PaneAgent:
		body = m.taskLines(p.A, iw, ih)
		body = append(body, m.paneLines(t, p, iw, max(ih-len(body), 1))...)
	case core.PaneReview:
		body = m.reviewPaneLines(t, p, iw, ih)
	default:
		body = m.paneLines(t, p, iw, ih)
	}
	end := m.paneEnd(t, p, endRoom(title, w))
	return framedEnd(body, w, h, withModel(title, p, endRoom(title, w)-lipgloss.Width(end)), end, active)
}

// endRoom is what the top edge of a frame w wide, titled title, has for
// the buttons at its right.
func endRoom(title string, w int) int {
	if title == "" {
		return w - 6
	}
	return w - lipgloss.Width(title) - 8
}

// paneTitle is the name in pane p's frame: none on a tab's only pane.
func (m *Model) paneTitle(t *core.Tab, p *core.PaneTab) string {
	title := ""
	if one := len(t.Panes()) == 1; !one || m.splitShown() {
		title = m.machineOf(t).Core.PaneName(t, p)
		if s, ok := p.Status(); ok {
			title = m.tip(light(s), statusTip(s)) + " " + title
		}
		if m.splitShown() && one {
			title += dim(" · " + t.Name)
		}
	}
	return title
}

// minModelW is the least of a model's name worth showing, in columns.
const minModelW = 8

// withModel is title, of pane p's frame, with the model its agent runs
// after the agent's name: "1:copilot · GPT-6.3 Astra". It takes at most
// room more columns, cut short in less, and is left out where next to
// nothing of it would show: the buttons in the frame go first.
func withModel(title string, p *core.PaneTab, room int) string {
	if title == "" || p.A == nil {
		return title
	}
	model, kind := p.A.ModelName(), string(p.A.Agent)
	if p.Kind == core.PaneReview && p.Of != nil && p.Of.Review != nil && p.Of.Review.Name(p.A) != kind {
		return title // two of a kind: their names tell the models already
	}
	const sep = " · "
	room -= lipgloss.Width(sep)
	before, after, ok := strings.Cut(title, kind)
	if !ok || model == "" || room < min(minModelW, lipgloss.Width(model)) {
		return title
	}
	return before + kind + dim(sep+ansi.Truncate(model, room, "…")) + after
}

// paneLines draws the program in t's pane p into a w×h area: its agent or
// its terminal. Only the pane with the keyboard shows a cursor and can be
// scrolled back.
func (m *Model) paneLines(t *core.Tab, p *core.PaneTab, w, h int) []string {
	if t == nil {
		msg := []string{"", "  No tabs open.", "", "  Press " + keyHint(m.cfg().Prefix) + " then " + keyHint(m.shownKeys("c")) + " (or enter) to start one,",
			"  or click " + m.onClick(buttonStyle.Render(" + new tab "), (*Model).openWizard) + "."}
		return fitLines(msg, w, h)
	}
	a := p.A
	if p.Kind != core.PaneShell && (a == nil || !a.HasProgram()) {
		msg := []string{""}
		switch {
		case a == nil:
		case a.Err != "":
			// Wrapped, not cut: why a sandboxed agent was not started
			// is long, and the paths in it are what to fix, so broken
			// at spaces only, unless one is wider than the pane.
			msg = []string{""}
			for _, l := range wrapText(a.Err, max(w-4, 10)) {
				msg = append(msg, "  "+warn(l))
			}
			msg = append(msg, "", "  "+keyHint("r")+" / enter: try again   "+
				keyHint(m.cfg().Prefix)+" "+keyHint(m.shownKeys("x"))+": close the tab")
		default:
			msg = []string{"", "  Starting " + string(a.Agent) + " in " + a.Dir + " …"}
		}
		return fitLines(msg, w, h)
	}
	tp := m.program(p)
	if tp == nil {
		return fitLines(nil, w, h)
	}
	keys := t == m.Cur() && p == m.focused(t)
	scrolling := keys && m.scrolling
	scroll := 0
	if scrolling {
		scroll = m.tl(t).scroll
	}
	lines := fitLines(m.drawPane(tp, scroll, keys && m.focus == core.FocusAgent && !m.scrolling && m.dialog == nil), w, h)
	if p.Kind != core.PaneShell && a.Light == core.StExited {
		note := " " + string(a.Agent) + " has exited"
		if a.Err != "" {
			note += " (" + a.Err + ")"
		}
		note += " — enter / r / click: start it again, continuing the conversation"
		if p == t.OwnPane() {
			note += "   " + m.pk("x") + ": close tab "
		} else {
			note += "   " + m.pk("t x") + ": close the pane "
		}
		lines[h-1] = m.onClick(lipgloss.NewStyle().Background(lipgloss.Color("52")).Foreground(lipgloss.Color("231")).
			Render(padTo(ansi.Truncate(note, w, "…"), w)), func(m *Model) tea.Cmd { return m.restart(a) })
	}
	if scrolling {
		n := tp.ScrollbackLen()
		note := " scrollback " + strconv.Itoa(m.tl(t).scroll) + "/" + strconv.Itoa(n) + " · ↑↓ pgup pgdn g G wheel · q or click here: back "
		if tp.AltScreen() {
			// It keeps no scrollback for nerdr: the keys scroll it.
			note = " scrolling " + m.machineOf(t).Core.PaneName(t, p) + "'s own screen · ↑↓ pgup pgdn wheel · q or click here: back "
		}
		lines[0] = m.onClick(lipgloss.NewStyle().Background(lipgloss.Color("24")).Foreground(lipgloss.Color("231")).
			Render(padTo(ansi.Truncate(note, w, "…"), w)), func(m *Model) tea.Cmd {
			m.scrollKey(keyMsg("q"))
			return nil
		})
	}
	return lines
}

// paneAt is the pane of t's at column x and row y of its area, and
// whether (x, y) is on its program rather than its frame or the rows
// above it, with (x, y) then in the program.
func (m *Model) paneAt(t *core.Tab, x, y int) (p *core.PaneTab, px, py int, inside bool) {
	ax, _, _ := m.tabArea(t)
	if y < m.rowH(t) {
		return nil, 0, 0, false
	}
	for _, c := range m.paneCols(t) {
		if cy := y - m.rowH(t); x >= c.X && x < c.X+c.W && cy >= c.Y && cy < c.Y+c.H {
			p = c.P
		}
	}
	if p == nil {
		return nil, 0, 0, false
	}
	rx, ry, rw, rh := m.paneRect(t, p)
	px, py = x+ax-rx, y+m.barRows()-ry
	return p, px, py, px >= 0 && py >= 0 && px < rw && py < rh
}

// cycleFocus moves the keyboard on: to the next pane of the active tab
// shown, then to the split's other tab or the review panel, and round.
func (m *Model) cycleFocus() tea.Cmd {
	t := m.Cur()
	if t == nil {
		return nil
	}
	ps := t.Panes()
	if m.focus == core.FocusReview {
		return m.focusPane(t, ps[0])
	}
	// Every pane, the minimised ones too, which are shown as they get it.
	i := slices.Index(ps, m.focused(t))
	switch {
	case i+1 < len(ps):
		return m.focusPane(t, ps[i+1])
	case m.splitTab() != nil && m.splitShown():
		return m.selectTab(m.fleet.TabIndex(m.splitTab()))
	}
	return m.focusPane(t, ps[0])
}

// closeLine is what closing the pane of a, at work, costs.
func closeLine(a *core.Tab) string {
	if a.Light == core.StBackground {
		return string(a.Agent) + " has a process running in the background. Closing its pane stops it."
	}
	return string(a.Agent) + " is working. Closing its pane stops it mid-turn."
}

// stepPane moves the keyboard to the pane d along from the one with it,
// round past the ends; minimised ones are gone to too, and shown.
func (m *Model) stepPane(d int) core.Cmd {
	t := m.Cur()
	if t == nil {
		return nil
	}
	ps := t.Panes()
	i := slices.Index(ps, m.focused(t))
	m.fleet.Bump()
	return toCore(m.focusPane(t, ps[(i+d+len(ps))%len(ps)]))
}

// movePane moves the pane with the keyboard d places along, to the left
// for d < 0; not past the ends. The tab's own agent stays first.
func (m *Model) movePane(d int) core.Cmd {
	t := m.Cur()
	if t == nil {
		return nil
	}
	ps := t.Panes()
	i := slices.Index(ps, m.focused(t))
	if i == 0 {
		m.machineOf(t).Core.Toast(m.machineOf(t).Core.AgentLabel(t, t) + " is the tab's first agent: it stays first")
		return nil
	}
	j := i + d
	if j < 1 || j >= len(ps) {
		return nil
	}
	return toCore(m.do(core.MovePane{P: m.fleet.PaneRef(ps[i]), By: d}))
}

// newShell opens a terminal in the active tab's worktree, in a pane of
// its own, last.
func (m *Model) newShell() tea.Cmd {
	t := m.Cur()
	if t == nil {
		return nil
	}
	return m.do(core.NewShell{T: m.fleet.Ref(t)})
}

// paneCols are the panes of t shown: the one with the keyboard, and as
// many of the others not minimised as there is room for, those used last
// first. They are in the order of the tab's panes, down each column and
// then the next. The columns split in two are the last ones, so the tab's
// own agent keeps its full height the longest.
func (m *Model) paneCols(t *core.Tab) []paneCol {
	_, w, h := m.tabArea(t)
	mc := &m.machineOf(t).Core
	ps := t.Panes()
	f := m.focused(t)
	open := []*core.PaneTab{f}
	for _, p := range ps {
		if p != f && !m.pl(p).small {
			open = append(open, p)
		}
	}
	slices.SortStableFunc(open[1:], func(a, b *core.PaneTab) int { return m.pl(b).used.Compare(m.pl(a).used) })
	nc := min(len(open), max((w+1)/(mc.PaneMinW()+1), 1)) // columns
	// The row over the panes takes one of the rows, when it is there.
	fits := func(h int) int {
		if mc.PaneStack() && h >= 2*mc.PaneMinH() {
			return min(len(open), 2*nc)
		}
		return nc
	}
	n := fits(h)
	if n < len(ps) {
		h--
		n = fits(h)
	}
	h = max(h, 3)
	var shown []*core.PaneTab
	for _, p := range ps {
		if slices.Contains(open[:n], p) {
			shown = append(shown, p)
		}
	}
	// The panes of each column: one, or two in the last n-nc.
	var cols [][]*core.PaneTab
	for i := range nc {
		k := 1
		if i >= nc-(n-nc) {
			k = 2
		}
		cols = append(cols, shown[:k])
		shown = shown[k:]
	}
	// The room left by the columns between them, shared by weight; each
	// at least PaneMinShare wide. One of no weight yet, new since a
	// divider was dragged, counts as the average of the others.
	weights := make([]float64, nc)
	sum, set := 0.0, 0
	for i, col := range cols {
		for _, p := range col {
			weights[i] = max(weights[i], m.pl(p).weight)
		}
		if weights[i] > 0 {
			sum += weights[i]
			set++
		}
	}
	even := 1.0
	if set > 0 {
		even = sum / float64(set)
	}
	for i := range weights {
		if weights[i] == 0 {
			weights[i] = even
			sum += even
		}
	}
	room := w - (nc - 1)
	var out []paneCol
	x := 0
	for i, col := range cols {
		left := nc - 1 - i // columns after this one
		cw := int(float64(room)*weights[i]/sum + 0.5)
		cw = min(max(cw, core.PaneMinShare), w-x-left*(core.PaneMinShare+1))
		if left == 0 {
			cw = w - x
		}
		if len(col) == 2 {
			tall := m.pl(col[0]).tall
			if tall == 0 {
				tall = 0.5
			}
			top := min(max(int(float64(h)*tall+0.5), core.PaneMinShareH), h-core.PaneMinShareH)
			out = append(out, paneCol{P: col[0], X: x, W: cw, H: top},
				paneCol{P: col[1], X: x, Y: top, W: cw, H: h - top})
		} else {
			out = append(out, paneCol{P: col[0], X: x, W: cw, H: h})
		}
		x += cw + 1
	}
	return out
}

// paneCol is one pane on screen: where it is in the tab's area, under the
// row over the panes, and its size, its frame included.
type paneCol struct {
	P          *core.PaneTab
	X, Y, W, H int
}

// topPanes are the panes at the top of their columns, one for each.
func topPanes(cols []paneCol) []paneCol {
	var out []paneCol
	for _, c := range cols {
		if c.Y == 0 {
			out = append(out, c)
		}
	}
	return out
}

// Cur is the active tab, or nil when there are none.
func (m *Model) Cur() *core.Tab {
	if m.Active < 0 || m.Active >= len(m.fleet.Tabs()) {
		return nil
	}
	return m.fleet.Tabs()[m.Active]
}

// CurAgent is the agent the keyboard is with, or the one it is nearest
// to: the active tab's focused pane's agent, its own otherwise.
func (m *Model) CurAgent() *core.Tab {
	t := m.Cur()
	if t == nil {
		return nil
	}
	if a := m.focused(t).Agent(); a != nil {
		return a
	}
	return t
}

// minChipBg is the background of a minimised pane in the row over the
// panes: lighter than the row, so it stands out as a thing put away.
var minChipBg = lipgloss.Color("238")

// minChipWaitBg is minChipBg for one whose agent waits for you.
var minChipWaitBg = lipgloss.Color("88")

// minChipIcon is the □ on a minimised pane's chip, that brings it back.
func minChipIcon(bg color.Color) string {
	return lipgloss.NewStyle().Background(bg).Foreground(lipgloss.Color("81")).Bold(true).Render("□ ")
}
