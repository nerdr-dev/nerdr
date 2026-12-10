package forge

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// gitIn runs git in dir for a test, and answers with what it printed.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// withFetchHead sets FetchHead to f for the test.
func withFetchHead(t *testing.T, f func(dir, ref string) error) {
	t.Helper()
	old := FetchHead
	t.Cleanup(func() { FetchHead = old })
	FetchHead = f
}

// Two looks at the same PR while its head is fetched start one fetch: the
// second waits for the first.
func TestHaveHeadFetchesOnce(t *testing.T) {
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "main")
	gitIn(t, dir, "commit", "-q", "--allow-empty", "-m", "base")
	head := strings.Repeat("ab", 20)

	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	withFetchHead(t, func(string, string) error {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		return nil
	})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); HaveHead(dir, head, "refs/pull/1/head") }()
	<-started
	second := make(chan struct{})
	go func() { HaveHead(dir, head, "refs/pull/1/head"); close(second) }()
	select {
	case <-second:
		t.Fatal("the second look did not wait for the fetch running")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	wg.Wait()
	<-second
	if n := calls.Load(); n != 1 {
		t.Fatalf("fetched %d times, want 1", n)
	}
	// The fetch did not bring the head: it is not asked for again soon.
	HaveHead(dir, head, "refs/pull/1/head")
	if n := calls.Load(); n != 1 {
		t.Fatalf("fetched again right after a failed fetch: %d", n)
	}
}

// In a partial clone, looking for a head git has not got fetches nothing
// from the promisor remote: only FetchHead may fetch it.
func TestHaveHeadPartialCloneNoLazyFetch(t *testing.T) {
	root := t.TempDir()
	origin := filepath.Join(root, "origin")
	gitIn(t, root, "init", "-q", "-b", "main", origin)
	gitIn(t, origin, "commit", "-q", "--allow-empty", "-m", "base")
	gitIn(t, origin, "config", "uploadpack.allowFilter", "true")
	gitIn(t, origin, "config", "uploadpack.allowAnySHA1InWant", "true")
	clone := filepath.Join(root, "clone")
	gitIn(t, root, "clone", "-q", "--no-local", "--filter=blob:none", "file://"+origin, clone)
	// A commit on origin the clone has not got, as a PR's head on GitHub.
	gitIn(t, origin, "commit", "-q", "--allow-empty", "-m", "on the service")
	head := gitIn(t, origin, "rev-parse", "HEAD")
	gitIn(t, origin, "update-ref", "refs/pull/2/head", head)
	gitIn(t, origin, "reset", "-q", "--hard", "HEAD~1")

	packs := func() int {
		es, _ := os.ReadDir(filepath.Join(clone, ".git", "objects", "pack"))
		return len(es)
	}
	before := packs()
	var refs []string
	withFetchHead(t, func(_, ref string) error { refs = append(refs, ref); return nil })
	HaveHead(clone, head, "refs/pull/2/head")
	if packs() != before {
		t.Fatal("looking for the head fetched it from the promisor remote")
	}
	if hasNoLazyFetch() && (len(refs) != 1 || refs[0] != "refs/pull/2/head") {
		t.Fatalf("FetchHead was asked for %v, want refs/pull/2/head", refs)
	}
	if !hasNoLazyFetch() && len(refs) != 0 {
		t.Fatalf("a git that fetches lazily fetched by FetchHead: %v", refs)
	}
}

// Any promisor setting makes a partial clone, whatever its value: git
// reads yes as true, and knows a promisor remote by its filter alone.
func TestPartialClone(t *testing.T) {
	for _, kv := range [][2]string{
		{"remote.origin.promisor", "yes"},
		{"remote.origin.promisor", "1"},
		{"remote.origin.partialclonefilter", "blob:none"},
		{"extensions.partialclone", "origin"},
	} {
		dir := t.TempDir()
		gitIn(t, dir, "init", "-q", "-b", "main")
		if partialClone(dir) {
			t.Fatal("a plain repository taken as a partial clone")
		}
		gitIn(t, dir, "config", kv[0], kv[1])
		if !partialClone(dir) {
			t.Errorf("%s=%s not taken as a partial clone", kv[0], kv[1])
		}
	}
}
