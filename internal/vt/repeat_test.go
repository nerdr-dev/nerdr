package vt

import (
	"strings"
	"testing"
)

func TestRepeatPreviousCharacter(t *testing.T) {
	for _, tt := range []struct {
		name   string
		writes []string
		want   string
	}{
		{"ascii", []string{"x\x1b[4b"}, "xxxxx"},
		{"line drawing set", []string{"\x1b(0q\x1b[4b"}, "─────"},
		{"line drawing set by a single shift", []string{"\x1b*0\x8eq\x1b[2b"}, "───"},
		{"line drawing set left before", []string{"\x1b(0q\x1b(B\x1b[2b"}, "───"},
		{"box drawing", []string{"M\r\n─\x1b[8b-"}, "M\n─────────-"},
		{"block", []string{"8\r\n█\x1b[4b"}, "8\n█████"},
		{"in a write of its own", []string{"M\r\n─", "\x1b[4b"}, "M\n─────"},
		{"wide", []string{"x\r\n界\x1b[2b-"}, "x\n界界界-"},
		// Only the base of a cluster is repeated, never an older character.
		{"cluster", []string{"x\r\ne\u0301\x1b[2b-"}, "x\ne\u0301ee-"},
		// A mark by itself does not join the character of an earlier write, and
		// is not what is repeated.
		{"mark in a write of its own", []string{"x\r\ne", "\u0301", "\x1b[2b"}, "x\neee"},
		{"wide cluster", []string{"x\r\n👩\u200d💻\x1b[2b-"}, "x\n👩\u200d💻👩👩-"},
		// A mark after the repeat belongs to the last one.
		{"mark after", []string{"e\x1b[2b\u0301"}, "eee\u0301"},
		{"nothing before", []string{"\x1b[4b-"}, "-"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := NewEmulator(12, 3)
			for _, w := range tt.writes {
				if _, err := e.Write([]byte(w)); err != nil {
					t.Fatal(err)
				}
			}
			if got := strings.TrimRight(e.String(), "\n "); got != tt.want {
				t.Errorf("screen %q, want %q", got, tt.want)
			}
		})
	}
}

// Characters that join themselves when typed still take a cell each, so a
// short sequence cannot grow one cell by a screenful.
func TestRepeatedCharactersDoNotJoin(t *testing.T) {
	for _, s := range []string{"\u1100", "\U0001F1F3"} {
		e := NewEmulator(12, 3)
		if _, err := e.Write([]byte(s + "\x1b[2b")); err != nil {
			t.Fatal(err)
		}
		n := 0
		for x := range e.Width() {
			if c := e.CellAt(x, 0); c != nil && c.Content == s {
				n++
			}
		}
		if n != 3 {
			t.Errorf("%q is in %d cells, want 3: %q", s, n, e.String())
		}
	}
}

func TestRepeatAfterCheckpoint(t *testing.T) {
	e := NewEmulator(12, 3)
	if _, err := e.Write([]byte("M\r\n─")); err != nil {
		t.Fatal(err)
	}
	b, err := e.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	r := NewEmulator(1, 1)
	if err := r.Restore(b); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Write([]byte("\x1b[4b")); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimRight(r.String(), "\n "), "M\n─────"; got != want {
		t.Errorf("screen %q, want %q", got, want)
	}
}
