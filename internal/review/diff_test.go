package review

import (
	"strings"
	"testing"

	chroma "github.com/alecthomas/chroma/v2"
)

func TestBuildDiffLinesWordHighlight(t *testing.T) {
	diff := `diff --git a/f.txt b/f.txt
index 0000000..1111111 100644
--- a/f.txt
+++ b/f.txt
@@ -1,3 +1,3 @@
 context line
-old value here
+new value there
 unchanged
`
	lines := buildDiffLines(diff)
	if len(lines) == 0 {
		t.Fatal("no lines")
	}

	var removedHl, addedHl string
	for _, l := range lines {
		switch l.kind {
		case '-':
			removedHl = l.hl
		case '+':
			addedHl = l.hl
		}
	}
	if removedHl == "" || addedHl == "" {
		t.Fatalf("expected word-level highlight on +/- lines, removed=%q added=%q", removedHl, addedHl)
	}
	if !strings.Contains(removedHl, "old") || !strings.Contains(addedHl, "new") {
		t.Fatalf("highlight should keep original words: removed=%q added=%q", removedHl, addedHl)
	}
}

// TestWordHighlightPairsOnlyWithinARunOfChanges covers the confetti that
// pairing across a hunk produced: pure additions above a context line were
// character-diffed against removals below it, and unrelated lines came out
// speckled with matched letters.
func TestWordHighlightPairsOnlyWithinARunOfChanges(t *testing.T) {
	lines := buildDiffLines(strings.Join([]string{
		"@@ -1,4 +1,4 @@",
		"+// a brand new comment line",
		" unchanged",
		"-// whichever hunk currently contains that fragment",
		"+// whichever line currently contains that fragment",
		"-completely different text here",
		"+nothing in common at all, really",
	}, "\n"))
	if lines[1].hl != "" {
		t.Errorf("a pure addition must not be word-diffed against a later removal: %q", lines[1].hl)
	}
	if lines[3].hl == "" || lines[4].hl == "" {
		t.Error("an edited line pair in the same run should get word marks")
	}
	if lines[5].hl != "" || lines[6].hl != "" {
		t.Error("a rewritten pair with little in common should get the row tint only")
	}
}

func TestBuildDiffLinesShowsControlCharactersInsteadOfSendingThem(t *testing.T) {
	diff := "@@ -0,0 +1,2 @@\r\n+a\x1b[2Jb\tc\r\n+d\re\n"
	lines := buildDiffLines(diff)
	var got []string
	for _, l := range lines {
		got = append(got, l.text)
	}
	want := []string{"@@ -0,0 +1,2 @@", "+a␛[2Jb\tc", "+d␍e"} // the line end ends the last line, it starts none
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("lines = %q, want %q", got, want)
	}
}

// In GitHub's colours, an added or removed line's code is coloured by its
// syntax on the tint, the removed one's from the file before, and the
// changed words keep their stronger tint.
func TestChangedLinesSyntax(t *testing.T) {
	defer useDiffColors(DiffColors[0])
	useDiffColors("github")
	old := "package p\n\nvar a = 1\n"
	src := "package p\n\nvar b = 1\n"
	lines := builtDiffLines("p.go", "@@ -3 +3 @@\n-var a = 1\n+var b = 1", src, true, old, curScheme)
	kw := syntaxLipglossStyle(chroma.Keyword)
	if want := kw.Background(delStyle.GetBackground()).Render("var"); !strings.Contains(lines[1].hl, want) {
		t.Errorf("the removed line's keyword should be in its syntax colour on the tint: %q", lines[1].hl)
	}
	if want := kw.Background(addStyle.GetBackground()).Render("var"); !strings.Contains(lines[2].hl, want) {
		t.Errorf("the added line's keyword should be in its syntax colour on the tint: %q", lines[2].hl)
	}
	name := syntaxLipglossStyle(highlightTokens("p.go", src)[2][2].Type)
	if want := name.Background(wordAddStyle.GetBackground()).Render("b"); !strings.Contains(lines[2].hl, want) {
		t.Errorf("the changed word should keep its stronger tint: %q", lines[2].hl)
	}
}

// A diff ends in a line end, which is no line of its own: a diff that
// adds one line has that line and its header, no empty line 2 after it.
// An empty line of the file is a context line, a space.
func TestDiffLineEndMakesNoLine(t *testing.T) {
	lines := buildDiffLines("@@ -0,0 +1 @@\n+only\n")
	if len(lines) != 2 || lines[1].newLine != 1 {
		t.Fatalf("lines = %+v, want the header and line 1", lines)
	}
	lines = buildDiffLines("@@ -1,2 +1,2 @@\n-a\n+b\n \n")
	if l := lines[len(lines)-1]; l.kind != ' ' || l.newLine != 2 || l.oldLine != 2 {
		t.Fatalf("an empty context line should stay, numbered: %+v", l)
	}
}
