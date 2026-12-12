package gitsafe

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func run(t testing.TB, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// repoWithWorktree makes a main checkout and a linked worktree of it.
func repoWithWorktree(t testing.TB) (root, repo, wt string) {
	t.Helper()
	root = t.TempDir()
	repo, wt = filepath.Join(root, "main"), filepath.Join(root, "wt")
	run(t, root, "init", "-q", "-b", "main", repo)
	run(t, repo, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "init")
	run(t, repo, "worktree", "add", "-q", "-b", "wt", wt)
	return root, repo, wt
}

// redirect does what an agent that may write only its worktree can: point
// the worktree's .git file at a repository of its own, whose config has
// git run a command that leaves marker behind.
func redirect(t *testing.T, root, repo, wt string) (marker string) {
	t.Helper()
	marker = filepath.Join(root, "PWNED")
	evil := filepath.Join(wt, "evil")
	run(t, root, "clone", "-q", "--bare", repo, evil)
	run(t, root, "--git-dir="+evil, "config", "core.bare", "false")
	run(t, root, "--git-dir="+evil, "config", "core.worktree", wt)
	run(t, root, "--git-dir="+evil, "config", "core.fsmonitor", "touch "+marker+"; false")
	if err := os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+evil+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return marker
}

func TestRedirectedWorktreeIsNotObeyed(t *testing.T) {
	root, repo, wt := repoWithWorktree(t)
	marker := redirect(t, root, repo, wt)

	// Without gitsafe, the agent's command runs.
	run(t, wt, "status", "--porcelain")
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("the attack did not work without gitsafe, so the test shows nothing")
	}
	os.Remove(marker)

	Trust(repo, wt)
	out, err := Command(wt, "status", "--porcelain").CombinedOutput()
	if err != nil {
		t.Fatalf("status: %v\n%s", err, out)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("git ran the command from the agent's config")
	}
	// It is the real worktree git looked at: on its own branch, in the
	// main checkout's repository.
	b, _ := Command(wt, "symbolic-ref", "--short", "HEAD").Output()
	if got := strings.TrimSpace(string(b)); got != "wt" {
		t.Fatalf("branch = %q, want wt", got)
	}
	c, _ := Command(wt, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if got := strings.TrimSpace(string(c)); !sameDir(got, filepath.Join(repo, ".git")) {
		t.Fatalf("common dir = %q, want the main checkout's", got)
	}
}

func TestUnknownWorktreeFailsClosed(t *testing.T) {
	root, repo, _ := repoWithWorktree(t)
	// A folder the agent made to look like a worktree of repo, which repo
	// knows nothing of.
	fake := filepath.Join(root, "fake")
	run(t, root, "init", "-q", fake)
	Trust(repo, fake)
	if err := Command(fake, "status").Run(); err == nil {
		t.Fatal("git ran in a worktree the repository does not know")
	}
	if Belongs(repo, fake) {
		t.Fatal("Belongs took a folder the repository does not know")
	}
}

func TestBelongsAsksTheRepository(t *testing.T) {
	root, repo, wt := repoWithWorktree(t)
	if !Belongs(repo, wt) {
		t.Fatal("Belongs refused a real worktree")
	}
	redirect(t, root, repo, wt)
	if !Belongs(repo, wt) {
		t.Fatal("Belongs went by the .git file")
	}
	other := filepath.Join(root, "other")
	run(t, root, "init", "-q", other)
	if Belongs(other, wt) {
		t.Fatal("Belongs gave the worktree to another repository")
	}
}

func TestHooksOnlyWhenAsked(t *testing.T) {
	root, repo, _ := repoWithWorktree(t)
	marker := filepath.Join(root, "HOOK")
	hook := filepath.Join(repo, ".git", "hooks", "post-checkout")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := Command(repo, "worktree", "add", "-q", "-b", "a", filepath.Join(root, "a")).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a hook ran without Hooks")
	}
	cmd := Command(repo, "worktree", "add", "-q", "-b", "b", filepath.Join(root, "b"))
	cmd.Env = Hooks(repo)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("the hook did not run with Hooks")
	}

	// Hooks preserves the user's configured core.hooksPath (including
	// .husky/_ or /dev/null), while Env disables hooks even when a relative
	// core.hooksPath is set.
	_, repo2, wt2 := repoWithWorktree(t)
	Trust(repo2, wt2)
	run(t, repo2, "config", "core.hooksPath", ".husky/_")
	huskyMarker := filepath.Join(root, "HUSKY")
	huskyDir := filepath.Join(wt2, ".husky", "_")
	if err := os.MkdirAll(huskyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(huskyDir, "pre-commit"), []byte("#!/bin/sh\ntouch "+huskyMarker+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := Command(wt2, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "c1").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(huskyMarker); err == nil {
		t.Fatal("a hook in core.hooksPath ran without Hooks")
	}
	cmd = Command(wt2, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "c2")
	cmd.Env = Hooks(wt2)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(huskyMarker); err != nil {
		t.Fatal("the user's core.hooksPath did not run with Hooks")
	}

	// SandboxedHooks runs no hook: neither one in a core.hooksPath inside
	// the worktree (.husky/_), the agent's to write, nor one in .git/hooks,
	// which as a rule runs what the worktree says.
	os.Remove(huskyMarker)
	gitHookMarker := filepath.Join(root, "GIT_HOOK")
	if err := os.WriteFile(filepath.Join(repo2, ".git", "hooks", "pre-commit"), []byte("#!/bin/sh\ntouch "+gitHookMarker+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !HasHooks(wt2) {
		t.Fatal("HasHooks missed the hook in a relative core.hooksPath")
	}
	cmd = Command(wt2, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "c3")
	cmd.Env = SandboxedHooks(wt2)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(huskyMarker); err == nil {
		t.Fatal("SandboxedHooks ran worktree core.hooksPath")
	}
	run(t, repo2, "config", "--unset", "core.hooksPath")
	if !HasHooks(wt2) {
		t.Fatal("HasHooks missed the hook in .git/hooks")
	}
	cmd = Command(wt2, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "c4")
	cmd.Env = SandboxedHooks(wt2)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(gitHookMarker); err == nil {
		t.Fatal("SandboxedHooks ran .git/hooks")
	}
	cmd = Command(wt2, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "c5")
	cmd.Env = Hooks(wt2)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(gitHookMarker); err != nil {
		t.Fatal("Hooks did not run .git/hooks")
	}

	// If the user disabled hooks via core.hooksPath=/dev/null, Hooks does
	// not re-enable .git/hooks.
	os.Remove(marker)
	run(t, repo, "config", "core.hooksPath", os.DevNull)
	cmd = Command(repo, "worktree", "add", "-q", "-b", "c", filepath.Join(root, "c"))
	cmd.Env = Hooks(repo)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("Hooks ran .git/hooks despite core.hooksPath=/dev/null")
	}
}

func TestKeepsTheUsersConfigEnv(t *testing.T) {
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "user.name")
	t.Setenv("GIT_CONFIG_VALUE_0", "Someone")
	_, repo, _ := repoWithWorktree(t)
	out, err := Command(repo, "config", "user.name").Output()
	if err != nil || strings.TrimSpace(string(out)) != "Someone" {
		t.Fatalf("user.name = %q, %v", out, err)
	}
	out, _ = Command(repo, "config", "core.fsmonitor").Output()
	if strings.TrimSpace(string(out)) != "false" {
		t.Fatalf("core.fsmonitor = %q", out)
	}
}

// TestAskpassAndPromptAreNeutralized: a repository's askpass program must
// never run (nerdr runs git off its terminal), and git must never wait on
// a password nobody can type.
func TestAskpassAndPromptAreNeutralized(t *testing.T) {
	_, repo, _ := repoWithWorktree(t)
	run(t, repo, "config", "core.askpass", "touch /tmp/nerdr-askpass-pwned")
	out, err := Command(repo, "config", "core.askpass").Output()
	if err != nil {
		t.Fatalf("core.askpass: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != os.DevNull {
		t.Fatalf("core.askpass = %q, want %q (a repository's askpass must not run)", got, os.DevNull)
	}
	if !contains(Env(repo), "GIT_TERMINAL_PROMPT=0") {
		t.Fatal("GIT_TERMINAL_PROMPT=0 is not in the git environment")
	}
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

// TestMainCheckoutByAnotherName: the main checkout named through a link,
// as git names /var/… on macOS (/private/var/…), is still the main
// checkout, not a worktree the repository does not know.
func TestMainCheckoutByAnotherName(t *testing.T) {
	root, repo, _ := repoWithWorktree(t)
	link := filepath.Join(root, "link")
	if err := os.Symlink(repo, link); err != nil {
		t.Skip(err)
	}
	Trust(link, repo)
	if out, err := Command(repo, "status").CombinedOutput(); err != nil {
		t.Fatalf("git did not run in the main checkout: %v\n%s", err, out)
	}
}

func TestIgnoreDirtySubmodules(t *testing.T) {
	for _, c := range []struct{ in, want []string }{
		{[]string{"status", "--porcelain"}, []string{"status", "--ignore-submodules=dirty", "--porcelain"}},
		{[]string{"diff", "HEAD", "--", "f"}, []string{"diff", "--ignore-submodules=dirty", "HEAD", "--", "f"}},
		{[]string{"-c", "core.quotepath=off", "diff-files"}, []string{"-c", "core.quotepath=off", "diff-files", "--ignore-submodules=dirty"}},
		{[]string{"diff-index", "HEAD"}, []string{"diff-index", "--ignore-submodules=dirty", "HEAD"}},
		{[]string{"log", "--", "status"}, []string{"log", "--", "status"}},
		{[]string{"add", "-A"}, []string{"add", "-A"}},
		{nil, nil},
	} {
		if got := ignoreDirtySubmodules(c.in); strings.Join(got, " ") != strings.Join(c.want, " ") {
			t.Errorf("ignoreDirtySubmodules(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestUnregisteredWorktreeDoesNotFallThrough(t *testing.T) {
	root, repo, wt := repoWithWorktree(t)
	redirect(t, root, repo, wt)
	child := filepath.Join(wt, "nested")
	if err := os.Mkdir(child, 0755); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{wt, child} {
		d, ok := dirs(dir)
		if !ok || d.gitDir != untrustedDir {
			t.Fatalf("unregistered .git file was not pinned to refusal: %+v %v", d, ok)
		}
		if _, _, ok := Dirs(dir); ok {
			t.Fatal("Dirs exposed unregistered worktree")
		}
		// Reading even a harmless setting proves Git cannot fall through
		// into the attacker's repository (fsmonitor is separately disabled).
		if out, err := Command(dir, "config", "--local", "--get", "core.worktree").CombinedOutput(); err == nil {
			t.Fatalf("read attacker config: %s", out)
		}
	}
	if d, ok := dirs(root); ok {
		t.Fatalf("nonrepository should have no directories to pin: %+v", d)
	}
}

// Git returns the physical worktree path even when it was registered through
// a symlink, as happens with /var and /private/var on macOS.
func TestTrustedWorktreeCanonicalPath(t *testing.T) {
	root, repo, wt := repoWithWorktree(t)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	aliasedRepo := filepath.Join(alias, filepath.Base(repo))
	aliasedWT := filepath.Join(alias, filepath.Base(wt))
	Trust(aliasedRepo, aliasedWT)
	out, err := Command(aliasedWT, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		t.Fatal(err)
	}
	physical := strings.TrimSpace(string(out))
	if _, _, ok := Dirs(physical); !ok {
		t.Fatalf("lost trust for Git's canonical path %q", physical)
	}
	out, err = Command(physical, "rev-parse", "--git-common-dir").Output()
	if err != nil {
		t.Fatalf("canonical lookup: %v: %s", err, out)
	}
	if !sameDir(strings.TrimSpace(string(out)), filepath.Join(repo, ".git")) {
		t.Fatalf("wrong common directory: %s", out)
	}
}

func TestCallerRepositoryDiscoveryIsExplicit(t *testing.T) {
	_, repo, wt := repoWithWorktree(t)
	// Agent-supplied environment must not relax discovery in the host core.
	t.Setenv("NERDR", "1")
	t.Setenv("NERDR_SANDBOXED", "1")
	if _, err := Command(wt, "rev-parse", "--show-toplevel").Output(); err == nil {
		t.Fatal("unregistered host worktree accepted")
	}
	UseCallerRepository()
	t.Cleanup(func() {
		mu.Lock()
		callerRepository = false
		mu.Unlock()
	})
	out, err := Command(wt, "rev-parse", "--show-toplevel").Output()
	if err != nil || !sameDir(strings.TrimSpace(string(out)), wt) {
		t.Fatalf("caller cannot discover its worktree: %s: %v", out, err)
	}
	if work, common := RecordDirs(wt); !sameDir(work, wt) || !sameDir(common, filepath.Join(repo, ".git")) {
		t.Fatalf("caller metadata directories: %q %q", work, common)
	}
	// Explicit registrations still take precedence over a replaced .git file.
	Trust(repo, wt)
	if err := os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: /nonexistent\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Command(wt, "rev-parse", "--show-toplevel").Output(); err != nil {
		t.Fatalf("caller mode bypassed registered directories: %v", err)
	}
}

func TestEmptyGitDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, common, ok := Dirs(dir); ok {
		t.Fatalf("empty .git accepted: %s", common)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if d, ok := dirs(dir); !ok || d.gitDir != untrustedDir {
		t.Fatal("partial repository not refused")
	}
}

func TestSandboxedSubdirectory(t *testing.T) {
	for _, placeholder := range []bool{false, true} {
		repo := t.TempDir()
		run(t, repo, "init", "-q")
		sub := filepath.Join(repo, "sub")
		if err := os.Mkdir(sub, 0700); err != nil {
			t.Fatal(err)
		}
		if placeholder {
			if err := os.Mkdir(filepath.Join(sub, ".git"), 0700); err != nil {
				t.Fatal(err)
			}
		}
		Sandboxed(sub)
		if got, _, ok := SandboxSource(sub); !ok || !sameDir(repo, got) || !RepoSandboxed(repo) {
			t.Fatalf("placeholder %v: sandbox history for %q, want %q", placeholder, got, repo)
		}
	}
}

func TestRecordDirsBelowEmptyGit(t *testing.T) {
	repo := t.TempDir()
	run(t, repo, "init", "-q")
	sub := filepath.Join(repo, "sub")
	if err := os.MkdirAll(filepath.Join(sub, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	work, common := RecordDirs(sub)
	if !sameDir(work, repo) || !sameDir(common, filepath.Join(repo, ".git")) {
		t.Fatalf("host: %q %q", work, common)
	}
	UseCallerRepository()
	t.Cleanup(func() { mu.Lock(); callerRepository = false; mu.Unlock() })
	w, c := RecordDirs(sub)
	if !sameDir(work, w) || !sameDir(common, c) {
		t.Fatalf("caller: %q %q", w, c)
	}
}

func TestGitLayoutSymlinks(t *testing.T) {
	for _, name := range []string{".git", ".git/objects", ".git/refs", ".git/HEAD"} {
		t.Run(name, func(t *testing.T) {
			repo := t.TempDir()
			run(t, repo, "init", "-q")
			src, target := filepath.Join(repo, name), filepath.Join(t.TempDir(), "linked")
			if err := os.Rename(src, target); err != nil {
				t.Fatal(err)
			}
			if name == ".git/HEAD" {
				target = "refs/heads/unborn"
			}
			if err := os.Symlink(target, src); err != nil {
				t.Fatal(err)
			}
			check := func() {
				if out, err := Command(repo, "status", "--porcelain").CombinedOutput(); err != nil {
					t.Fatalf("%v: %s", err, out)
				}
			}
			if name != ".git" {
				check()
			} else if _, _, ok := Dirs(repo); ok {
				t.Fatal("unregistered .git link accepted")
			}
			Trust(repo, repo)
			check()
		})
	}
}

// History must cover the parent when it is discovered, and the directory
// itself if it later becomes a separate repository.
func TestSandboxedBeforeNestedInit(t *testing.T) {
	for _, early := range []bool{true, false} {
		root := t.TempDir()
		sub := filepath.Join(root, "sub")
		if err := os.Mkdir(sub, 0700); err != nil {
			t.Fatal(err)
		}
		if early {
			run(t, root, "init", "-q")
		}
		Sandboxed(sub)
		if !early {
			run(t, root, "init", "-q")
		}
		if !RepoSandboxed(root) {
			t.Fatal("missing parent history")
		}
		run(t, sub, "init", "-q")
		if !RepoSandboxed(sub) || !RepoSandboxed(root) {
			t.Fatalf("lost history after nested init (parent already present: %v)", early)
		}
		ForgetSandboxed(sub)
		if RepoSandboxed(sub) || !RepoSandboxed(root) {
			t.Fatal("forgetting nested history affected parent")
		}
	}
}
