package analysis

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeAnalysisFile(t *testing.T, root, name, source string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestTraversalReportsEachBudget(t *testing.T) {
	for _, tc := range []struct {
		name           string
		files, entries int
		reason         string
	}{
		{"files", 1, 100, "source file limit"},
		{"entries", 100, 1, "directory entry limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeAnalysisFile(t, root, "a.ts", "a")
			writeAnalysisFile(t, root, "b.ts", "b")
			p := loadProject(root, tc.files, tc.entries)
			if !strings.Contains(p.unwalked, tc.reason) {
				t.Fatalf("missing reason: %q", p.unwalked)
			}
			complete := LoadProject(root)
			if p.Same(complete) {
				t.Fatal("incomplete project reused as complete")
			}
		})
	}
}
