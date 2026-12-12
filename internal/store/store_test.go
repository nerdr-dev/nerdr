package store

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func gitRepo(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "myrepo")
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	real, _ := filepath.EvalSymlinks(dir)
	return real
}

// TestDirFollowsTheSetting covers the three places notes can be kept.
func TestDirFollowsTheSetting(t *testing.T) {
	repo := gitRepo(t)
	t.Cleanup(func() { SetDataDir("") })

	SetDataDir("")
	if got, want := Dir(repo), filepath.Join(repo, ".git", "nerdr"); got != want {
		t.Errorf("default: %s, want %s", got, want)
	}
	SetDataDir(".nerdr")
	if got, want := Dir(repo), filepath.Join(repo, ".nerdr"); got != want {
		t.Errorf("relative: %s, want %s", got, want)
	}
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(filepath.Join(repo, ".git"))))
	SetDataDir("/srv/notes")
	if got, want := Dir(repo), filepath.Join("/srv/notes/repos", id); got != want {
		t.Errorf("absolute: %s, want %s", got, want)
	}
	home, _ := os.UserHomeDir()
	SetDataDir("~/notes")
	if got, want := Dir(repo), filepath.Join(home, "notes", "repos", id); got != want {
		t.Errorf("~: %s, want %s", got, want)
	}
}

// TestExcludeIsWrittenOnce covers keeping nerdr's files out of git without
// piling up the same line on every start.
func TestExcludeIsWrittenOnce(t *testing.T) {
	repo := gitRepo(t)
	for range 3 {
		if err := Exclude(repo, "/.nerdr/"); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(filepath.Join(repo, ".git", "info", "exclude"))
	if n := strings.Count(string(data), "/.nerdr/\n"); n != 1 {
		t.Fatalf("the pattern is there %d times:\n%s", n, data)
	}
	if err := os.MkdirAll(filepath.Join(repo, ".nerdr"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(repo, ".nerdr", "why.jsonl"), []byte("{}\n"), 0o644)
	if out, _ := exec.Command("git", "-C", repo, "status", "--porcelain").Output(); len(out) != 0 {
		t.Fatalf("git still sees it: %s", out)
	}
}

// TestBranchCreatedOnlyFromTheFirstLine covers telling when a branch was
// made: only a reflog that still starts at the branch's creation says.
func TestBranchCreatedOnlyFromTheFirstLine(t *testing.T) {
	repo := gitRepo(t)
	for _, args := range [][]string{
		{"-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "init"},
		{"branch", "feature/x"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	if c, ok := BranchCreated(repo, "feature/x"); !ok || time.Since(c) > time.Minute {
		t.Fatalf("created %v ok=%v", c, ok)
	}
	if _, ok := BranchCreated(repo, "nope"); ok {
		t.Fatal("a branch with no reflog has no known creation")
	}
	if _, ok := BranchCreated(repo, "../../HEAD"); ok {
		t.Fatal("a name outside refs/heads must not be read")
	}

	// Its first lines expired: the oldest line left is not the creation.
	log := filepath.Join(repo, ".git", "logs", "refs", "heads", "feature", "x")
	data, _ := os.ReadFile(log)
	expired := strings.Replace(string(data), strings.Repeat("0", 40), strings.Repeat("1", 40), 1)
	if err := os.WriteFile(log, []byte(expired), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := BranchCreated(repo, "feature/x"); ok {
		t.Fatal("an expired reflog must not pass for the creation")
	}
}

// A line too long to be a record is passed over, and the records after
// it are still read.
func TestReadLinesPassesOverALineTooLong(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.jsonl")
	data := "first\n" + strings.Repeat("x", maxLine+10) + "\nlast\n"
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	var got []string
	ReadLines(path, func(b []byte) { got = append(got, string(b)) })
	if len(got) != 2 || got[0] != "first" || got[1] != "last" {
		t.Errorf("read %d lines, %.20q", len(got), got)
	}
}

func TestAbsoluteDataIsolation(t *testing.T) {
	a, b := gitRepo(t), gitRepo(t)
	SetDataDir(t.TempDir())
	defer SetDataDir("")
	if err := Append(filepath.Join(DataDir, "myrepo", "why.jsonl"), "legacy"); err != nil {
		t.Fatal(err)
	}
	if Dir(a) == "" || Dir(b) == "" || Dir(a) == Dir(b) {
		t.Fatal("same-name repositories share records")
	}
	if err := Append(Path(a, "why.jsonl"), "only a"); err != nil {
		t.Fatal(err)
	}
	ReadLines(Path(b, "why.jsonl"), func([]byte) { t.Error("read records from another repository") })
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(a, alias); err != nil {
		t.Fatal(err)
	}
	if Dir(alias) != Dir(a) {
		t.Fatal("alias has different records")
	}
}

func TestDirAfterInitAndNestedInit(t *testing.T) {
	SetDataDir("./.nerdr")
	defer SetDataDir("")
	root := t.TempDir()
	child := filepath.Join(root, "child")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	if got := Dir(child); got != "" {
		t.Fatalf("before init: %s", got)
	}
	for _, dir := range []string{root, child} {
		if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		if got := Dir(child); got != filepath.Join(dir, ".nerdr") {
			t.Fatalf("after init %s: %s", dir, got)
		}
		if got := CommonDir(child); got != filepath.Join(dir, ".git") {
			t.Fatalf("wrong common dir %s", got)
		}
	}
}

func TestExcludeLiteralDataDir(t *testing.T) {
	repo := gitRepo(t)
	defer SetDataDir("")
	for _, name := range []string{"./.nerdr", "nested/../[abc]*?", "notes with spaces"} {
		SetDataDir(name)
		if err := ExcludeData(repo); err != nil {
			t.Fatal(err)
		}
		file := Path(repo, "why.jsonl")
		if err := Append(file, "private"); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("git", "-C", repo, "check-ignore", "--", file).CombinedOutput(); err != nil {
			t.Errorf("%s visible: %v %s", name, err, out)
		}
	}
	if err := exec.Command("git", "-C", repo, "check-ignore", "--", "abc/file").Run(); err == nil {
		t.Error("pattern hid unrelated file")
	}
	for _, name := range []string{".", "../outside", "notes\nmore"} {
		SetDataDir(name)
		if ExcludeData(repo) == nil || Dir(repo) != "" {
			t.Errorf("accepted %q", name)
		}
	}
}

func TestAppendReadableLimits(t *testing.T) {
	p := filepath.Join(t.TempDir(), "notes")
	if err := Append(p, strings.Repeat("x", maxLine-3)); err != nil {
		t.Fatal(err)
	}
	if err := Append(p, strings.Repeat("x", maxLine-2)); err == nil {
		t.Fatal("accepted oversized line")
	}
	count := 0
	ReadLines(p, func([]byte) { count++ })
	if count != 1 {
		t.Fatalf("read %d lines", count)
	}
	if err := os.Truncate(p, maxRecordsBytes-3); err != nil {
		t.Fatal(err)
	}
	if err := Append(p, ""); err != nil {
		t.Fatal(err)
	}
	if err := Append(p, ""); err == nil {
		t.Fatal("accepted oversized file")
	}
	if st, err := os.Stat(p); err != nil || st.Size() != maxRecordsBytes {
		t.Fatalf("size changed: %v %v", st, err)
	}
}
