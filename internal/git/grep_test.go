package git

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Grep reads tracked and new files as they are in the worktree, whatever
// they are called, and not what a link points at.
func TestGrep(t *testing.T) {
	dir := initRepoWithCommit(t, map[string]string{
		"a b.go":     "x\nfoo(1)\r\n",
		"c.go":       "foobar\n",
		".gitignore": "out\n",
	})
	outside := filepath.Join(t.TempDir(), "secret")
	for p, body := range map[string]string{
		filepath.Join(dir, "ny æ.go"): "a.foo\n",
		filepath.Join(dir, "out"):     "foo\n",
		filepath.Join(dir, "bin"):     "\x00foo\n",
		outside:                       "foo\n",
	} {
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	got, partial, err := Grep(dir, "foo")
	want := []Match{{File: "a b.go", Line: 2, Text: "foo(1)"}, {File: "ny æ.go", Line: 1, Text: "a.foo"}}
	if err != nil || partial || !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v, partial %v, %v", got, partial, err)
	}
	if got, partial, err := Grep(dir, "-nothing"); len(got) != 0 || partial || err != nil {
		t.Fatalf("nothing to find: %+v, partial %v, %v", got, partial, err)
	}
	if got, partial, err := grepLimited(dir, "foo", 20); len(got) != 1 || !partial || err != nil {
		t.Fatalf("cut short: %+v, partial %v, %v", got, partial, err)
	}
	if _, _, err := Grep(t.TempDir(), "foo"); err == nil {
		t.Fatal("no repository is an error, not nothing found")
	}
}
