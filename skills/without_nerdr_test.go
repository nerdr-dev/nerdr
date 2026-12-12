package skills

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nerdr-dev/nerdr/internal/store"
)

func TestExplanationRecipe(t *testing.T) {
	doc, err := os.ReadFile("nerdr-explain/without-nerdr.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(doc), "```bash\n")
	script, _, end := strings.Cut(rest, "\n```")
	if !ok || !end {
		t.Fatal("missing recipe")
	}
	repo := filepath.Join(t.TempDir(), "app with spaces")
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, hash := range []string{"sha256sum", "shasum"} {
		t.Run(hash, func(t *testing.T) {
			bin := t.TempDir()
			for _, name := range []string{"git", "mkdir", "cat", hash} {
				path, err := exec.LookPath(name)
				if err != nil {
					t.Skip(err)
				}
				if err := os.Symlink(path, filepath.Join(bin, name)); err != nil {
					t.Fatal(err)
				}
			}
			store.SetDataDir(t.TempDir())
			defer store.SetDataDir("")
			cmd := exec.Command("bash", "-ec", script)
			cmd.Dir = repo
			cmd.Env = append(os.Environ(), "PATH="+bin, store.EnvDataDir+"="+store.DataDir)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			for _, name := range []string{"why.jsonl", "order.jsonl"} {
				if st, err := os.Stat(store.Path(repo, name)); err != nil || st.Size() == 0 {
					t.Fatalf("%s: %v", name, err)
				}
			}
		})
	}
}
