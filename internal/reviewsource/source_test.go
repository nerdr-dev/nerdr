package reviewsource

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nerdr-dev/nerdr/internal/analysis"
)

// TestLocalReadsTheProject: LoadProject reads a worktree's code and gives
// a version that changes only once the code has; Imports answers from what
// it read.
func TestLocalReadsTheProject(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("lib.ts", "export function helper() { return 1; }\n")
	write("use.ts", "import { helper } from './lib';\nexport const x = helper();\n")
	var s Local
	if got := s.Imports(dir, []string{"lib.ts", "use.ts"}); got != nil {
		t.Fatalf("imports before the code was read: %v", got)
	}

	v := s.LoadProject(dir)
	if v == 0 || s.LoadProject(dir) != v {
		t.Fatalf("version %d, and again %d, with nothing changed", v, s.LoadProject(dir))
	}
	if got := s.Imports(dir, []string{"lib.ts", "use.ts"}); len(got["use.ts"]) != 1 || got["use.ts"][0] != "lib.ts" {
		t.Fatalf("imports: %v", got)
	}
	write("more.ts", "export const y = 2;\n")
	if s.LoadProject(dir) == v {
		t.Fatal("the version stayed the same with the code changed")
	}
}

// TestConcurrentProjectReload: a project is used while it is read again.
func TestConcurrentProjectReload(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.ts"), []byte("import './b';\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := Local{}
	s.LoadProject(dir)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 100 {
			s.Imports(dir, []string{"a.ts"})
		}
	}()
	for range 100 {
		s.LoadProject(dir)
	}
	<-done
}

// TestLocalFinds: a name is found where it is defined and used, in files of
// any language, new ones too, the file asked about first, and as a whole
// word of any letters.
func TestLocalFinds(t *testing.T) {
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for name, body := range map[string]string{
		"a.go":       "package a\n\nfunc b() { helper() }\n",
		"lib.go":     "package a\n\nfunc helper() {}\n",
		"z.go":       "package a\n\n// åhelper is another\nvar x = helper\n",
		".gitignore": "ignored.go\n",
		"ignored.go": "helper()\n",
		"many.go":    strings.Repeat("helper()\n", maxUses),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Local{}.Find(dir, "z.go", "helper")
	if err != nil {
		t.Fatal(err)
	}
	if got.Uses != maxUses+2 || len(got.Refs) != maxUses+1 || got.Partial {
		t.Fatalf("%d uses, %d places, partial %v", got.Uses, len(got.Refs), got.Partial)
	}
	if first := got.Refs[0]; first != (analysis.Ref{File: "z.go", Line: 4, Text: "var x = helper"}) {
		t.Fatalf("first: %+v", first)
	}
	var decls []analysis.Ref
	for _, r := range got.Refs {
		if r.Decl {
			decls = append(decls, r)
		}
	}
	if len(decls) != 1 || decls[0].File != "lib.go" || decls[0].Line != 3 {
		t.Fatalf("definitions: %+v", decls)
	}
}
