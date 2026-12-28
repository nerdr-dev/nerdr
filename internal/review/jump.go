package review

// jump.go holds following a reference from the diff to where it leads, the
// file opened when that is outside the change, and the way back.

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// peekTarget names a file being viewed outside the normal changed-file tree.
type peekTarget struct {
	file string
}

// jumpState is a saved diff-pane position, pushed before jumping to a
// reference so "u" can return to exactly where the user was.
type jumpState struct {
	cursor   int
	file     string // the cursor's file, by which its row is found again
	peek     *peekTarget
	diffMode diffMode
	place    diffPlace
}

// diffPlace is where the diff's cursor, view and marked name are, by the
// cursor's line of the file: the rows above it may be others once the diff
// is read again, as notes opened close and comments come.
type diffPlace struct {
	row    int // the cursor's row, for one that is no line of the file
	line   lineKey
	offset int // the screen rows from the view's top to the cursor
	name   nameMark
}

// lineKey is a line of the file before the change (removed) or after it,
// by its number; the zero one is none.
type lineKey struct {
	n       int
	removed bool
}

func keyOf(lines []diffLine, i int) lineKey {
	switch {
	case i < 0 || i >= len(lines) || !isCode(lines[i]):
		return lineKey{}
	case lines[i].kind == '-':
		return lineKey{lines[i].oldLine, true}
	}
	return lineKey{n: lines[i].newLine}
}

// rowOfKey is the row of lines that k is on, or else.
func rowOfKey(lines []diffLine, k lineKey, or int) int {
	if k.n > 0 {
		for i := range lines {
			if keyOf(lines, i) == k {
				return i
			}
		}
	}
	return or
}

// rowOfOld is the row of lines that line n of the file before the change
// is on, or else the nearest above it that is shown; ok is false with none.
func rowOfOld(lines []diffLine, n int) (row int, ok bool) {
	for i, dl := range lines {
		if isCode(dl) && dl.oldLine > 0 && (dl.oldLine <= n || !ok) {
			row, ok = i, true
		}
	}
	return row, ok
}

// diffPlace is the diff's place now.
func (m *Model) diffPlace() diffPlace {
	p := diffPlace{row: m.diffCursor, line: keyOf(m.diffLines, m.diffCursor)}
	p.offset = m.diffView().rowOf(m.diffCursor) - m.diffViewTop
	p.name, _ = m.marked()
	return p
}

// setDiffPlace goes back to p, in the diff's lines as they are now.
func (m *Model) setDiffPlace(p diffPlace) {
	row := clamp(rowOfKey(m.diffLines, p.line, p.row), 0, max(0, len(m.diffLines)-1))
	v := m.diffView()
	m.diffViewTop = clamp(v.rowOf(row)-p.offset, 0, v.maxTop())
	m.setDiffCursor(row)
	m.markedName = p.name
	m.markedName.line = row
}

// jumpToSelected goes to the place of the list row under the diff cursor
// (see listPlaces). It reports whether the cursor was on one, and returns
// the command loading what it goes to.
func (m *Model) jumpToSelected() (tea.Cmd, bool) {
	if m.diffCursor < 0 || m.diffCursor >= len(m.diffLines) {
		return nil, false
	}
	dl := m.diffLines[m.diffCursor]
	if dl.refFile == "" {
		return nil, false
	}
	return m.goTo(dl.refFile, dl.refLine, dl.refWord), true
}

// openWhyDetail opens the full rationale of the ✎ line under the diff
// cursor under the line in the diff, or closes it there again. Reports
// whether the cursor was on one.
func (m *Model) openWhyDetail() bool {
	idx := clamp(m.diffCursor, 0, max(0, len(m.diffLines)-1))
	if idx < 0 || idx >= len(m.diffLines) {
		return false
	}
	dl := m.diffLines[idx]
	if dl.kind != 'w' || dl.whyDetail == "" {
		return false
	}
	m.toggleWhyInline(idx)
	return true
}

// toggleWhyInline opens the rationale of the ✎ line at idx under it in the
// diff, or closes it when it is open.
func (m *Model) toggleWhyInline(idx int) {
	end := idx + 1
	for end < len(m.diffLines) && m.diffLines[end].whyMore {
		end++
	}
	if end > idx+1 {
		m.diffLines = append(m.diffLines[:idx+1], m.diffLines[end:]...)
		return
	}
	w := max(m.diffInnerWidth()-6, 20)
	var more []diffLine
	for _, para := range strings.Split(m.diffLines[idx].whyDetail, "\n") {
		if strings.TrimSpace(para) == "" {
			more = append(more, diffLine{kind: 'w', whyMore: true})
			continue
		}
		for _, l := range wrapText(para, w, 0) {
			more = append(more, diffLine{kind: 'w', whyMore: true, text: "    " + l})
		}
	}
	m.diffLines = append(m.diffLines[:idx+1], append(more, m.diffLines[idx+1:]...)...)
}

// jumpTo navigates to file at line: selecting it in the changed-file tree
// (switching to the full-file view so the target line is guaranteed
// visible) if it's one of the changed files, otherwise opening a
// read-only "peek" of its current worktree content.
// The cursor goes to line once the file has loaded.
func (m *Model) jumpTo(file string, line int) tea.Cmd {
	// A file peeked at before goes first, and its row with it, or the rows
	// of the tree would be counted with it.
	m.clearPeek()
	if idx, ok := m.rowForFile(file); ok {
		m.cursor = idx
		m.diffMode = diffModeNewFull
	} else {
		m.peek = &peekTarget{file: file}
		// Rebuild so the tree carries the peek row, and put the file-pane
		// cursor on it: otherwise the tree keeps marking the file jumped
		// from while the diff pane shows a different one.
		m.rebuildTree(file)
	}
	cmd := m.loadDiff()
	m.diffAim = &diffAim{line: max(line, 1)}
	return cmd
}

// clearPeek leaves the peeked file, dropping its row from the tree so the
// cursor can't sit on a row that no longer exists.
func (m *Model) clearPeek() {
	if m.peek == nil {
		return
	}
	m.peek = nil
	m.rebuildTree("")
}

// stepOffPeek is clearPeek for a move from where the cursor is: the peeked
// file stood above the tree, so the move counts from before its first row.
func (m *Model) stepOffPeek() {
	if m.peek != nil {
		m.clearPeek()
		m.cursor = -1
	}
}

// diffRowForLine returns the index in m.diffLines whose tracked "new" line
// number matches line — not simply line-1, since the currently loaded diff
// (a synthetic full-file diff, in diffModeNewFull) has header/hunk rows
// ahead of the actual content, which a raw index would land inside of.
// Falls back to the closest earlier line if there's no exact match.
func (m *Model) diffRowForLine(line int) int {
	best := 0
	for i, dl := range m.diffLines {
		if dl.newLine == line {
			return i
		}
		if dl.newLine > 0 && dl.newLine < line {
			best = i
		}
	}
	return best
}

// currentNewLine is the line number in the current file that the diff
// cursor sits on, or 0 when there is none to name — the cursor is on a
// header, a place listed, or the file pane has focus and no line has been
// picked out yet. Rows without a line of their own (an ✎ rationale, a
// reference list) belong to the line below them, so it searches forward.
func (m *Model) currentNewLine() int {
	for i := m.diffCursor; i >= 0 && i < len(m.diffLines); i++ {
		if n := m.diffLines[i].newLine; n > 0 {
			return n
		}
	}
	return 0
}

// rowForFile returns the flat-tree row index of path, expanding any
// collapsed ancestor directories so it becomes visible.
func (m *Model) rowForFile(path string) (int, bool) {
	found := false
	for _, f := range m.files {
		if f.Path == path {
			found = true
			break
		}
	}
	if !found {
		return 0, false
	}
	m.expandAncestors(path)
	for i, r := range m.flatRows() {
		if !r.node.isDir && r.node.path == path {
			return i, true
		}
	}
	return 0, false
}

// expandAncestors marks every directory node on the path to target as
// expanded, so it becomes reachable in the flattened tree.
func (m *Model) expandAncestors(target string) {
	var walk func(nodes []*treeNode) bool
	walk = func(nodes []*treeNode) bool {
		for _, n := range nodes {
			if n.isDir {
				if walk(n.children) {
					m.expanded[n.path] = true
					return true
				}
			} else if n.path == target {
				return true
			}
		}
		return false
	}
	walk(m.tree)
}

// pushJumpState saves the current diff-pane position so jumpBack can
// restore it.
func (m *Model) pushJumpState() {
	file, _ := m.currentFile()
	m.jumpHistory = append(m.jumpHistory, jumpState{
		cursor:   m.cursor,
		file:     file,
		peek:     m.peek,
		diffMode: m.diffMode,
		place:    m.diffPlace(),
	})
}

// jumpBack restores the diff-pane position saved before the last jump.
func (m *Model) jumpBack() tea.Cmd {
	if len(m.jumpHistory) == 0 {
		m.setToast("no earlier position")
		return nil
	}
	st := m.jumpHistory[len(m.jumpHistory)-1]
	m.jumpHistory = m.jumpHistory[:len(m.jumpHistory)-1]
	return m.restoreJump(st)
}

// leaveJumps undoes every jump at once, back to where the first one was
// made. Leaving the review layout does this: a file opened from a
// reference or a note, still listed on coming back with nothing on screen
// saying how it got there, reads as part of the change.
func (m *Model) leaveJumps() tea.Cmd {
	if len(m.jumpHistory) == 0 {
		return nil
	}
	st := m.jumpHistory[0]
	m.jumpHistory = nil
	return m.restoreJump(st)
}

func (m *Model) restoreJump(st jumpState) tea.Cmd {
	// The file's row is found in the tree as it is now: the jump may have
	// opened a folder above it, or files come. The saved row is for a
	// cursor on none, or a file no longer listed.
	m.peek = st.peek
	m.rebuildTree("")
	m.cursor = clamp(st.cursor, 0, max(0, len(m.flatRows())-1))
	if st.file != "" {
		m.expandAncestors(st.file)
		for i, r := range m.flatRows() {
			if !r.node.isDir && r.node.path == st.file {
				m.cursor = i
				break
			}
		}
	}
	m.diffMode = st.diffMode
	cmd := m.loadDiff()
	m.diffAim = &diffAim{place: st.place}
	return cmd
}
