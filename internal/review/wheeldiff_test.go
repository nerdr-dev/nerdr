package review

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/nerdr-dev/nerdr/internal/git"
)

// diffCounter is Local, counting the diffs read, and keeping the file of
// the last.
type diffCounter struct {
	Local
	n    *atomic.Int32
	last *atomic.Value
}

func (d diffCounter) Diff(c git.Comparison, file string, untracked bool, original string) (string, error) {
	d.n.Add(1)
	if d.last != nil {
		d.last.Store(file)
	}
	return d.Local.Diff(c, file, untracked, original)
}

// TestWheelReadsTheDiffWhereItStops: the wheel run down a long file list
// reads the diff of the file it stops at, not of every file passed.
func TestWheelReadsTheDiffWhereItStops(t *testing.T) {
	committed, changed := map[string]string{}, map[string]string{}
	for i := range 60 {
		name := fmt.Sprintf("f%02d.go", i)
		committed[name] = "package f\n"
		changed[name] = fmt.Sprintf("package f\n\nvar X%02d = 1\n", i)
	}
	repo := filepath.Join(setupJumpRepo(t, committed, changed), "repo")
	n, last := &atomic.Int32{}, &atomic.Value{}
	m := pinNow(t, NewEmbedded(diffCounter{n: n, last: last}), []Pin{{Repo: repo, Path: repo}})
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 160, Height: 45})
	m = nm.(Model)
	l := m.layout(160, 45)
	x, y := l.files.x+2, l.files.y+3
	if !l.onFiles(x, y) {
		t.Fatal("no file list where the wheel is")
	}
	n.Store(0)
	var cmds []tea.Cmd
	for range 10 {
		nm, cmd := m.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
		m = nm.(Model)
		cmds = append(cmds, cmd)
	}
	for _, cmd := range cmds {
		m = m.settle(cmd)
	}
	if got := n.Load(); got != 1 {
		t.Errorf("%d diffs read for ten turns of the wheel, not 1", got)
	}
	path, _ := m.currentFile()
	if read, _ := last.Load().(string); read != path || path == "" {
		t.Errorf("read the diff of %q, stopped at %q", read, path)
	}
	want := "var X" + strings.TrimSuffix(strings.TrimPrefix(path, "f"), ".go") + " = 1"
	if m.diffPending || !containsLine(m.diffLines, want) {
		t.Errorf("the diff of %q is not shown (pending %v)", path, m.diffPending)
	}
}

// TestWheelAtTheEndLeavesTheReadAlone: the wheel turned on against the
// end of the list, in the panel or zoomed, moves nothing and puts off no
// read.
func TestWheelAtTheEndLeavesTheReadAlone(t *testing.T) {
	repo := filepath.Join(setupJumpRepo(t, map[string]string{"a.go": "package f\n", "b.go": "package f\n"},
		map[string]string{"a.go": "package f\n\nvar A = 1\n", "b.go": "package f\n\nvar B = 1\n"}), "repo")
	m := pinNow(t, NewEmbedded(Local{}), []Pin{{Repo: repo, Path: repo}})
	m.cursor = 0
	if cmd := m.wheelFiles(-3); cmd != nil {
		t.Error("the wheel at the top of the list put off the diff's read")
	}
	m.focus = focusFiles
	if cmd := m.scrollFocused(-3); cmd != nil {
		t.Error("the wheel at the top of the zoomed list put off the diff's read")
	}
	if cmd := m.wheelFiles(3); cmd == nil {
		t.Error("the wheel moving down the list reads no diff")
	}
}

// TestOvertakenDiffReadGivesUp: a diff read overtaken by another reads
// nothing more.
func TestOvertakenDiffReadGivesUp(t *testing.T) {
	n := &atomic.Int32{}
	latest := &atomic.Int64{}
	latest.Store(2)
	r := diffReq{src: diffCounter{n: n}, wt: t.TempDir(), path: "a.go", token: 1, latest: latest}
	if msg := r.read(); msg.built || n.Load() != 0 {
		t.Errorf("an overtaken read went on: %d diffs, built %v", n.Load(), msg.built)
	}
}

func containsLine(lines []diffLine, s string) bool {
	for _, l := range lines {
		if l.text == "+"+s || l.text == s {
			return true
		}
	}
	return false
}
