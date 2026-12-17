package review

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nerdr-dev/nerdr/internal/analysis"
	"github.com/nerdr-dev/nerdr/internal/linecomments"
	"github.com/nerdr-dev/nerdr/internal/why"
)

func (m Model) press(keys ...string) Model {
	for _, k := range keys {
		msg := tea.KeyPressMsg{Text: k}
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "left":
			msg = tea.KeyPressMsg{Code: tea.KeyLeft}
		case "right":
			msg = tea.KeyPressMsg{Code: tea.KeyRight}
		case "up":
			msg = tea.KeyPressMsg{Code: tea.KeyUp}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		default:
			msg.Code = []rune(k)[0]
		}
		m = m.send(msg)
	}
	return m
}

func namesModel(t *testing.T) Model {
	t.Helper()
	parent := setupJumpRepo(t, map[string]string{
		"lib.go":   "package a\n\nfunc helper(n int) int {\n\treturn n\n}\n",
		"other.go": "package a\n\nfunc other() {\n\tcount := 2\n\thelper(count)\n}\n",
	}, map[string]string{
		"main.go": "package a\n\nfunc main() {\n\tcount := 1\n\tcount = helper(count)\n\tmissing(count)\n}\n",
	})
	m := pinned(t, filepath.Join(parent, "repo"))
	m = m.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	return openFileDiff(t, m, "main.go")
}

// → and ← step through the names of a line, past keywords, and ← before
// the first goes to the files, as it did.
func TestNamesAreSteppedThrough(t *testing.T) {
	m := onCode(t, namesModel(t), "count = helper(count)")
	word := func() string {
		n, _ := m.marked()
		return n.word
	}
	for _, want := range []string{"count", "helper", "count", "count"} {
		if m = m.press("right"); word() != want {
			t.Fatalf("→ marked %q, want %q", word(), want)
		}
	}
	m = m.press("left")
	if word() != "helper" {
		t.Fatalf("← marked %q", word())
	}
	if rows := strings.Split(m.View().Content, "\n"); !strings.Contains(strings.Join(rows, "\n"), nameStyle.Render("helper")) {
		t.Fatal("the name marked is not drawn as marked")
	}
	if m = m.press("left", "left"); word() != "" || m.focus != focusDiff {
		t.Fatalf("← from the first marks none: %q, focus %v", word(), m.focus)
	}
	if m = m.press("left"); m.focus != focusFiles {
		t.Fatal("← with none marked goes to the files")
	}
	m = onCode(t, m, "func main")
	m = m.press("right")
	if word() != "main" {
		t.Fatalf("→ marked %q, not past the keyword", word())
	}
	if m = m.press("up"); word() != "" {
		t.Fatal("a name is marked on the cursor's line alone")
	}
}

// enter on a name goes to its definition, in a file outside the change,
// and from there to its uses; u steps back, the name still marked.
func TestNameIsFollowedToItsDefinitionAndBack(t *testing.T) {
	m := onCode(t, namesModel(t), "count = helper(count)").press("right", "right", "enter")
	if m.peek == nil || m.peek.file != "lib.go" || m.diffLines[m.diffCursor].newLine != 3 {
		t.Fatalf("not at the definition: %+v line %d", m.peek, m.diffCursor)
	}
	if n, ok := m.marked(); !ok || n.word != "helper" {
		t.Fatalf("the name is not marked where it led: %+v", n)
	}
	m = m.press("enter")
	if rows := places(m); len(rows) != 2 || m.diffCursor != rows[0] {
		t.Fatalf("the uses are not listed: %#v", m.diffLines)
	}
	// Into the change from the file peeked at: the peeked file's row goes.
	m = m.press("enter")
	if path, _ := m.currentFile(); m.peek != nil || path != "main.go" || m.diffLines[m.diffCursor].newLine != 5 {
		t.Fatalf("not at the use in main.go: %q, peek %+v", path, m.peek)
	}
	m = m.press("u")
	if m.peek == nil || m.peek.file != "lib.go" {
		t.Fatal("u did not go back to the definition")
	}
	m = m.press("u")
	if n, ok := m.marked(); m.peek != nil || !ok || n.word != "helper" || !strings.Contains(m.diffLines[m.diffCursor].text, "count = helper") {
		t.Fatalf("u did not go back to where the first name was: %+v", n)
	}
}

// A variable is found where the file defines it, not another of its name.
func TestLocalNameStaysInItsFile(t *testing.T) {
	m := onCode(t, namesModel(t), "missing(count)").press("right", "right", "enter")
	if path, _ := m.currentFile(); m.peek != nil || path != "main.go" || m.diffLines[m.diffCursor].newLine != 4 {
		t.Fatalf("at %q line %d", path, m.diffLines[m.diffCursor].newLine)
	}
}

func TestUsesAreListedAndClosed(t *testing.T) {
	m := onCode(t, namesModel(t), "count = helper(count)").press("right", "right")
	at, rows := m.diffCursor, len(m.diffLines)
	m = m.press("f")
	// One other use: straight to it.
	if m.peek == nil || m.peek.file != "other.go" || m.diffLines[m.diffCursor].newLine != 5 {
		t.Fatalf("f did not go to the one other use: %+v", m.peek)
	}
	m = m.press("u", "left", "f") // count: three other lines in two files
	if len(places(m)) == 0 || !strings.Contains(m.diffHint(), "go there") {
		t.Fatalf("no list: %#v", m.diffLines)
	}
	m = m.press("esc")
	if n, ok := m.marked(); m.focus != focusDiff || m.diffCursor != at || len(m.diffLines) != rows || !ok || n.word != "count" {
		t.Fatalf("esc did not close the list: cursor %d, want %d; %d rows, want %d; %+v", m.diffCursor, at, len(m.diffLines), rows, n)
	}
	// A diff read again while the list is open leaves the cursor's line.
	m = m.press("f")
	m = m.settle(m.loadDiff())
	if m.diffCursor != at || len(places(m)) != 0 {
		t.Fatalf("cursor on %d after a refresh, want %d", m.diffCursor, at)
	}
}

func TestNameNotFoundSaysSo(t *testing.T) {
	m := onCode(t, namesModel(t), "missing(count)").press("right", "enter")
	if len(m.jumpHistory) != 0 || !strings.Contains(m.toast, "no definition of missing") {
		t.Fatalf("toast %q", m.toast)
	}
	if m = m.press("f"); !strings.Contains(m.toast, "not used anywhere else") {
		t.Fatalf("toast %q", m.toast)
	}
}

// An answer that comes once the cursor has left the name moves nothing.
func TestLateAnswerIsLetGo(t *testing.T) {
	m := onCode(t, namesModel(t), "count = helper(count)").press("right", "right")
	msg := m.findName(false)()
	if moved := m.press("up").send(msg); len(moved.jumpHistory) != 0 {
		t.Fatal("went to a name left behind")
	}
	if away := m.press("esc").send(msg); len(away.jumpHistory) != 0 {
		t.Fatal("went to a name from the file list")
	}
	if here := m.send(msg); len(here.jumpHistory) != 1 {
		t.Fatal("the answer waited for was let go")
	}
}

// A click marks the name under it, on a wrapped row too; a second click
// goes to it once the button is let go.
func TestNameIsClicked(t *testing.T) {
	m := namesModel(t)
	for _, width := range []int{120, 30} {
		m := onCode(t, m.send(tea.WindowSizeMsg{Width: width, Height: 40}), "count = helper(count)")
		lay := m.layout(m.width, m.height)
		x, y := -1, -1
		for i, row := range strings.Split(ansi.Strip(m.View().Content), "\n") {
			if before, _, ok := strings.Cut(row, "helper("); ok && i > lay.diff.y {
				x, y = ansi.StringWidth(before)+2, i
			}
		}
		click := func() {
			at := tea.Mouse{X: x, Y: y, Button: tea.MouseLeft}
			m = m.send(tea.MouseClickMsg(at)).send(tea.MouseReleaseMsg(at))
		}
		click()
		if n, _ := m.marked(); n.word != "helper" || len(m.jumpHistory) != 0 {
			t.Fatalf("width %d: clicked %q at %d,%d", width, n.word, x, y)
		}
		click()
		if m.peek == nil || m.peek.file != "lib.go" {
			t.Fatalf("width %d: a second click did not go to it", width)
		}
	}
}

func TestDefinitionsOf(t *testing.T) {
	refs := []analysis.Ref{
		{File: "a", Line: 2, Decl: true, Local: true}, {File: "a", Line: 5}, {File: "a", Line: 9, Decl: true, Local: true},
		{File: "b", Line: 1, Decl: true}, {File: "c", Line: 1, Decl: true, Local: true},
	}
	for _, tc := range []struct {
		file   string
		line   int
		member bool
		want   []analysis.Ref
	}{
		{"a", 5, false, refs[0:1]}, // the nearest above
		{"a", 12, false, refs[2:3]},
		{"a", 1, false, refs[0:1]},
		{"a", 5, true, refs[3:4]},
		{"d", 5, false, refs[3:4]}, // not another file's variable
	} {
		if got := definitionsOf(refs, tc.file, tc.line, tc.member); len(got) != len(tc.want) || got[0] != tc.want[0] {
			t.Errorf("%+v: %+v", tc, got)
		}
	}
	for before, want := range map[string]bool{"x.": true, "this.": false, "self.": false, "...": false, "(": false} {
		if isMember(before) != want {
			t.Errorf("isMember(%q) is not %v", before, want)
		}
	}
}

func TestNamesAreNotOfStringsOrComments(t *testing.T) {
	for line, want := range map[string]string{
		` foo('./lib', "x\"y", bar) // baz`: "foo bar",
		` // all of it`:                     "",
		`  * doc`:                           "",
		` don't stop`:                       "don t stop",
		" `${name}/x`":                      "name x",
	} {
		m := Model{diffLines: []diffLine{{kind: ' ', text: line}}}
		var got []string
		for _, n := range m.namesOn(0) {
			got = append(got, n.word)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%q: %q", line, got)
		}
	}
}

// u finds the file jumped from again by its name, with a folder above it
// opened by the jump.
func TestBackPastAFolderTheJumpOpened(t *testing.T) {
	parent := setupJumpRepo(t, nil, map[string]string{"z.go": "package z\n\nvar x = helper()\n"})
	if err := os.Mkdir(filepath.Join(parent, "repo", "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(parent, "repo", "a", "lib.go"), "package a\n\nfunc helper() {}\n")
	writeFile(t, filepath.Join(parent, "repo", "a", "x.go"), "package a\n")
	m := pinned(t, filepath.Join(parent, "repo"))
	m.folderTree = true
	m.rebuildTree("")
	for _, r := range m.flatRows() {
		if r.node.isDir {
			m.expanded[r.node.path] = false
		}
	}
	m = onCode(t, openFileDiff(t, m, "z.go"), "helper()")
	rows := len(m.flatRows())
	m = m.press("right", "right", "enter")
	if path, _ := m.currentFile(); path != "a/lib.go" || len(m.flatRows()) == rows {
		t.Fatalf("setup: at %q, %d rows", path, len(m.flatRows()))
	}
	m = m.press("u")
	if path, _ := m.currentFile(); path != "z.go" || !strings.Contains(m.diffLines[m.diffCursor].text, "helper()") {
		t.Fatalf("back at %q", path)
	}
}

// The cursor and the name marked stay on their line of the file as the
// rows above it change: a note's details closed, a comment put in.
func TestNameStaysAsRowsAboveChange(t *testing.T) {
	m := namesModel(t).SetComments(linecomments.Open(filepath.Join(t.TempDir(), linecomments.FileName)))
	m.whyIndex = why.Index{}.With([]why.Note{{File: "main.go", Anchor: "func main() {", Short: "s", Detail: "one\n\ntwo\n\nthree"}}, 1)
	m = m.settle(m.loadDiff())
	still := func(what string) {
		t.Helper()
		if n, ok := m.marked(); !ok || n.word != "helper" || !strings.Contains(m.diffLines[m.diffCursor].text, "helper(count)") {
			t.Fatalf("%s: cursor on %q, marked %+v", what, m.diffLines[m.diffCursor].text, n)
		}
	}
	open := func() {
		m.toggleWhyInline(rowOf(t, m, 'w', "✎"))
		m = onCode(t, m, "count = helper(count)").press("right", "right")
	}
	open()
	m = m.settle(m.loadDiff())
	still("read again")
	open()
	m = m.press("enter", "u")
	still("there and back")

	if _, err := m.comments.Add(linecomments.Comment{Worktree: m.curWorktree(), File: "main.go", Line: 3, Code: []string{"func main() {"}, Text: "hm"}); err != nil {
		t.Fatal(err)
	}
	m.placeComments()
	if len(commentRows(m)) != 1 {
		t.Fatal("setup: no comment")
	}
	still("a comment above")
}

// A place clicked in the list leaves the name marked: for closing the
// list, and for coming back.
func TestPlaceClickedKeepsTheName(t *testing.T) {
	start := onCode(t, namesModel(t), "count = helper(count)").press("right", "f")
	lay := start.layout(start.width, start.height)
	row := places(start)[1]
	at := tea.Mouse{
		X: lay.diff.x + 20, Button: tea.MouseLeft,
		Y: lay.diff.y + 2 + start.diffHeader() + start.diffView().rowOf(row) - start.diffViewTop,
	}
	click := func(m Model) Model { return m.send(tea.MouseClickMsg(at)).send(tea.MouseReleaseMsg(at)) }
	m := click(start)
	if m.diffCursor != row || len(m.jumpHistory) != 0 {
		t.Fatalf("the click put the cursor on %d, want %d", m.diffCursor, row)
	}
	closed := m.press("left")
	if n, ok := closed.marked(); !ok || n.word != "count" {
		t.Fatalf("closed, marked %+v", n)
	}
	m = click(m)
	if len(m.jumpHistory) != 1 {
		t.Fatal("a second click did not go there")
	}
	back := m.press("u")
	if n, ok := back.marked(); !ok || n.word != "count" {
		t.Fatalf("back, marked %+v", n)
	}
}

func TestSearchCutShortSaysSo(t *testing.T) {
	m := onCode(t, namesModel(t), "count = helper(count)").press("right", "right")
	msg := m.findName(false)().(foundMsg)
	msg.found = analysis.Found{Partial: true}
	m.onFound(msg)
	if !strings.Contains(m.toast, "not every file was searched") {
		t.Fatalf("toast %q", m.toast)
	}
}

// A comment coming in above the name moves its row, not what was asked.
func TestAnswerComesAfterTheRowMoved(t *testing.T) {
	m := namesModel(t).SetComments(linecomments.Open(filepath.Join(t.TempDir(), linecomments.FileName)))
	m = onCode(t, m, "count = helper(count)").press("right", "right")
	row, msg := m.diffCursor, m.findName(false)()
	if _, err := m.comments.Add(linecomments.Comment{Worktree: m.curWorktree(), File: "main.go", Line: 3, Code: []string{"func main() {"}, Text: "hm"}); err != nil {
		t.Fatal(err)
	}
	m.placeComments()
	if m.diffCursor != row+1 {
		t.Fatalf("setup: the cursor is on %d, not %d", m.diffCursor, row+1)
	}
	if m = m.send(msg); m.peek == nil || m.peek.file != "lib.go" {
		t.Fatal("the answer was let go")
	}
}

// v from the old code to the diff keeps the line, by its old number: the
// diff's rows are far fewer, and its new numbers others.
func TestOldCodeToTheDiffKeepsTheLine(t *testing.T) {
	var lines []string
	for i := range 200 {
		lines = append(lines, fmt.Sprintf("line%d()", i+1))
	}
	parent := setupJumpRepo(t, map[string]string{"a.go": strings.Join(lines, "\n") + "\n"}, nil)
	repo := filepath.Join(parent, "repo")
	changed := slices.Concat([]string{"new1()", "new2()", "new3()"}, lines)
	changed[102] = "changed100()"
	changed[192] = "changed190()"
	writeFile(t, filepath.Join(repo, "a.go"), strings.Join(changed, "\n")+"\n")
	m := openFileDiff(t, pinned(t, repo), "a.go").press("v", "v")
	for _, tc := range []struct{ at, want string }{
		{"line101()", "line101()"}, // unchanged, beside the change
		{"line100()", "line100()"}, // removed
		{"line150()", "line103()"}, // not in the diff: the nearest above
	} {
		got := onCode(t, m, tc.at).press("v")
		if text := codeOf(got.diffLines[got.diffCursor]); got.diffMode != diffModeHunk || text != tc.want {
			t.Errorf("from %s to %q, want %s", tc.at, text, tc.want)
		}
	}
}

// Another file with the same code in the same place has no name marked.
func TestNameIsNotMarkedInTheNextFile(t *testing.T) {
	code := "package a\n\nvar x = helper(count)\n"
	parent := setupJumpRepo(t, nil, map[string]string{"a.go": code, "b.go": code})
	m := onCode(t, openFileDiff(t, pinned(t, filepath.Join(parent, "repo")), "a.go"), "helper(count)")
	m = m.press("right", "right", "n")
	if path, _ := m.currentFile(); path != "b.go" {
		t.Fatalf("setup: at %q", path)
	}
	if n, ok := m.marked(); ok {
		t.Fatalf("marked %+v", n)
	}
}
