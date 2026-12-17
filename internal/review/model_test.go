package review

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/charmbracelet/x/ansi"
	"github.com/nerdr-dev/nerdr/internal/git"
)

func TestFolderArrowNavigation(t *testing.T) {
	{
		m := NewEmbedded(Local{})
		m.tree = buildFolderTree([]git.FileStatus{{Path: "src/main.go", Code: " M"}})
		folder := m.tree[0]
		for _, step := range []struct {
			key      tea.KeyPressMsg
			expanded bool
		}{
			{tea.KeyPressMsg{Code: tea.KeyLeft}, false},
			{tea.KeyPressMsg{Code: tea.KeyLeft}, false},
			{tea.KeyPressMsg{Code: tea.KeyRight}, true},
			{tea.KeyPressMsg{Code: tea.KeyRight}, true},
			{tea.KeyPressMsg{Code: tea.KeyEnter}, false},
			{tea.KeyPressMsg{Code: tea.KeyEnter}, true},
			{tea.KeyPressMsg{Code: 'h', Text: "h"}, false},
			{tea.KeyPressMsg{Code: 'l', Text: "l"}, true},
		} {
			next, _ := m.Update(step.key)
			m = next.(Model)
			if m.isExpanded(folder) != step.expanded || m.focus != focusFiles || m.cursor != 0 {
				t.Fatalf("key=%s: expanded=%v focus=%v cursor=%d", step.key, m.isExpanded(folder), m.focus, m.cursor)
			}
		}
	}
}

func TestSinceVisitMarkerSurvivesLiveMarkerDecayAndIsWorktreeScoped(t *testing.T) {
	m := NewEmbedded(Local{})
	m.worktrees = []git.Worktree{{Path: "/a"}, {Path: "/b"}}
	m.files = []git.FileStatus{{Path: "a.txt", Code: " M"}}
	m.rebuildTree("")
	m = m.SetUnseen(map[string]map[string]bool{"/a": {"a.txt": true}})
	m.recent["a.txt"] = 1
	m.decay()
	view := ansi.Strip(strings.Join(m.treeItems(80), "\n"))
	if !strings.Contains(view, "◆") {
		t.Fatal(view)
	}
	m.wtIdx = 1
	view = ansi.Strip(strings.Join(m.treeItems(80), "\n"))
	if strings.Contains(view, "◆") {
		t.Fatal("marker leaked to another worktree")
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestCurrentNewLineIsTheLineUnderTheDiffCursor covers what "o" hands vim:
// the line being read, not line 1. Rows with no line of their own — the
// hunk header, an ✎ rationale — belong to the code below them.
func TestCurrentNewLineIsTheLineUnderTheDiffCursor(t *testing.T) {
	m := Model{src: Local{},
		diffLines: []diffLine{
			{kind: '@', text: "@@ -1,3 +1,4 @@"},
			{kind: ' ', text: " one", newLine: 1},
			{kind: 'w', text: "  ✎ why the next line changed"},
			{kind: '+', text: "+two", newLine: 2},
			{kind: ' ', text: " three", newLine: 3},
		},
	}

	for _, c := range []struct{ cursor, want int }{
		{0, 1}, // hunk header: the first line it introduces
		{1, 1},
		{2, 2}, // rationale: the line it explains, which follows it
		{3, 2},
		{4, 3},
	} {
		m.diffCursor = c.cursor
		if got := m.currentNewLine(); got != c.want {
			t.Errorf("cursor %d: got line %d, want %d", c.cursor, got, c.want)
		}
	}

	// Nothing selected in an empty diff: no +N argument at all, rather than
	// vim being sent to a line that doesn't exist.
	empty := Model{src: Local{}}
	if got := empty.currentNewLine(); got != 0 {
		t.Errorf("empty diff: got line %d, want 0", got)
	}
}

// TestEditorOpensTheFileOnTheLineBeingRead covers the o key handing the
// editor the real worktree path and the line the cursor is on.
func TestEditorOpensTheFileOnTheLineBeingRead(t *testing.T) {
	m := Model{src: Local{},
		worktrees: []git.Worktree{{Path: "/wt"}},
		tree:      []*treeNode{{name: "src/a.go", path: "src/a.go"}},
		diffLines: []diffLine{{kind: '+', text: "+x", newLine: 42}},
	}
	m.diffCursor = 0

	path, line, ok := m.editorTarget()
	if !ok {
		t.Fatal("expected the selected file to be openable")
	}
	if want := filepath.FromSlash("/wt/src/a.go"); path != want || line != 42 {
		t.Fatalf("got %q line %d, want %q line 42", path, line, want)
	}

	// Nothing selected: no editor at all, rather than one on a directory.
	empty := Model{src: Local{}}
	if _, _, ok := empty.editorTarget(); ok {
		t.Fatal("expected no editor command when no file is selected")
	}
}

// TestHidingIgnoredFilesLeavesTheFileListAlone covers the filter working on
// a copy: filtering m.files in place corrupted it for every later refresh.
func TestHidingIgnoredFilesLeavesTheFileListAlone(t *testing.T) {
	files := []git.FileStatus{{Path: "a.go"}, {Path: "dist/x.js"}, {Path: "b.go"}}
	if got := hideIgnoredFiles(files); len(got) != 2 {
		t.Fatalf("kept %v", got)
	}
	if files[1].Path != "dist/x.js" || files[2].Path != "b.go" {
		t.Fatalf("the list filtered was changed: %v", files)
	}
}

// TestEditingAChangedFileReloadsItsDiff covers an agent carrying on with a
// file already in the change: the list stays as it was, the diff must not.
func TestEditingAChangedFileReloadsItsDiff(t *testing.T) {
	parent := setupJumpRepo(t, map[string]string{"a.go": "package a\n"}, nil)
	repo := filepath.Join(parent, "repo")
	writeFile(t, filepath.Join(repo, "a.go"), "package a\n\nvar first = 1\n")

	m := pinned(t, repo)
	if path, ok := m.currentFile(); !ok || path != "a.go" {
		t.Fatalf("setup: on %q", path)
	}
	if !strings.Contains(m.diff, "first") {
		t.Fatalf("setup: diff %q", m.diff)
	}

	writeFile(t, filepath.Join(repo, "a.go"), "package a\n\nvar first = 1\nvar second = 2\n")
	m = m.settle(m.refreshFiles())
	if !strings.Contains(m.diff, "second") {
		t.Fatalf("the diff was not reloaded after the edit:\n%s", m.diff)
	}
	if m.recent["a.go"] == 0 {
		t.Fatal("the edit should mark the file as just touched")
	}
}

// TestOverviewCountsInTheBackground covers the overview opening at once
// and its counts arriving afterwards, for the overview they were made for.
func TestOverviewCountsInTheBackground(t *testing.T) {
	parent := setupJumpRepo(t, map[string]string{"a.go": "package a\n"}, map[string]string{"b.go": "package b\n"})
	m := pinned(t, filepath.Join(parent, "repo"))
	cmd := m.toggleOverview()
	if !m.overview || len(m.ovItems) != 0 || !strings.Contains(stripANSI(m.View().Content), "listing the worktrees") {
		t.Fatalf("expected the overview open, listing, got %+v", m.ovItems)
	}
	nm, cmd := m.Update(cmd())
	m = nm.(Model)
	if len(m.ovItems) != 1 || m.ovItems[0].counted {
		t.Fatalf("expected one uncounted item once listed, got %+v", m.ovItems)
	}
	msg := cmd()
	stale := msg.(ovStatsMsg)
	stale.token--
	if m = m.send(stale); m.ovItems[0].counted {
		t.Fatal("counts for an earlier overview must be dropped")
	}
	m = m.send(msg)
	if it := m.ovItems[0]; !it.counted || it.files != 1 || it.add != 1 {
		t.Fatalf("counts %+v, want 1 file +1", it)
	}
}

func (m Model) send(msg tea.Msg) Model {
	nm, cmd := m.Update(msg)
	return nm.(Model).settle(cmd)
}

// settle runs cmd, and what the panel does with its answers, as the
// program would: the file list and diff refreshed in the background come
// back. A command that waits longer (a tick, the next change on a watch)
// is left, but not a file list or diff the panel still waits for, however
// slow the machine.
func init() {
	// settle waits for every command, the one saying a diff is slow too.
	diffSlowAfter = time.Millisecond
	diffSettle = time.Millisecond
}

func (m Model) settle(cmd tea.Cmd) Model {
	// The commands run side by side, so the ones that wait (a tick, the
	// watch) cost one wait between them, not one each.
	got := make(chan tea.Msg, 64)
	pending := 0
	run := func(c tea.Cmd) {
		pending++
		go func() { got <- c() }()
	}
	if cmd != nil {
		run(cmd)
	}
	giveUp := time.Now().Add(20 * time.Second)
	for pending > 0 {
		select {
		case msg := <-got:
			pending--
			switch msg := msg.(type) {
			case tea.BatchMsg:
				for _, c := range msg {
					if c != nil {
						run(c)
					}
				}
			case filesMsg, diffMsg, foundMsg, diffSettledMsg, projectMsg, pinnedMsg, ovListMsg, ovStatsMsg:
				nm, next := m.Update(msg)
				m = nm.(Model)
				if next != nil {
					run(next)
				}
			}
		case <-time.After(300 * time.Millisecond):
			if !m.diffPending && !m.filesBusy {
				return m
			}
			if time.Now().After(giveUp) {
				panic(fmt.Sprintf("settle: still loading after 20s: diffPending %v, filesBusy %v", m.diffPending, m.filesBusy))
			}
		}
	}
	return m
}

// TestAskTurnsWhereYouStandIntoAMessage covers ? and s: a message for the
// worktree's agent about the line, the file or the whole change, with the
// question left for the user to write after s.
func TestAskTurnsWhereYouStandIntoAMessage(t *testing.T) {
	m := Model{src: Local{},
		focus: focusDiff, height: 40, curWT: "/wt",
		worktrees: []git.Worktree{{Path: "/wt"}},
		diffLines: []diffLine{
			{kind: '@', text: "@@ -1,2 +1,2 @@"},
			{kind: '+', text: "+x := clamp(v, 0, 9)", newLine: 12},
		},
		diffCursor: 1,
	}
	msg := agentText(t, m.askSelected(false))
	if msg.Dir != "/wt" || !strings.Contains(msg.Text, "`x := clamp(v, 0, 9)`") ||
		!strings.Contains(msg.Text, ":12") || !strings.Contains(msg.Text, lineQuestion) {
		t.Errorf("? on a line: %#v", msg)
	}
	if msg := agentText(t, m.askSelected(true)); !strings.HasSuffix(msg.Text, ": ") {
		t.Errorf("s should leave the question to the user: %q", msg.Text)
	}

	m.diffCursor = 0
	if cmd := m.askSelected(false); cmd != nil {
		t.Error("a hunk header is not a line to ask about")
	}
}

// TestEmptyChangeOffersTheBranch covers a branch whose work is all
// committed: the file pane says why it is empty, and its button (or b)
// shows the branch against its base, deleted files included.
func TestEmptyChangeOffersTheBranch(t *testing.T) {
	parent := setupJumpRepo(t, map[string]string{"gone.sh": "echo hi\n"}, nil)
	repo := filepath.Join(parent, "repo")
	runGit(t, repo, "branch", "-M", "main")
	runGit(t, repo, "checkout", "-q", "-b", "feat")
	runGit(t, repo, "rm", "-q", "gone.sh")
	runGit(t, repo, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "-m", "drop")

	m := NewEmbedded(Local{})
	m = pinNow(t, m, []Pin{{Repo: repo, Path: repo}})
	m = m.send(tea.WindowSizeMsg{Width: 100, Height: 40})
	m.refreshFiles()
	if got := stripANSI(m.View().Content); !strings.Contains(got, "No uncommitted changes") ||
		!strings.Contains(got, "b: show the branch vs main") {
		t.Fatalf("an empty change should explain itself:\n%s", got)
	}

	l := m.layout(100, 40)
	_, button := m.emptyFiles()
	cmd := m.handleMouse(tea.MouseClickMsg{X: l.files.x + 3, Y: l.files.y + 2 + m.filesHeader() + button, Button: tea.MouseLeft})
	m = m.settle(cmd)
	if !m.showBase || len(m.files) != 1 || m.files[0].Path != "gone.sh" || m.files[0].Code[0] != 'D' {
		t.Fatalf("the button should show the branch, deletion included: base %v files %v", m.showBase, m.files)
	}
}

// The machine watches one worktree at a time: a watch put on another ends
// the panel's, which reads its worktree as it comes again.
func TestWatchOnAnotherWorktreeEndsThePanels(t *testing.T) {
	m := Model{curWT: "/w/a"}
	m = m.Watching("/w/a", true)
	if !m.watching {
		t.Fatal("the watch on its worktree is the panel's")
	}
	m = m.Watching("/w/b", false)
	if !m.watching {
		t.Fatal("another worktree's watch failing leaves the panel's")
	}
	m = m.Watching("/w/b", true)
	if m.watching {
		t.Fatal("a watch put on another worktree ends the panel's")
	}
}
