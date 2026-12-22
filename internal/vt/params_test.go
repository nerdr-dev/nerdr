package vt

// nerdr's test of its caps on CSI parameters. See UPSTREAM.md.

import (
	"strings"
	"testing"
	"time"
)

// A sequence told to do something billions of times ends at once: the
// screen is locked while it is handled.
func TestHugeParamsEnd(t *testing.T) {
	for _, n := range []string{"2000000000", "2147483646", "2147483647", "2147483648", "4294967297",
		"9223372036854775807", "9223372036854775808", strings.Repeat("9", 400)} {
		for _, final := range "@ABCDEFGHIJKLMPSTXZ`abdefgr" {
			for _, seq := range []string{"\x1b[" + n + string(final), "\x1b[2;" + n + string(final)} {
				done := make(chan any, 1)
				go func() {
					defer func() { done <- recover() }()
					e := NewEmulator(20, 5)
					_, _ = e.Write([]byte("ab\x1b[2;3Hx" + seq + "y"))
				}()
				select {
				case p := <-done:
					if p != nil {
						t.Fatalf("%.40q: panic: %v", seq, p)
					}
				case <-time.After(5 * time.Second):
					t.Fatalf("%.40q did not end", seq)
				}
			}
		}
	}
}

// Counts a program means are done in full, up to and past the line's end.
func TestCountsStillWork(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"a\x1b[4b|", "aaaaa|"},
		{"a\x1b[11b", "aaaaaaaaaa\naa"},
		{"a\x1b[I|", "a       |"},
		{"a\x1b[99I|", "a        |"},
		{"\x1b[9Ga\x1b[Z|", "        |"},
		{"\x1b[9Ga\x1b[99Z|", "|       a"},
		{"abcdef\x1b[2G\x1b[2X", "a  def"},
		{"abcdef\x1b[2G\x1b[99X", "a"},
	} {
		e := NewEmulator(10, 3)
		_, _ = e.Write([]byte(c.in))
		var got []string
		for _, l := range strings.Split(e.String(), "\n") {
			got = append(got, strings.TrimRight(l, " "))
		}
		if s := strings.TrimRight(strings.Join(got, "\n"), "\n"); s != c.want {
			t.Errorf("%q shows %q, want %q", c.in, s, c.want)
		}
	}
}

// Capping keeps the mark of a sub-parameter: SGR 4:3 is a curly underline.
func TestCapKeepsSubParams(t *testing.T) {
	e := NewEmulator(10, 3)
	_, _ = e.Write([]byte("\x1b[4:3mx\x1b[4:99999999999my"))
	if u := e.CellAt(0, 0).Style.Underline; u != 3 {
		t.Fatalf("underline %v, want curly", u)
	}
}
