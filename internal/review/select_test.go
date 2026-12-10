package review

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

// Dragging over the diff's lines chooses them, and letting go copies their
// code, without the diff's marks or its own lines; a click alone copies
// nothing.
func TestDragCopiesTheDiffLines(t *testing.T) {
	lines := []diffLine{
		{kind: '@', text: "@@ -1,3 +1,3 @@"},
		{kind: ' ', text: " func a() {", newLine: 1},
		{kind: '-', text: "-\treturn 1"},
		{kind: '+', text: "+\treturn 2", newLine: 2},
		{kind: ' ', text: " }", newLine: 3},
	}
	m := Model{src: Local{}, width: 120, height: 40, focus: focusFiles, diffLines: lines}
	lay := m.layout(m.width, m.height)
	row := func(i int) int { return lay.diff.y + 2 + m.diffHeader() + i }
	send := func(msg tea.Msg) tea.Cmd {
		nm, cmd := m.Update(msg)
		m = nm.(Model)
		return cmd
	}
	at := func(y int) tea.Mouse { return tea.Mouse{X: lay.diff.x + 5, Y: y, Button: tea.MouseLeft} }

	send(tea.MouseClickMsg(at(row(1))))
	if cmd := send(tea.MouseReleaseMsg(at(row(1)))); cmd != nil || m.diffSel.on {
		t.Fatal("a click alone chooses and copies nothing")
	}

	send(tea.MouseClickMsg(at(row(0))))
	send(tea.MouseMotionMsg(at(row(4))))
	if !m.diffSel.has(2) || !m.diffSel.has(4) {
		t.Fatalf("the lines dragged over are chosen: %+v", m.diffSel)
	}
	cmd := send(tea.MouseReleaseMsg(at(row(4))))
	if cmd == nil {
		t.Fatal("letting go copies")
	}
	got, ok := cmd().(CopyMsg)
	if want := "func a() {\n\treturn 1\n\treturn 2\n}"; !ok || got.Text != want {
		t.Fatalf("copied %q, want %q", got.Text, want)
	}
	if !m.diffSel.on {
		t.Fatal("the lines stay shown as chosen once copied")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	nm, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if nm.(Model).diffSel.on {
		t.Fatal("a key lets the choice go")
	}
}
