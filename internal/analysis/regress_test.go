package analysis

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The aliases of tsconfig's paths are tried longest first, whatever order
// the JSON object is read in.
func TestAliasesLongestFirst(t *testing.T) {
	root := t.TempDir()
	cfg := `{"compilerOptions":{"paths":{"@/*":["src/*"],"@/ui/*":["lib/ui/*"],"#/*":["x/*"],"@/u/*":["u/*"]}}}`
	if err := os.WriteFile(filepath.Join(root, "tsconfig.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	for range 20 {
		var got []string
		for _, a := range LoadProject(root).Aliases {
			got = append(got, a.Prefix)
		}
		if want := []string{"@/ui/", "@/u/", "#/", "@/"}; !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}
