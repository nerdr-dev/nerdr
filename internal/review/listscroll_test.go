package review

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// TestFileListScrollsOnlyAtItsEdges: scrolled to its end, the file list
// stays there while the cursor goes to a row in view, by a click or the
// arrows, and scrolls once the cursor goes past the first one.
func TestFileListScrollsOnlyAtItsEdges(t *testing.T) {
	committed, changed := map[string]string{}, map[string]string{}
	for i := range 60 {
		name := fmt.Sprintf("f%02d.go", i)
		committed[name] = "package f\n"
		changed[name] = fmt.Sprintf("package f\n\nvar X%02d = 1\n", i)
	}
	repo := filepath.Join(setupJumpRepo(t, committed, changed), "repo")
	up := tea.KeyPressMsg{Code: tea.KeyUp}

	for _, zoomed := range []bool{false, true} {
		m := pinNow(t, NewEmbedded(Local{}), []Pin{{Repo: repo, Path: repo}})
		m = m.send(tea.WindowSizeMsg{Width: 100, Height: 45})
		m.focus, m.zoomed = focusFiles, zoomed
		r, header := m.layout(100, 45).files, m.filesHeader()
		if zoomed {
			r, header = m.layout(100, 45).zoom, 0
		}
		innerH, first := r.h-3-hintRows-header, r.y+2+header
		n := len(m.flatRows())
		if n <= innerH+5 {
			t.Fatalf("%d rows fit in %d", n, innerH)
		}
		for range n {
			nm, _ := m.Update(tea.MouseWheelMsg{X: r.x + 3, Y: first, Button: tea.MouseWheelDown})
			m = nm.(Model)
		}
		end := n - innerH
		if m.cursor != n-1 || m.filesViewTop != end {
			t.Fatalf("zoomed %v: at the end the cursor is at %d, the view at %d", zoomed, m.cursor, m.filesViewTop)
		}

		at := m.send(tea.MouseClickMsg{X: r.x + 3, Y: first + 2, Button: tea.MouseLeft})
		if at.cursor != end+2 || at.filesViewTop != end {
			t.Errorf("zoomed %v: a click on row %d put the cursor at %d, the view at %d, not %d", zoomed, end+2, at.cursor, at.filesViewTop, end)
		}
		path, _ := at.currentFile()
		if row := strings.Split(stripANSI(at.View().Content), "\n")[first+2]; path == "" || !strings.Contains(row, path) {
			t.Errorf("zoomed %v: %q is not drawn where it was clicked: %q", zoomed, path, row)
		}

		for range innerH - 1 {
			nm, _ := m.Update(up)
			m = nm.(Model)
		}
		if m.cursor != end || m.filesViewTop != end {
			t.Errorf("zoomed %v: up to the first row in view: cursor %d, view %d, not %d", zoomed, m.cursor, m.filesViewTop, end)
		}
		nm, _ := m.Update(up)
		m = nm.(Model)
		if m.cursor != end-1 || m.filesViewTop != end-1 {
			t.Errorf("zoomed %v: up past it: cursor %d, view %d, not %d", zoomed, m.cursor, m.filesViewTop, end-1)
		}
	}
}

// TestClickBelowTheRepoBar: with the cursor on the repositories' bar and
// the file list scrolled down, a click picks the file drawn where it is.
func TestClickBelowTheRepoBar(t *testing.T) {
	changed := map[string]string{}
	for i := range 60 {
		changed[fmt.Sprintf("f%02d.go", i)] = "package f\n"
	}
	repo := filepath.Join(setupJumpRepo(t, nil, changed), "repo")
	other := filepath.Join(setupJumpRepo(t, nil, nil), "repo")
	m := pinNow(t, NewEmbedded(Local{}), []Pin{{Repo: repo, Path: repo}, {Repo: other, Path: other}})
	m = m.send(tea.WindowSizeMsg{Width: 100, Height: 45})
	r := m.layout(100, 45).files
	first := r.y + 2 + m.filesHeader()
	for range 60 {
		nm, _ := m.Update(tea.MouseWheelMsg{X: r.x + 3, Y: first, Button: tea.MouseWheelDown})
		m = nm.(Model)
	}
	top := m.filesViewTop
	m = m.send(tea.MouseClickMsg{X: r.x + 1 + m.repoBar(r.w - 2)[0].x, Y: r.y + 1, Button: tea.MouseLeft})
	if !m.onRepoBar || m.repoIdx != 0 || top == 0 {
		t.Fatalf("on the bar %v, repository %d, the view at %d", m.onRepoBar, m.repoIdx, top)
	}
	row := strings.Split(stripANSI(m.View().Content), "\n")[first+2]
	m = m.send(tea.MouseClickMsg{X: r.x + 3, Y: first + 2, Button: tea.MouseLeft})
	if path, _ := m.currentFile(); path == "" || !strings.Contains(row, path) {
		t.Errorf("a click on %q picked %q", row, path)
	}
	if m.filesViewTop != top {
		t.Errorf("the view went from %d to %d", top, m.filesViewTop)
	}
}
