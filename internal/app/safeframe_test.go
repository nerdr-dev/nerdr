package app

import (
	"strings"
	"testing"

	"github.com/nerdr-dev/nerdr/internal/core"
)

func TestSafeFrame(t *testing.T) {
	for in, want := range map[string]string{
		"plain\n\ttext æ 漢 👩‍👩‍👧":                 "plain\n\ttext æ 漢 👩‍👩‍👧",
		"\x1b[1;38;2;1;2;3;4:3mbold\x1b[0m\x1b[m": "\x1b[1;38;2;1;2;3;4:3mbold\x1b[0m\x1b[m",
		"a\x1bPpayload\x1b\\b":                    "ab",
		"a\x1b_Gpayload\x1b\\b":                   "ab",
		"a\x1b^x\x1b\\b\x1bXy\x1b\\c":             "abc",
		"a\x1b]52;c;ZXZpbA==\x07b\x1b]0;t\x1b\\c": "abc",
		"a\x1b[2Jb\x1b[?1049hc\x1b[>4;1md":        "abcd",
		"a\x1bcb":                                 "ab",
		"a\u0090payload\x1b\\b\u009b2Jc":          "abc",
		"a\x9b2Jb\x90p\x1b\\c\xffd":               "abcd",
		"a\x07\x08\r\x7f\x00b":                    "ab",
		"unended \x1bPpayload\nnext \x1b[31":      "unended \nnext ",
		"x\x1b":                                   "x",
		"a\x1bP1\x1b[31mred\x1b[m":                "a\x1b[31mred\x1b[m",
		"a\x1b\x1bPp\x1b\\b":                      "ab",
		"a\x1bP\x1b\x1b\\\x1b_x\x1b\\b":           "ab",
	} {
		if got := safeFrame(in); got != want {
			t.Errorf("safeFrame(%q) = %q, want %q", in, got, want)
		}
		if got := safeFrame(safeFrame(in)); got != want {
			t.Errorf("safeFrame twice of %q = %q, want %q", in, got, want)
		}
	}
}

// What is left after a sequence is dropped cannot make up a new one.
func FuzzSafeFrame(f *testing.F) {
	for _, s := range []string{"a\x1bP\x1b_x\x1b\\b", "\x1b\x1b[2J[3J", "\xc2\x1bcx\x90"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if out := safeFrame(s); unsafeAt(out, 0) >= 0 {
			t.Fatalf("safeFrame(%q) = %q is not safe", s, out)
		}
	})
}

// A toast or a tab's name with a DCS or APC string in it does not reach the
// terminal, whichever core told it.
func TestTerminalGetsNoStrings(t *testing.T) {
	m := testModel(t)
	defer m.Shutdown()
	m.Cur().Name = "tab\x1bPname\x1b\\\u0090c1\u009c"
	m.Tell(core.ToastMsg("toast\x1b_Gpayload\x1b\\end"))
	view := m.View().Content
	if !strings.Contains(view, "toastend") {
		t.Fatalf("the toast is not shown:\n%q", view)
	}
	for _, bad := range []string{"\x1bP", "\x1b_", "\u0090"} {
		if strings.Contains(view, bad) {
			t.Errorf("the terminal got %q", bad)
		}
	}
}

func BenchmarkSafeFrame(b *testing.B) {
	line := strings.Repeat("\x1b[38;5;214mword\x1b[0m plain text – ", 10)
	frame := strings.Repeat(line+"\n", 60)
	b.SetBytes(int64(len(frame)))
	for b.Loop() {
		safeFrame(frame)
	}
}
