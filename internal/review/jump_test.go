package review

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/nerdr-dev/nerdr/internal/git"
)

// onCode puts the diff cursor on the first line with text on it.
func onCode(t *testing.T, m Model, text string) Model {
	t.Helper()
	for i, dl := range m.diffLines {
		if isCode(dl) && strings.Contains(dl.text, text) {
			m.focus = focusDiff
			m.setDiffCursor(i)
			return m
		}
	}
	t.Fatalf("no line with %q in the diff: %#v", text, m.diffLines)
	return m
}

// places are the rows of the list of places in the diff that go somewhere.
func places(m Model) []int {
	var out []int
	for i, dl := range m.diffLines {
		if dl.refFile != "" {
			out = append(out, i)
		}
	}
	return out
}

// openFileDiff drives the model from the repo root down to path's diff pane
// inside the given worktree (assumed to already be selected as m.wtIdx 0,
// the single worktree of a repo with no linked worktrees).
func openFileDiff(t *testing.T, m Model, path string) Model {
	t.Helper()
	// The project the annotations come from loads in the background; hand
	// it over as the program would once it has. Its commands are left: one
	// waits on the watch, and the diff is loaded below.
	nm, _ := m.Update(loadContextCmd(m.src, m.curWT)())
	m = nm.(Model)
	found := false
	for i, r := range m.flatRows() {
		if !r.node.isDir && r.node.path == path {
			m.cursor = i
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("file %q not found in tree", path)
	}
	m = m.send(tea.KeyPressMsg{Code: tea.KeyEnter}) // files -> diff
	if m.diff == "" {
		t.Fatalf("expected non-empty diff for %q", path)
	}
	return m
}

func TestJumpToReferenceOutsideTree(t *testing.T) {
	repo := setupJumpRepo(t, map[string]string{
		"caller.ts": "import { helper } from './lib';\nexport function use() { return helper(); }\n",
	}, map[string]string{
		"lib.ts": "export function helper() { return 1; }\n",
	})

	m := pinned(t, filepath.Join(repo, "repo"))
	m = openFileDiff(t, m, "lib.ts")
	if len(places(m)) != 0 {
		t.Fatal("the uses are listed only when asked for")
	}
	m = onCode(t, m, "export function helper")
	m = m.send(tea.KeyPressMsg{Code: tea.KeyEnter})
	if rows := places(m); len(rows) != 2 || rows[0] != m.diffCursor || !strings.Contains(m.diffLines[rows[0]].text, "caller.ts:1  import { helper }") {
		t.Fatalf("expected the uses listed, the cursor on the first: %#v", m.diffLines)
	}
	m = m.send(tea.KeyPressMsg{Code: tea.KeyDown})
	m = m.send(tea.KeyPressMsg{Code: tea.KeyEnter})

	if m.peek == nil || m.peek.file != "caller.ts" {
		t.Fatalf("expected peek at caller.ts, got %#v", m.peek)
	}
	if !strings.Contains(m.diff, "export function use()") {
		t.Fatalf("expected peek diff to show caller.ts content, got %q", m.diff)
	}
	if len(m.jumpHistory) != 1 {
		t.Fatalf("expected one saved jump state, got %d", len(m.jumpHistory))
	}

	m = m.send(tea.KeyPressMsg{Code: 'u', Text: "u"})
	if m.peek != nil {
		t.Fatalf("expected peek cleared after jumping back, got %#v", m.peek)
	}
	if !strings.Contains(m.diff, "export function helper()") {
		t.Fatalf("expected to be back on lib.ts's diff, got %q", m.diff)
	}
}

// TestJumpToReferenceInsideTree covers the exact bug reported: jumping to a
// reference deep in a file (not line 1) must land on that line, not near
// the top — the diff pane's synthetic full-file diff has header/hunk rows
// ahead of the actual content that a naive line-1 index would land inside.
func TestJumpToReferenceInsideTree(t *testing.T) {
	// Pad caller.ts so the reference isn't near line 1 — a header-offset
	// bug would otherwise be invisible. Reference "helper" only via a
	// qualified access (lib.helper()), not also via a destructured import,
	// so there's exactly one word-index match to jump to.
	callerLines := []string{"import * as lib from './lib';", "", "// padding", "// padding", "// padding",
		"// padding", "// padding", "// padding"}
	refLine := len(callerLines) + 1 // the "export function use()" line below
	callerLines = append(callerLines, "export function use() { return lib.helper(); }")
	caller := strings.Join(callerLines, "\n") + "\n"

	repo := setupJumpRepo(t, nil, map[string]string{
		"lib.ts":    "export function helper() { return 1; }\n",
		"caller.ts": caller,
	})

	m := pinned(t, filepath.Join(repo, "repo"))
	m = openFileDiff(t, m, "lib.ts")
	m = onCode(t, m, "export function helper")
	m = m.send(tea.KeyPressMsg{Code: tea.KeyEnter}) // its one use

	if m.peek != nil {
		t.Fatalf("expected no peek (caller.ts is in the tree), got %#v", m.peek)
	}
	if m.diffMode != diffModeNewFull {
		t.Fatalf("expected diffMode switched to full-file view, got %v", m.diffMode)
	}
	path, ok := m.currentFile()
	if !ok || path != "caller.ts" {
		t.Fatalf("expected tree cursor on caller.ts, got %q ok=%v", path, ok)
	}

	if m.diffCursor < 0 || m.diffCursor >= len(m.diffLines) {
		t.Fatalf("diffCursor %d out of range (%d lines)", m.diffCursor, len(m.diffLines))
	}
	landed := m.diffLines[m.diffCursor]
	if landed.newLine != refLine {
		t.Fatalf("expected to land on line %d, landed on line %d (row text %q)", refLine, landed.newLine, landed.text)
	}
	if !strings.Contains(landed.text, "export function use()") {
		t.Fatalf("expected to land on the reference line itself, got %q", landed.text)
	}
}

// TestJumpToEachOfMultipleReferences covers a symbol used from more than
// one place: each reference must be its own selectable row with its own
// jump target, not all collapsed onto one line that only jumps to the first.
func TestJumpToEachOfMultipleReferences(t *testing.T) {
	repo := setupJumpRepo(t, nil, map[string]string{
		"lib.ts": "export function helper() { return 1; }\n",
		"a.ts":   "import * as lib from './lib';\nexport function useA() { return lib.helper(); }\n",
		"b.ts":   "import * as lib from './lib';\n\n\nexport function useB() { return lib.helper(); }\n",
	})

	m := pinned(t, filepath.Join(repo, "repo"))
	m = openFileDiff(t, m, "lib.ts")

	m = onCode(t, m, "export function helper")
	m = m.send(tea.KeyPressMsg{Code: tea.KeyEnter})
	refRows := places(m)
	if len(refRows) != 2 {
		t.Fatalf("expected 2 individually jumpable reference rows (a.ts and b.ts), got %d: %#v", len(refRows), m.diffLines)
	}

	targets := map[string]bool{}
	for _, row := range refRows {
		mm := m
		mm.diffCursor = row
		mm.focus = focusDiff
		nm, _ := mm.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		mm = nm.(Model)
		path, ok := mm.currentFile()
		if !ok {
			t.Fatalf("row %d: expected a file to be selected after jumping", row)
		}
		targets[path] = true
	}
	if !targets["a.ts"] || !targets["b.ts"] {
		t.Fatalf("expected jumping from each row to reach a distinct file, got %v", targets)
	}
}

// setupJumpRepo creates a repo with committed files, then adds extra
// uncommitted files (making them appear as changed/new in the tree).
func setupJumpRepo(t *testing.T, committed, uncommitted map[string]string) string {
	t.Helper()
	parent := t.TempDir()
	repo := filepath.Join(parent, "repo")
	runGit(t, "", "init", "-q", repo)
	writeFile(t, filepath.Join(repo, "README.md"), "x\n")
	for name, content := range committed {
		writeFile(t, filepath.Join(repo, name), content)
	}
	runGit(t, repo, "add", ".")
	runGit(t, repo, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "-m", "init")
	for name, content := range uncommitted {
		writeFile(t, filepath.Join(repo, name), content)
	}
	return parent
}

// TestPeekIsMarkedInTheFileTree covers the tree marking what the diff pane
// actually shows: jumping to a file outside the change set used to leave
// the cursor on the file jumped from.
func TestPeekIsMarkedInTheFileTree(t *testing.T) {
	repo := setupJumpRepo(t, map[string]string{
		"caller.ts": "import { helper } from './lib';\nexport function use() { return helper(); }\n",
	}, map[string]string{
		"lib.ts": "export function helper() { return 1; }\n",
	})

	m := pinned(t, filepath.Join(repo, "repo"))
	m = openFileDiff(t, m, "lib.ts")
	m = onCode(t, m, "export function helper")
	m = m.send(tea.KeyPressMsg{Code: tea.KeyEnter}) // lists the uses

	m = m.send(tea.KeyPressMsg{Code: tea.KeyEnter})

	if m.peek == nil {
		t.Fatal("expected a peek at caller.ts")
	}
	path, ok := m.currentFile()
	if !ok || path != "caller.ts" {
		t.Fatalf("expected the tree cursor to mark the peeked file, got %q ok=%v", path, ok)
	}

	// Going back drops the row again and restores the original selection.
	m = m.send(tea.KeyPressMsg{Code: 'u', Text: "u"})
	for _, r := range m.flatRows() {
		if r.node.path == "caller.ts" {
			t.Fatal("the peek row should be gone once the peek is left")
		}
	}
	path, ok = m.currentFile()
	if !ok || path != "lib.ts" {
		t.Fatalf("expected to be back on lib.ts, got %q ok=%v", path, ok)
	}
}

func TestMovingTheCursorLeavesThePeek(t *testing.T) {
	repo := setupJumpRepo(t, map[string]string{
		"caller.ts": "import { helper } from './lib';\nexport function use() { return helper(); }\n",
	}, map[string]string{
		"lib.ts": "export function helper() { return 1; }\n",
	})

	m := pinned(t, filepath.Join(repo, "repo"))
	m = openFileDiff(t, m, "lib.ts")
	m = onCode(t, m, "export function helper")
	m = m.send(tea.KeyPressMsg{Code: tea.KeyEnter}) // lists the uses
	m = m.send(tea.KeyPressMsg{Code: tea.KeyEnter})

	m.focus = focusFiles
	m = m.send(tea.KeyPressMsg{Code: tea.KeyDown})

	if m.peek != nil {
		t.Fatal("browsing the tree should leave the peek")
	}
	for _, r := range m.flatRows() {
		if r.node.path == "caller.ts" {
			t.Fatal("a stale peek row would leave the cursor indexing rows that no longer exist")
		}
	}
}

// TestLeavingTheReviewLayoutEndsThePeek covers a file opened from a
// reference still being listed after going to another screen and back,
// where nothing said how it got there and it read as part of the change.
func TestLeavingTheReviewLayoutEndsThePeek(t *testing.T) {
	repo := setupJumpRepo(t, map[string]string{
		"caller.ts": "import { helper } from './lib';\nexport function use() { return helper(); }\n",
	}, map[string]string{
		"lib.ts": "export function helper() { return 1; }\n",
	})

	m := pinned(t, filepath.Join(repo, "repo"))
	m = openFileDiff(t, m, "lib.ts")
	m = onCode(t, m, "export function helper")
	m = m.send(tea.KeyPressMsg{Code: tea.KeyEnter}) // lists the uses
	m = m.send(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.peek == nil {
		t.Fatal("expected a peek at caller.ts")
	}

	m = m.send(tea.KeyPressMsg{Code: tea.KeyF2}).send(tea.KeyPressMsg{Code: tea.KeyF1})
	if m.peek != nil || len(m.jumpHistory) != 0 {
		t.Fatalf("expected the peek and its history gone, got %#v and %d", m.peek, len(m.jumpHistory))
	}
	for _, r := range m.flatRows() {
		if r.node.path == "caller.ts" {
			t.Fatal("the peek row should be gone after leaving the review layout")
		}
	}
	if path, ok := m.currentFile(); !ok || path != "lib.ts" {
		t.Fatalf("expected to be back on lib.ts, got %q ok=%v", path, ok)
	}
}

// Moving on from a file outside the change counts from above the tree: n
// is its first file, p its last, and the arrows its first row.
func TestMovingOnFromAPeekedFile(t *testing.T) {
	files := []git.FileStatus{{Path: "src/a.go", Code: " M"}, {Path: "src/b.go", Code: " M"}}
	for _, c := range []struct {
		name string
		move func(m *Model)
		want string
	}{
		{"n", func(m *Model) { m.moveToNextFile(1) }, "src/a.go"},
		{"p", func(m *Model) { m.moveToNextFile(-1) }, "src/b.go"},
		{"down", func(m *Model) { m.moveCursor(1) }, "#folder/src"},
		{"up", func(m *Model) { m.moveCursor(-1) }, "#folder/src"},
	} {
		m := Model{src: Local{}, expanded: map[string]bool{}, files: files}
		m.peek = &peekTarget{file: "lib/x.go"}
		m.rebuildTree("lib/x.go")
		c.move(&m)
		if got := m.flatRows()[m.cursor].node.path; m.peek != nil || got != c.want {
			t.Errorf("%s: at %q, want %q", c.name, got, c.want)
		}
	}
}

// With the peeked file folded away, a rebuilt tree leaves the cursor on its
// heading: o would open a file of the change while the diff shows the
// peeked one.
func TestRebuildKeepsToAFoldedPeek(t *testing.T) {
	m := Model{src: Local{}, expanded: map[string]bool{}, files: []git.FileStatus{{Path: "src/a.go", Code: " M"}}}
	m.peek = &peekTarget{file: "lib/x.go"}
	m.rebuildTree("lib/x.go")
	if path, _ := m.currentFile(); path != "lib/x.go" {
		t.Fatalf("setup: at %q", path)
	}
	m.expanded["#"+sectionPeek] = false
	m.cursor = 0
	m.rebuildTree("")
	if path, ok := m.currentFile(); ok || m.flatRows()[m.cursor].node.path != "#"+sectionPeek {
		t.Fatalf("at %q, want the heading of the peeked file", path)
	}
}
