package review

import (
	"strings"
	"testing"
)

func TestStatusMark(t *testing.T) {
	cases := map[string]string{
		" M": "m", "M ": "m", "MM": "m",
		"??": "n", "A ": "n",
		"D ": "d", " D": "d",
		"":   " ", // the peeked file, which isn't part of the change set
		"  ": " ",
	}
	for code, want := range cases {
		if got := statusMark(code); got != want {
			t.Fatalf("statusMark(%q) = %q, want %q", code, got, want)
		}
	}
}

func TestDirOf(t *testing.T) {
	for in, want := range map[string]string{
		"src/lib/a.ts": "src/lib",
		"a.ts":         "",
		"src/a.ts":     "src",
	} {
		if got := dirOf(in); got != want {
			t.Fatalf("dirOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestElideLeftKeepsTheDistinguishingEnd(t *testing.T) {
	// Two files of the same name are told apart by the nearest parent, so
	// the end of the path is what has to survive.
	a := elideLeft("src/app/api/appointments", 18)
	b := elideLeft("src/app/api/appointments/prep", 18)
	if a == b {
		t.Fatalf("paths that differ must still differ once shortened: %q vs %q", a, b)
	}
	if !strings.HasSuffix(b, "prep") {
		t.Fatalf("expected the end to be kept, got %q", b)
	}
	if len([]rune(a)) > 18 || len([]rune(b)) > 18 {
		t.Fatalf("over budget: %q (%d), %q (%d)", a, len([]rune(a)), b, len([]rune(b)))
	}
	if got := elideLeft("src/lib", 18); got != "src/lib" {
		t.Fatalf("a path that fits must be left alone, got %q", got)
	}
}
