package analysis

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestAnalysisRejectsLinksSpecialFilesAndOversizedSources(t *testing.T) {
	for _, kind := range []string{"symlink", "fifo", "large"} {
		t.Run(kind, func(t *testing.T) {
			root, outside := t.TempDir(), t.TempDir()
			secret := filepath.Join(outside, "secret")
			os.WriteFile(secret, []byte("import './other';"), 0600)
			os.WriteFile(filepath.Join(root, "other.ts"), nil, 0600)
			for _, name := range []string{"tsconfig.json", "source.ts"} {
				path := filepath.Join(root, name)
				var err error
				switch kind {
				case "symlink":
					err = os.Symlink(secret, path)
				case "fifo":
					err = syscall.Mkfifo(path, 0600)
				case "large":
					var f *os.File
					f, err = os.Create(path)
					if err == nil {
						err = f.Truncate(8 << 20)
						f.Close()
					}
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			p := LoadProject(root)
			if imports := p.ImportsOf("source.ts"); len(imports) != 0 {
				t.Fatalf("unsafe imports: %v", imports)
			}
		})
	}
}

func TestAnalysisRejectsSourceReplacedAfterWalk(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	path := filepath.Join(root, "file.ts")
	os.WriteFile(path, []byte("export const original = 1;"), 0600)
	os.WriteFile(filepath.Join(root, "other.ts"), nil, 0600)
	p := LoadProject(root)
	secret := filepath.Join(outside, "secret")
	os.WriteFile(secret, []byte("import './other';"), 0600)
	os.Remove(path)
	if err := os.Symlink(secret, path); err != nil {
		t.Fatal(err)
	}
	if len(p.ImportsOf("file.ts")) != 0 {
		t.Fatal("followed a replacement symlink")
	}
	if _, err := p.readSource("../secret"); err == nil {
		t.Fatal("read traversal path")
	}
}
