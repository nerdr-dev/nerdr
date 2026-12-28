package app

import (
	"slices"

	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/prompts"
	"github.com/nerdr-dev/nerdr/internal/state"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// The rows of F3's lists, and of the saved prompts' picker, can be dragged
// to another place in the list. The list is drawn as it was while the
// button is held, with a mark where the row will go, and changed once it is
// let go: rows are of different heights, and moving them under the pointer
// would put another row there. Let go where it was pressed, it is a click.

// rowList is a list whose rows can be dragged.
type rowList int

const (
	rowsTasks rowList = iota
	rowsSaved
	rowsPicker
)

// rowID is row i of a list, as drawn.
type rowID struct {
	list rowList
	i    int
}

// taskRow is a row of F3's tasks.
type taskRow struct {
	a   *core.Tab
	msg state.Message
}

// rowDrag is a row being dragged, in the list as it was drawn when the
// button was pressed: once that has changed, the rows are not where the
// user sees them, and the drag is off.
type rowDrag struct {
	list     rowList
	from, to int
	// y is where the button was pressed, and left that the pointer has
	// been off it since: then it is no click.
	y    int
	left bool
	// lastY is where the pointer was last. Let go there, the row goes where
	// the mark is.
	lastY int
	// owner and view are the tab and the view of the tasks.
	owner *core.Tab
	view  f3View
	tasks []taskRow
	// prompts are the saved prompts, and picker the dialog, for its list.
	prompts []prompts.Prompt
	picker  *promptPicker
}

// dragRow is s, drawn in row i of the list d is of: a press on it starts
// dragging it.
func (m *Model) dragRow(d rowDrag, i int, s string) string {
	m.markRow(d.list, i)
	return m.zone(s, func(m *Model, ev tea.MouseMsg) tea.Cmd {
		if !leftClick(ev) {
			return nil
		}
		d := d
		d.from, d.to, d.y, d.lastY = i, i, ev.Mouse().Y, ev.Mouse().Y
		if d.list != rowsPicker {
			m.setFocus(core.FocusReview)
		}
		m.rowDrag, m.drag = &d, dragRows
		return nil
	})
}

// markRow notes that the next zone drawn is in row i of list.
func (m *Model) markRow(list rowList, i int) {
	if m.rowZones == nil {
		m.rowZones = map[int]rowID{}
	}
	m.rowZones[len(m.zoneFns)] = rowID{list, i}
}

// rowAt is the row of list drawn at y, or -1.
func (m *Model) rowAt(list rowList, y int) int {
	for _, r := range m.zoneRects {
		if id, ok := m.rowZones[r.id]; ok && id.list == list && r.y == y {
			return id.i
		}
	}
	return -1
}

// taskRowsShown are the tasks F3 lists.
func (m *Model) taskRowsShown() []taskRow {
	a := m.CurAgent()
	if a == nil {
		return nil
	}
	o := a.Owner()
	var out []taskRow
	for _, r := range f3Refs(o, m.f3) {
		out = append(out, taskRow{r.A, (*r.List(o))[r.I]})
	}
	return out
}

// shown reports whether the list d is of is still on the screen.
func (d *rowDrag) shown(m *Model) bool {
	switch d.list {
	case rowsPicker:
		p, ok := m.dialog.(*promptPicker)
		return ok && p == d.picker
	case rowsSaved:
		return m.dialog == nil && m.panelMessages() && m.f3 == f3Saved
	}
	a := m.CurAgent()
	return m.dialog == nil && m.panelMessages() && m.f3 == d.view && a != nil && a.Owner() == d.owner
}

// same reports whether the list d is of is as it was when it was drawn.
func (d *rowDrag) same(m *Model) bool {
	if d.list == rowsTasks {
		return slices.Equal(m.taskRowsShown(), d.tasks)
	}
	return slices.Equal(m.saved.list, d.prompts)
}

// canGo reports whether the row can go to row i: a task stays with its
// agent.
func (d *rowDrag) canGo(i int) bool {
	return d.list != rowsTasks || d.tasks[i].a == d.tasks[d.from].a
}

// dragRowTo carries the dragging of a row on, until the button is let go.
func (m *Model) dragRowTo(ev tea.MouseMsg) tea.Cmd {
	d := m.rowDrag
	if d == nil || !d.shown(m) {
		m.endRowDrag()
		return nil
	}
	if !d.same(m) {
		m.endRowDrag()
		m.toast("the list has changed meanwhile: try once more")
		return nil
	}
	switch y := ev.Mouse().Y; y {
	case d.lastY:
	case d.y:
		d.to = d.from
	default:
		d.left = true
		if i := m.rowAt(d.list, y); i >= 0 && d.canGo(i) {
			d.to = i
		}
	}
	d.lastY = ev.Mouse().Y
	if !released(ev) {
		return nil
	}
	m.endRowDrag()
	switch {
	case d.to != d.from:
		return m.dropRow(d)
	case d.list == rowsTasks:
		m.msgCursor = d.from
	case d.list == rowsSaved:
		m.saved.cursor = d.from
	case !d.left:
		d.picker.cursor = d.from
		return d.picker.key(m, keyMsg("enter"))
	}
	return nil
}

// endRowDrag stops dragging a row, leaving it where it is.
func (m *Model) endRowDrag() { m.rowDrag, m.drag = nil, dragNone }

// dropRow moves the row dragged to where it was let go.
func (m *Model) dropRow(d *rowDrag) tea.Cmd {
	if d.list == rowsTasks {
		return m.moveTask(d.owner, d.from, d.to, true)
	}
	// Another nerdr, or the user by hand, may have changed the file.
	at := d.to
	switch read := m.loadPrompts(); {
	case read && d.same(m):
		m.placePrompt(d.from, d.to)
	default:
		if read { // else it has said so
			m.toast("not moved: " + core.TildePath(prompts.Path(), core.HomeDir()) + " has changed")
		}
		at = max(min(d.from, len(m.saved.list)-1), 0)
	}
	if d.list == rowsPicker {
		d.picker.cursor = at
	} else {
		m.saved.cursor = at
	}
	return nil
}

// dragMark is the mark before line j of the n lines of row i of list while
// a row of it is dragged: at the row itself, and where it will go, above
// the row there or below it. "" is none.
func (m *Model) dragMark(list rowList, i, j, n int) string {
	d := m.rowDrag
	if d == nil || d.list != list || !d.same(m) {
		return ""
	}
	sel := lipgloss.NewStyle().Foreground(accent).Bold(true)
	switch {
	case i == d.from && j == 0:
		return sel.Render("≡ ")
	case i != d.to || d.to == d.from:
		return ""
	case d.to < d.from && j == 0:
		return sel.Render("▲ ")
	case d.to > d.from && j == n-1:
		return sel.Render("▼ ")
	}
	return ""
}

// dragNote is what the list's note says instead while a row of it is
// dragged; else note.
func (m *Model) dragNote(list rowList, note string) string {
	if d := m.rowDrag; d == nil || d.list != list || !d.same(m) {
		return dim(note)
	}
	return dim("let go to move it to ▲ or ▼ · ") + keyHint("esc") + dim(" leaves it")
}
