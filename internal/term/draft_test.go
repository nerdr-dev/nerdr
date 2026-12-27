package term

import (
	"testing"
	"time"
)

func TestDraft(t *testing.T) {
	for _, c := range []struct {
		name  string
		typed []string
		want  bool
	}{
		{"nothing", nil, false},
		{"text", []string{"fix"}, true},
		{"sent", []string{"fix the parser", "\r"}, false},
		{"text after what was sent", []string{"one\r", "t"}, true},
		{"erased", []string{"æø", "\x7f\x7f"}, false},
		{"partly erased", []string{"æøå", "\x7f\x7f"}, true},
		{"erased past the start", []string{"\x7f\x7f", "a"}, true},
		{"ctrl+c", []string{"fix", "\x03"}, false},
		{"ctrl+u", []string{"fix", "\x15"}, false},
		{"ctrl+u from inside the line", []string{"abc", "\x1b[D", "\x15"}, true},
		{"ctrl+u after alt+b", []string{"abc", "\x1bb", "\x15"}, true},
		{"ctrl+u after ctrl+a", []string{"abc", "\x01", "\x15"}, true},
		{"ctrl+u on the second line", []string{"one\ntwo", "\x15"}, true},
		{"ctrl+u after alt+enter", []string{"one", "\x1b\r", "two", "\x15"}, true},
		{"ctrl+u after a paste of lines", []string{"\x1b[200~one\rtwo\x1b[201~", "\x15"}, true},
		{"ctrl+u after a paste of one line", []string{"\x1b[200~one\x1b[201~", "\x15"}, false},
		{"erased from inside the line", []string{"abc", "\x1b[D", "\x7f\x7f\x7f"}, true},
		{"moved in, then sent", []string{"abc", "\x1b[D", "\r"}, false},
		{"moved in, then ctrl+c", []string{"abc", "\x1b[D", "\x03"}, false},
		{"moved in, sent, and the next cleared", []string{"abc", "\x1b[D", "\r", "abc", "\x15"}, false},
		{"arrows and function keys", []string{"\x1b[A", "\x1bOB", "\x1b[1;5C", "\x1b[15~"}, false},
		{"alt and a key", []string{"\x1bb"}, false},
		{"esc, then text", []string{"\x1b", "a"}, true},
		{"esc, then enter", []string{"a", "\x1b", "\r"}, false},
		{"alt+enter", []string{"a", "\x1b\r"}, true},
		{"ctrl+j", []string{"a\n"}, true},
		{"a paste", []string{"\x1b[200~one\r\ntwo\r\x1b[201~"}, true},
		{"a paste, sent", []string{"\x1b[200~one\r\ntwo\x1b[201~", "\r"}, false},
		{"a paste in pieces, sent", []string{"\x1b[200~one", "two\x1b", "[201~", "\r"}, false},
	} {
		var d draft
		now := time.Unix(100, 0)
		for _, s := range c.typed {
			now = now.Add(time.Second)
			d.feed([]byte(s), now)
		}
		if got := d.n > 0; got != c.want {
			t.Errorf("%s: draft %v, want %v", c.name, got, c.want)
		}
		if len(c.typed) > 0 && !d.at.Equal(now) {
			t.Errorf("%s: last typed %v, want %v", c.name, d.at, now)
		}
	}
}
