package app

import (
	"strings"
	"unicode/utf8"
)

// safeFrame is frame, a drawn screen, with no escape sequence in it but
// those that style text (SGR), and no control character but new lines and
// tabs. nerdr draws with nothing else, so any other came with text it was
// given to show, a tab's name or a toast from another machine's core, and
// is not for the terminal: bubbletea passes DCS, APC, PM and SOS strings on
// to it. Text is cleaned where it comes in too (see clean); this holds for
// what was missed.
func safeFrame(frame string) string {
	i := unsafeAt(frame, 0)
	if i < 0 {
		return frame // nearly always
	}
	var b strings.Builder
	b.Grow(len(frame))
	start := 0
	for i >= 0 {
		b.WriteString(frame[start:i])
		start = i + unsafeLen(frame[i:])
		i = unsafeAt(frame, start)
	}
	b.WriteString(frame[start:])
	return b.String()
}

// unsafeAt is where the first thing safeFrame drops starts in s, from i on;
// -1 for none.
func unsafeAt(s string, i int) int {
	for i < len(s) {
		c := s[i]
		switch {
		case c >= 0x20 && c < 0x7f || c == '\n' || c == '\t':
			i++
		case c == 0x1b:
			n := sgrLen(s[i:])
			if n == 0 {
				return i
			}
			i += n
		case c < 0x80:
			return i
		default:
			r, n := utf8.DecodeRuneInString(s[i:])
			if r >= 0x80 && r < 0xa0 || r == utf8.RuneError && n == 1 {
				return i // C1, as a character or a byte of its own
			}
			i += n
		}
	}
	return -1
}

// sgrLen is the length of the SGR sequence s starts with, 0 if it does not.
func sgrLen(s string) int {
	if len(s) < 3 || s[1] != '[' {
		return 0
	}
	for i := 2; i < len(s); i++ {
		switch c := s[i]; {
		case c >= '0' && c <= ';': // digits, : and ;
		case c == 'm':
			return i + 1
		default:
			return 0
		}
	}
	return 0
}

// unsafeLen is how much of s, which starts with what is to go, goes with
// it: a whole sequence, as far as its line does. Its text does not count
// in the width the line was laid out by.
func unsafeLen(s string) int {
	kind, i := byte(0), 1
	if r, n := utf8.DecodeRuneInString(s); r >= 0x80 && r < 0xa0 {
		kind, i = byte(r)-0x40, n // C1: ESC and this in one
	} else if s[0] >= 0x80 && s[0] < 0xa0 {
		kind = s[0] - 0x40
	} else if s[0] == 0x1b && len(s) > 1 {
		kind, i = s[1], 2
	} else {
		return 1
	}
	switch kind {
	case '[':
		for ; i < len(s); i++ {
			if s[i] >= 0x40 && s[i] < 0x7f {
				return i + 1
			}
			if s[i] < 0x20 || s[i] >= 0x7f {
				return i
			}
		}
		return i
	case 'P', 'X', '^', '_', ']':
		for ; i < len(s) && s[i] != '\n'; i++ {
			switch {
			case s[i] == 0x07 && kind == ']', s[i] == 0x18, s[i] == 0x1a:
				return i + 1
			case s[i] == 0x1b:
				if strings.HasPrefix(s[i:], "\x1b\\") {
					return i + 2
				}
				return i // another starts, which ends this one
			}
		}
		return i
	}
	if kind < 0x20 || kind >= 0x7f {
		return 1 // no sequence: what follows is seen to on its own
	}
	return i
}
