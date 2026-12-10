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
// tab's repository has, deps/… beside deps, is refused while the agent
// can still rename it, in a tab on one repository and in one on several,
// where only those the part is for are looked at.
func TestBranchClashesRefusesBeforeSending(t *testing.T) {
	git := func(dir string, args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	root := t.TempDir()
	for _, r := range []string{"api", "web"} {
		dir := filepath.Join(root, r)
		git(root, "init", "-q", "-b", "deps", dir)
		git(dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "init")
	}
	git(filepath.Join(root, "web"), "branch", "-m", "deps", "main")

	err := branchClashes(filepath.Join(root, "api"), []spinoff.Part{{Branch: "deps/charm-v2"}, {Branch: "charm-v2"}})
	want := "deps/charm-v2: branch: branch deps exists, so no branch can be named deps/…; pick another name, such as deps-charm-v2"
	if err == nil || err.Error() != want {
		t.Fatalf("one repository: %v, want %q", err, want)
	}
	err = branchClashes(root, []spinoff.Part{{Branch: "deps/charm-v2"}})
	if err == nil || !strings.HasPrefix(err.Error(), "deps/charm-v2: branch in api: branch deps exists") {
		t.Fatalf("several repositories: %v", err)
	}
	if err := branchClashes(root, []spinoff.Part{{Branch: "deps/charm-v2", Repos: []string{"web"}}}); err != nil {
		t.Fatalf("a part for web alone: %v", err)
	}
}
