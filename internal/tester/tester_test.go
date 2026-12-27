package tester

import (
	"strings"
	"testing"
)

// TestTask: the tester's first message has the tab's task, the branch the
// work left and the focus when there are any, and none of them otherwise.
func TestTask(t *testing.T) {
	full := Task("3:codex", "1:claude, 2:codex", "Add retries to fetch", "main", "The backoff")
	for _, want := range []string{"you (3:codex) are this nerdr tab's tester", "(1:claude, 2:codex)",
		"Add retries to fetch", "git log main..HEAD", "The backoff", "Change only tests",
		"found no tests, or was cut short, has not passed", "Not tested:"} {
		if !strings.Contains(full, want) {
			t.Errorf("lacks %q:\n%s", want, full)
		}
	}
	bare := Task("2:codex", "1:claude", "", "", "")
	for _, not := range []string{"The tab's task", "git log", "asked to look most"} {
		if strings.Contains(bare, not) {
			t.Errorf("has %q with nothing to say:\n%s", not, bare)
		}
	}
}

// TestChanged: the files are listed, up to MaxFiles, the rest counted.
func TestChanged(t *testing.T) {
	if s := Changed([]string{"a.go", "b_test.go"}); !strings.Contains(s, "- a.go\n- b_test.go\n") {
		t.Errorf("two files:\n%s", s)
	}
	var many []string
	for range MaxFiles + 5 {
		many = append(many, "f.go")
	}
	if s := Changed(many); strings.Count(s, "- f.go\n") != MaxFiles || !strings.Contains(s, "… and 5 more") {
		t.Errorf("many files:\n%s", s)
	}
	if s := Changed(nil); !strings.Contains(s, "could not list them") {
		t.Errorf("none listed:\n%s", s)
	}
}

// TestCoderNotes: the notes for the other agents name the tester by its
// number, and are known for what they are; nothing else is.
func TestCoderNotes(t *testing.T) {
	start, stop := CoderStart(3, "codex"), CoderStop(3, "codex", "was closed")
	if !strings.Contains(start, "agent 3 (codex) is now this tab's tester") || !strings.Contains(start, "nerdr send 3") ||
		!strings.Contains(start, "do not write, change or run tests yourself") {
		t.Errorf("start:\n%s", start)
	}
	if !strings.Contains(stop, "agent 3 (codex), this tab's tester, was closed") || !strings.Contains(stop, "write and run tests yourself again") {
		t.Errorf("stop:\n%s", stop)
	}
	if n, k, st, ok := NoteOf(start); !ok || n != 3 || k != "codex" || !st {
		t.Errorf("start read as %d %q %v %v", n, k, st, ok)
	}
	if n, k, st, ok := NoteOf(stop); !ok || n != 3 || k != "codex" || st {
		t.Errorf("stop read as %d %q %v %v", n, k, st, ok)
	}
	for _, other := range []string{"nerdr: agent 2 (codex) is done", Changed(nil), "nerdr: agent x (codex) is now this tab's tester."} {
		if _, _, _, ok := NoteOf(other); ok {
			t.Errorf("%q taken for a note", other)
		}
	}
}
