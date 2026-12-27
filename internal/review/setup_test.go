package review

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/nerdr-dev/nerdr/internal/git"

	tea "charm.land/bubbletea/v2"
)

// TestAgentSetupIsMarked: a changed file that sets up the agents is marked
// in the list, counted in its title, filtered out or not, and the diff
// says what it sets up; other files have none of it.
func TestAgentSetupIsMarked(t *testing.T) {
	parent := setupJumpRepo(t, map[string]string{"a.go": "package a\n"}, nil)
	repo := filepath.Join(parent, "repo")
	writeFile(t, filepath.Join(repo, "a.go"), "package a\n\nvar first = 1\n")

	m := NewEmbedded(Local{})
	m = m.send(tea.WindowSizeMsg{Width: 110, Height: 30})
	m = pinNow(t, m, []Pin{{Repo: repo, Path: repo}})
	if view := stripANSI(m.View().Content); strings.Contains(view, setupMark) {
		t.Fatalf("marked with no setup changed:\n%s", view)
	}

	if err := writeFileDirs(filepath.Join(repo, ".claude", "settings.json"), "{}\n"); err != nil {
		t.Fatal(err)
	}
	m = NewEmbedded(Local{})
	m = m.send(tea.WindowSizeMsg{Width: 110, Height: 30})
	m = pinNow(t, m, []Pin{{Repo: repo, Path: repo}})
	view := stripANSI(m.View().Content)
	if !strings.Contains(view, "settings.json ⚙") || strings.Contains(view, "a.go ⚙") || !strings.Contains(view, "⚙ 1 agent setup · ") {
		t.Fatalf("the list:\n%s", view)
	}
	for i, r := range m.flatRows() {
		if r.node.path == ".claude/settings.json" {
			m.cursor = i
		}
	}
	if view := stripANSI(m.View().Content); !strings.Contains(view, "[⚙ agent setup: settings, permissions and hooks]") {
		t.Fatalf("the diff's title:\n%s", view)
	}
	m.filter = "a.go"
	m.rebuildTree("")
	if view := stripANSI(m.View().Content); strings.Contains(view, "settings.json") || !strings.Contains(view, "⚙ 1 agent setup · ") {
		t.Fatalf("filtered:\n%s", view)
	}

	// Beside the diff the list is narrow, and its title cut: the count is
	// in what is left, before the names.
	m = m.send(tea.WindowSizeMsg{Width: 130, Height: 30})
	m.alone = true
	m.name, m.showBase, m.baseRef = "repo", true, "feature/a-long-name-of-a-base"
	if !m.sideBySide(130) {
		t.Fatal("not side by side")
	}
	if view := stripANSI(m.View().Content); strings.Contains(view, m.baseRef) || !strings.Contains(view, "⚙ 1 agent setup · ") {
		t.Fatalf("filtered, side by side:\n%s", view)
	}
}

// TestAgentSetupIsNotHidden: setup in a folder named as built files are is
// listed, and so is a file moved from where it was setup.
func TestAgentSetupIsNotHidden(t *testing.T) {
	got := hideIgnoredFiles([]git.FileStatus{
		{Path: ".claude/skills/build/SKILL.md"},
		{Path: "dist/old.md", OldPath: "CLAUDE.md", Code: "R "},
		{Path: "dist/edited.md", OldPath: "AGENTS.md", Code: "RM"},
		{Path: "dist/copy.md", OldPath: "CLAUDE.md", Code: "C "},
		{Path: "dist/x.js"},
		{Path: "node_modules/p/CLAUDE.md"},
	})
	if len(got) != 3 || setupPart(got[0]) != "skills" || setupPart(got[1]) != "instructions" || setupPart(got[2]) != "instructions" {
		t.Fatalf("kept %v", got)
	}
}
