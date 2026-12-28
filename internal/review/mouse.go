package review

import (
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// rect is a pane's place on screen, in terminal cells.
type rect struct{ x, y, w, h int }

// onFiles reports whether (x, y) is the file list's: all of its rect but,
// stacked, the row it shares with the diff, which holds the diff's title.
// Beside it, the column they share is the list's, its scrollbar.
func (l paneLayout) onFiles(x, y int) bool {
	return l.files.contains(x, y) && !(l.diff.y > l.files.y && l.diff.contains(x, y))
}

func (r rect) contains(x, y int) bool {
	return r.w > 0 && r.h > 0 && x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h
}

// contentRow maps a screen row to an index into the pane's *visible* rows,
// or -1 when the click landed on the border, the heading or the hint row.
// Every pane is drawn the same way — border, heading, content, hint, border
// — so this arithmetic holds for all of them; headerRows covers the one
// that also draws a column header.
func (r rect) contentRow(y, headerRows int) int {
	i := y - r.y - 2 - headerRows
	if i < 0 || i >= r.h-3-hintRows-headerRows {
		return -1
	}
	return i
}

// paneLayout is where every pane sits for the current mode and size. It
// exists so the geometry is worked out once: View draws from it and the
// mouse hit-tests against it, which is the only way a click can be trusted
// to land on the row it appears to be on.
type paneLayout struct {
	menu   rect
	files  rect
	diff   rect
	prConv rect
	// zoom is the single pane filling the window; which one it is follows
	// m.focus, the same way zoomedView renders it.
	zoom     rect
	overview rect
}

// menuRect is where the menu's items are in width W: inside the end
// columns that nerdr frames it with when embedded (see menuBar).
func (m Model) menuRect(W int) rect {
	if W > 2 {
		return rect{1, 0, W - 2, m.menuRows()}
	}
	return rect{0, 0, W, m.menuRows()}
}

// layout computes the panes for width W and height H.
func (m Model) layout(W, H int) paneLayout {
	var l paneLayout
	if m.nerdrDraws() {
		l.menu = m.menuRect(W)
		return l
	}
	if m.overview {
		l.overview = rect{0, 0, W, H}
		return l
	}
	l.menu = m.menuRect(W)

	if m.mode == modePRs {
		l.prConv = rect{0, m.menuRows(), W, H - m.statusRows() - m.menuRows()}
		return l
	}
	if m.zoomed {
		l.zoom = rect{0, m.menuRows(), W, H - m.statusRows() - m.menuRows()}
		return l
	}
	return m.embeddedLayout(W, H)
}

// listStart is the first visible item of a list of n (renderPane) that was
// scrolled to viewTop: there still, unless the cursor idx, when there is
// one, is out of view (see scrollTo) or the list ends before the pane does.
// Shared with the renderer so a click maps to the row that was actually
// drawn.
func listStart(viewTop, idx, innerH, n int) int {
	viewTop = clamp(viewTop, 0, max(0, n-innerH))
	if idx < 0 || n == 0 {
		return viewTop
	}
	return scrollTo(idx, viewTop, innerH)
}

// syncLists keeps where the file list and the worktrees' list are scrolled
// to, once a message has been handled: the next one's cursor moves within
// that view.
func (m *Model) syncLists() {
	W, H := m.width, m.height
	if W == 0 {
		W = 120
	}
	if H == 0 {
		H = 32
	}
	l := m.layout(W, H)
	innerH := 0
	switch {
	case l.overview.h > 0:
		m.ovViewTop = listStart(m.ovViewTop, m.ovCursor, max(l.overview.h-3-hintRows, 1), len(m.ovItems))
	case l.files.h > 0:
		innerH = max(l.files.h-3-hintRows-m.filesHeader(), 1)
	case l.zoom.h > 0 && m.focus == focusFiles:
		innerH = max(l.zoom.h-3-hintRows, 1)
	}
	if innerH > 0 {
		m.filesViewTop = listStart(m.filesViewTop, m.cursor, innerH, len(m.flatRows()))
	}
}

// wheelRows is how far one notch of the wheel moves, in rows.
const wheelRows = 3

// handleMouse routes a mouse event to the pane under the pointer: the wheel
// scrolls it without taking focus, a click gives it focus and puts its
// cursor on the row clicked, and in the diff marks the name clicked. Nothing
// is activated by a click — enter still does that, so a stray click cannot
// open a browser or start an agent — but for a name, or a place in a list,
// that was marked already: a second click goes to it.
func (m *Model) handleMouse(msg tea.MouseMsg) tea.Cmd {
	if m.filtering {
		return nil
	}
	W, H := m.width, m.height
	if W == 0 {
		W = 120
	}
	if H == 0 {
		H = 32
	}
	l := m.layout(W, H)

	ev := msg.Mouse()
	_, click := msg.(tea.MouseClickMsg)
	_, release := msg.(tea.MouseReleaseMsg)
	_, motion := msg.(tea.MouseMotionMsg)
	switch {
	case ev.Button == tea.MouseWheelUp:
		return m.wheel(l, ev.X, ev.Y, -wheelRows)
	case ev.Button == tea.MouseWheelDown:
		return m.wheel(l, ev.X, ev.Y, wheelRows)
	case release:
		m.dragging = scrollNone
		return m.endSelect()
	case motion && m.dragging != scrollNone:
		return m.dragScrollbar(m.dragging, m.dragRect, m.dragHeader, ev.Y)
	case motion && m.selecting:
		m.extendSelect(ev.Y)
	case ev.Button == tea.MouseLeft && click:
		m.dragging = scrollNone
		m.diffSel, m.selecting, m.pressedMarked = lineSpan{}, false, false
		if p, r, header := m.onScrollbar(l, ev.X, ev.Y); p != scrollNone {
			m.dragging, m.dragRect, m.dragHeader = p, r, header
			return m.dragScrollbar(p, r, header, ev.Y)
		}
		m.pressedMarked = m.onMarked(l, ev.X, ev.Y)
		cmd := m.click(l, ev.X, ev.Y)
		m.startSelect(l, ev.X, ev.Y)
		return cmd
	}
	return nil
}

func (m *Model) wheel(l paneLayout, x, y, delta int) tea.Cmd {
	switch {
	case l.overview.contains(x, y):
		m.ovCursor = clamp(m.ovCursor+delta, 0, max(0, len(m.ovItems)-1))

	case l.prConv.contains(x, y):
		m.scrollPRPane(delta)

	case l.zoom.contains(x, y):
		return m.scrollFocused(delta)

	case l.onFiles(x, y):
		return m.wheelFiles(delta)
	case l.diff.contains(x, y):
		m.scrollDiffTo(m.diffViewTop + delta)
	}
	return nil
}

// wheelFiles moves the file cursor delta rows by the wheel, and has the
// diff of the row it comes to read once it stays there. Against the end of
// the list it stays where it is: the read under way, or waited for, is
// left to come.
func (m *Model) wheelFiles(delta int) tea.Cmd {
	was, peeked := m.cursor, m.peek != nil
	m.moveCursor(delta)
	if m.cursor == was && !peeked {
		return nil
	}
	return m.loadDiffSettled()
}

// scrollFocused scrolls whichever pane is zoomed, since only one is shown.
func (m *Model) scrollFocused(delta int) tea.Cmd {
	switch m.focus {
	case focusFiles:
		return m.wheelFiles(delta)
	default:
		m.scrollDiffTo(m.diffViewTop + delta)
	}
	return nil
}

func (m *Model) click(l paneLayout, x, y int) tea.Cmd {
	switch {
	case l.menu.contains(x, y):
		// The menu's items, as menuBar draws them.
		at := l.menu.x
		modes := m.menuModes()
		for i, label := range m.menuShown(max(l.menu.w, 1)) {
			w := lipgloss.Width(label)
			if x >= at && x < at+w {
				return m.setMode(modes[i])
			}
			at += w
		}

	case l.overview.contains(x, y):
		// The row on screen, below the rows renderPane has scrolled past.
		if i := l.overview.contentRow(y, 0); i >= 0 && len(m.ovItems) > 0 {
			innerH := max(l.overview.h-3-hintRows, 1)
			if idx := listStart(m.ovViewTop, m.ovCursor, innerH, len(m.ovItems)) + i; idx < len(m.ovItems) {
				m.ovCursor = idx
			}
		}

	case l.zoom.contains(x, y):
		// The one pane drawn, as zoomedView draws it: with a heading row,
		// and no repository bar.
		i := l.zoom.contentRow(y, 0)
		if i < 0 {
			return nil
		}
		if m.focus == focusFiles {
			return m.clickFileRow(i, l.zoom.h-3-hintRows)
		}
		if line := m.diffView().lineAt(m.diffViewTop, i); line >= 0 {
			m.setDiffCursor(line)
		}

	case l.prConv.contains(x, y):
		if y == l.prConv.y+1 {
			// The heading: the line of F2's views.
			if v, ok := m.prViewAt(x - l.prConv.x - 1); ok {
				return m.SetPRView(v)
			}
			return nil
		}
		if i := l.prConv.contentRow(y, 0); i >= 0 {
			if s := prSplit(l.prConv.w); s > 0 && x-l.prConv.x-1 < s {
				// The left column, which does not scroll: only its button
				// does anything.
				if side := m.prSide(); i < len(side) && side[i].button {
					return openInBrowser(side[i].openURL)
				}
				return nil
			}
			row := m.prConvViewTop + i
			if rows, _ := m.prContent(); row < len(rows) && rows[row].button {
				return openInBrowser(rows[row].openURL)
			}
			m.selectConvRow(row)
		}

	case l.onFiles(x, y):
		// The hint row is drawn only while the list has the keyboard, and
		// each key on it is a button.
		if m.hasFocus(focusFiles) && y == l.files.y+l.files.h-2 {
			return m.clickFilesHint(x-l.files.x-1, l.files.w-2)
		}
		m.focus = focusFiles
		if y == l.files.y+1 && m.hasRepoBar() {
			if pin, ok := m.repoBarAt(l.files.w-2, x-l.files.x-1); ok {
				m.onRepoBar = true
				return m.ShowPin(pin)
			}
			return nil
		}
		m.onRepoBar = false
		if i := l.files.contentRow(y, m.filesHeader()); i >= 0 {
			return m.clickFileRow(i, l.files.h-3-hintRows-m.filesHeader())
		}
	case l.diff.contains(x, y):
		m.focus = focusDiff
		if i := l.diff.contentRow(y, m.diffHeader()); i >= 0 {
			if line := m.diffView().lineAt(m.diffViewTop, i); line >= 0 {
				m.setDiffCursor(line)
			}
		}
	}
	return nil
}

// clickFileRow puts the file cursor on row i of a file list innerH rows
// high, and shows the file.
func (m *Model) clickFileRow(i, innerH int) tea.Cmd {
	rows := m.flatRows()
	if len(rows) == 0 {
		if _, button := m.emptyFiles(); button >= 0 && i == button {
			return m.toggleBase()
		}
		return nil
	}
	idx := listStart(m.filesViewTop, m.cursor, innerH, len(rows)) + i
	if idx >= len(rows) {
		return nil
	}
	m.cursor = idx
	// Clicking outside the opened section leaves it, which drops its rows:
	// find the clicked row again in the tree without them.
	if m.peek != nil && !inPeekSection(rows, idx) {
		clicked := rows[idx].node
		m.clearPeek()
		for i, r := range m.flatRows() {
			if r.node.path == clicked.path && r.node.isDir == clicked.isDir {
				m.cursor = i
				m.filesViewTop += i - idx // the row stays under the pointer
				break
			}
		}
	}
	return m.loadDiff()
}

// selectConvRow puts the conversation cursor on the block containing row,
// so clicking anywhere inside a comment selects that comment.
func (m *Model) selectConvRow(row int) {
	_, entries := m.prContent()
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].row <= row {
			m.prConvCursor, m.prOnRepos = i, false
			return
		}
	}
}

// inPeekSection reports whether row idx of rows falls in the section that
// holds the file opened from a reference, which the tree lists first.
func inPeekSection(rows []flatRow, idx int) bool {
	if len(rows) == 0 || rows[0].node.path != "#"+sectionPeek {
		return false
	}
	for i := 1; i <= idx && i < len(rows); i++ {
		if rows[i].depth == 0 {
			return false
		}
	}
	return true
}

// clickFilesHint presses the key on the file list's hint row at column x,
// in a row w wide: a key cut off by the pane's edge isn't one.
func (m *Model) clickFilesHint(x, w int) tea.Cmd {
	at := 0
	for _, h := range m.filesHints() {
		end := at + lipgloss.Width(h)
		if end > w {
			break
		}
		if x >= at && x < end {
			switch h[0] {
			case '/':
				m.startFilter()
			case 't':
				return m.cycleFileList()
			case 'e':
				return m.explainFile()
			case 'E':
				return m.askExplain()
			case 'g':
				return m.openWalkthrough()
			case 'G':
				return m.askWalk(false)
			case 'L':
				return m.toggleSide()
			case 'R':
				return m.sendComments()
			}
			return nil
		}
		at = end + lipgloss.Width(hintSep)
	}
	return nil
}
