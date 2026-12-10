package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nerdr-dev/nerdr/internal/spinoff"
)

// TestPromptCommandsRunInTheShell: the commands printed for the prompts
// to come run as printed, the prompt written in place of …, and send it
// alone.
func TestPromptCommandsRunInTheShell(t *testing.T) {
	parts := []spinoff.Part{{Branch: "fix-a"}, {Branch: "fix-b", Prompt: "Do B."}}
	cmds := promptCommands(parts, map[string]string{"fix-a": "3f9a01bc", "fix-b": "0badc0de"})
	if strings.Contains(cmds, "0badc0de") {
		t.Fatalf("a command for a part with its prompt:\n%s", cmds)
	}
	_, script, _ := strings.Cut(cmds, "fix-a:\n")
	script = strings.Replace(script, "…", "Do A.\nAnd test it.", 1) + "echo after\n"
	bin := filepath.Join(t.TempDir(), "nerdr")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"args: $*\"\ncat\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", script)
	cmd.Env = append(os.Environ(), "NERDR_BIN="+bin)
	out, err := cmd.CombinedOutput()
	if want := "args: spinoff --prompt 3f9a01bc -\nDo A.\nAnd test it.\nafter\n"; err != nil || string(out) != want {
		t.Fatalf("ran as %q (%v), want %q; the commands:\n%s", out, err, want, cmds)
	}
}

// TestBranchClashesRefusesBeforeSending: a part named under a branch the
// repository it is for has, deps/… beside deps, is refused while the agent
// can still rename it, as is one under another part's in the same
// repository. The repositories looked at are those nerdr makes the part
// in: those it names, else those its commits are in.
func TestBranchClashesRefusesBeforeSending(t *testing.T) {
	t.Setenv("NERDR_WORKTREES", "") // the tab's these tests run in, if any
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	root := t.TempDir()
	for _, r := range []string{"api", "web"} {
		dir := filepath.Join(root, r)
		git(root, "init", "-q", "-b", "deps", dir)
		git(dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", r)
	}
	api, web := filepath.Join(root, "api"), filepath.Join(root, "web")
	git(web, "branch", "-m", "deps", "main")
	inWeb := git(web, "rev-parse", "HEAD")

	for _, tc := range []struct {
		name  string
		cwd   string
		parts []spinoff.Part
		want  string // "" for none
	}{
		{"under the tab's own branch", api, []spinoff.Part{{Branch: "deps/charm-v2"}, {Branch: "charm-v2"}},
			"deps/charm-v2: branch: branch deps exists, so no branch can be named deps/…; pick another name, such as deps-charm-v2"},
		{"in a tab on several, all of them", root, []spinoff.Part{{Branch: "deps/charm-v2"}},
			"deps/charm-v2: branch in api: branch deps exists"},
		{"named for web alone", root, []spinoff.Part{{Branch: "deps/charm-v2", Repos: []string{"web"}}}, ""},
		{"with commits in web alone", root, []spinoff.Part{{Branch: "deps/charm-v2", Commits: []string{inWeb}}}, ""},
		{"named for another repository", api, []spinoff.Part{{Branch: "deps/charm-v2", Repos: []string{"elsewhere"}}}, ""},
		{"named for the tab's by its own name", api, []spinoff.Part{{Branch: "deps/charm-v2", Repos: []string{"api"}}},
			"deps/charm-v2: branch: branch deps exists"},
		{"under an earlier part's", api, []spinoff.Part{{Branch: "fix"}, {Branch: "fix/x"}},
			"fix/x: branch: an earlier part's is fix"},
		{"over an earlier part's", api, []spinoff.Part{{Branch: "a/b"}, {Branch: "a"}},
			"a: branch: an earlier part's is a/b"},
		{"under an earlier part's, both for a repository not the tab's", api,
			[]spinoff.Part{{Branch: "fix", Repos: []string{"web"}}, {Branch: "fix/x", Repos: []string{"web"}}},
			"fix/x: branch in web: an earlier part's is fix"},
		{"beside an earlier part's, each for a repository not the tab's", api,
			[]spinoff.Part{{Branch: "fix", Repos: []string{"web"}}, {Branch: "fix/x", Repos: []string{"docs"}}}, ""},
		{"beside an earlier part's in another repository", root,
			[]spinoff.Part{{Branch: "fix", Repos: []string{"api"}}, {Branch: "fix/x", Repos: []string{"web"}}}, ""},
	} {
		_, err := branchClashes(tc.cwd, tc.parts)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case tc.want != "" && (err == nil || !strings.HasPrefix(err.Error(), tc.want)):
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}

	// The tab's worktrees, as nerdr gave them, wherever the agent stands.
	t.Setenv("NERDR_WORKTREES", `["`+api+`","`+web+`"]`)
	if _, err := branchClashes(t.TempDir(), []spinoff.Part{{Branch: "deps/charm-v2"}}); err == nil ||
		!strings.HasPrefix(err.Error(), "deps/charm-v2: branch in api: branch deps exists") {
		t.Fatalf("from outside the tab: %v", err)
	}
	if _, err := branchClashes(web, []spinoff.Part{{Branch: "deps/charm-v2"}}); err == nil {
		t.Fatal("from one of the tab's repositories, the others went unseen")
	}
	t.Setenv("NERDR_WORKTREES", "")

	// One of origin's in the way, as last fetched, is noted, not refused.
	git(web, "update-ref", "refs/remotes/origin/fix", "HEAD")
	notes, err := branchClashes(web, []spinoff.Part{{Branch: "fix/x"}})
	if err != nil || len(notes) != 1 || !strings.Contains(notes[0], "origin has a branch fix") {
		t.Fatalf("origin's: %q, %v", notes, err)
	}
}
