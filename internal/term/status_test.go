package term

import (
	"encoding/binary"
	"strings"
	"testing"
)

// The status an agent reports with OSC 7501 is in the snapshot until it
// reports another or clears it; a child's, with an id, or one not known,
// leaves it as it was.
func TestScreenProgramStatus(t *testing.T) {
	s, _ := screenOf(t)
	for _, c := range []struct{ out, want string }{
		{"", ""},
		{"\x1b]7501;state=working:app=copilot\x1b\\", "working"},
		{"\x1b]7501;state=blocked:app=copilot:kind=permission\x1b\\", "blocked"},
		{"\x1b]7501;state=idle:id=child\x07", "blocked"},
		{"\x1b]7501;state=bogus\x07", "blocked"},
		{"\x1b]7501;app=copilot\x07", "blocked"},
		{"\x1b]7501; state = done : id= \x07", "done"},
		{"\x1b]7501;state=error:app=copilot\x1b\\", "error"},
		{"\x1b]7501;state=idle:app=copilot\x1b\\", "idle"},
		{"\x1b]7501;state=working:app=copilot\x1b\\x", "working"},
		{"\x1b]7501;state=clear\x07", ""},
		// Cut in two, as output often is.
		{"\x1b]7501;state=blo", ""},
		{"cked:app=copilot\x1b", ""},
		{"\\", "blocked"},
	} {
		s.Feed([]byte(c.out))
		if got := s.Snapshot().Status; got != c.want {
			t.Errorf("after %q: status %q, want %q", c.out, got, c.want)
		}
	}
	if got := strings.TrimSpace(s.Snapshot().Screen); got != "x" {
		t.Errorf("the reports reached the screen: %q", got)
	}
}

// OSC 7501 ; ? is answered with what nerdr understands, ended as the query
// was, in its place among the other replies; read again, it is not.
func TestScreenAnswersProgramStatusQuery(t *testing.T) {
	const reply = "\x1b]7501;?:states=idle,working,done,blocked,error:kinds=permission,question,auth"
	_, next := screenOf(t,
		"\x1b]7501;?\x1b\\",
		"\x1b[6n\x1b]7501;?\x07\x1b[6n",
		"\x1b]7501;", "?\x1b", "\\",
	)
	for i, want := range []string{reply + "\x1b\\", "\x1b[1;1R", reply + "\x07", "\x1b[1;1R", reply + "\x1b\\"} {
		if got := next(); got != want {
			t.Fatalf("reply %d: %q, want %q", i, got, want)
		}
	}

	s, next := screenOf(t)
	s.FeedAnswered([]byte("\x1b]7501;?\x07"))
	s.Feed([]byte("\x1b]7501;?\x1b\\"))
	if got := next(); got != reply+"\x1b\\" {
		t.Fatalf("after one read again: %q", got)
	}
	// The ESC of one's ST at the end of the output, the \ with the next
	// and another ended with BEL: each ends as its query.
	s.Feed([]byte("\x1b]7501;?\x1b"))
	s.Feed([]byte("\\\x1b]7501;?\x07"))
	if got := next(); got != reply+"\x1b\\" {
		t.Fatalf("the first, its ST cut: %q", got)
	}
	if got := next(); got != reply+"\x07" {
		t.Fatalf("the second, after it: %q", got)
	}
	// The 8-bit OSC too; and a NUL inside one, which the parser leaves
	// out, does not throw the ending off, nor the next query's.
	s.Feed([]byte("\x9d7501;?\x07\x1b]7501;\x00?\x07\x1b]7501;?\x1b\\"))
	for i, want := range []string{reply + "\x07", reply + "\x07", reply + "\x1b\\"} {
		if got := next(); got != want {
			t.Fatalf("8-bit and NUL, reply %d: %q, want %q", i, got, want)
		}
	}
	// A 0x9D in a DCS is its data, and inside a character, as in Ý, its
	// text: neither is an OSC.
	s.Feed([]byte("\x1b[2J\x1b[H\x1bPq\x9d7501;?\x07\x1b\\Ý\x9d7501;state=idle\x07"))
	if got := s.Snapshot(); got.Status != "idle" || !strings.HasPrefix(got.Screen, "Ý") {
		t.Fatalf("after a DCS and Ý: status %q, screen %q", got.Status, got.Screen)
	}
	// A query cancelled with CAN is not answered.
	s.Feed([]byte("\x1b]7501;?\x18\x1b]7501;?\x07"))
	if got := next(); got != reply+"\x07" {
		t.Fatalf("after a cancelled one: %q", got)
	}
	if got := next(); got != "" {
		t.Fatalf("one more reply: %q", got)
	}
}

// The status is in the checkpoint, and a checkpoint of version 1, from
// before it was, is still put back.
func TestScreenCheckpointKeepsProgramStatus(t *testing.T) {
	a, _ := screenOf(t, "\x1b]7501;state=blocked:kind=question\x07")
	block, err := a.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := screenOf(t)
	if err := b.Restore(block); err != nil {
		t.Fatal(err)
	}
	if got := b.Snapshot().Status; got != "blocked" {
		t.Fatalf("restored status %q", got)
	}

	// Version 1: the same block with the version 1 and no status.
	old := append([]byte(nil), checkpointMagic...)
	old = binary.AppendUvarint(old, 1)
	rest := block[len(old):]
	r := ckReader{b: rest}
	r.str()     // engine
	r.uvarint() // its version
	r.str()     // title
	r.str()     // progress
	head := len(rest) - len(r.b)
	r.str() // status
	old = append(old, rest[:head]...)
	old = append(old, r.b...)
	c, _ := screenOf(t, "\x1b]7501;state=working\x07")
	if err := c.Restore(old); err != nil {
		t.Fatal(err)
	}
	if got := c.Snapshot().Status; got != "" {
		t.Fatalf("status from a version 1 block: %q", got)
	}
}
