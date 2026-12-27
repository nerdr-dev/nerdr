package term

import (
	"bytes"
	"time"
)

// draft follows what is typed into a program for text not yet sent: typed
// since the last enter. It is a fair guess, not an editor: only what most
// prompts do with a key is followed, and what is brought back with the
// arrows is not seen.
type draft struct {
	n     int       // characters typed and not sent
	at    time.Time // when something was last typed
	esc   []byte    // an escape sequence being read, from its ESC on
	paste bool      // inside a bracketed paste
	// unsure is set once the cursor may be elsewhere than at the end of
	// one line: what erases may then leave some of the text, so only what
	// clears or sends all of it is taken to.
	unsure bool
}

var (
	pasteStart = []byte("\x1b[200~")
	pasteEnd   = []byte("\x1b[201~")
)

// feed takes b, typed at now.
func (d *draft) feed(b []byte, now time.Time) {
	d.at = now
	if len(d.esc) == 1 && !d.paste {
		d.esc = nil // the esc key by itself, not the start of what comes now
	}
	for _, c := range b {
		if len(d.esc) > 0 {
			d.escape(c)
			continue
		}
		switch {
		case c == 0x1b:
			d.esc = append(d.esc, c)
		case d.paste:
			d.text(c)
		case c == '\r', c == 0x03: // enter, ctrl+c
			d.n, d.unsure = 0, false
		case c == 0x15 && !d.unsure: // ctrl+u, to the start of the line
			d.n = 0
		case c == 0x7f, c == 0x08:
			d.erase()
		case c == '\n', c >= 0x20: // ctrl+j is a new line in the prompt
			d.text(c)
		case c != '\t':
			d.moved() // ctrl+a, ctrl+w and the like
		}
	}
}

// text counts c, a byte of the text, once for each character.
func (d *draft) text(c byte) {
	if c&0xc0 != 0x80 {
		d.n++
	}
	if c == '\n' || c == '\r' {
		d.unsure = true
	}
}

// erase takes the character before the cursor away, but never the last one
// when it may be after the cursor.
func (d *draft) erase() {
	if d.n > 1 || !d.unsure {
		d.n = max(d.n-1, 0)
	}
}

// moved notes a key that may have moved the cursor in the text, if any.
func (d *draft) moved() { d.unsure = d.unsure || d.n > 0 }

// escape takes the next byte of an escape sequence: a paste is followed,
// and alt+enter is a new line; anything else types nothing.
func (d *draft) escape(c byte) {
	d.esc = append(d.esc, c)
	if n := len(d.esc); n == 2 {
		if c == '[' || c == 'O' {
			return
		}
		if c == '\r' || c == '\n' {
			d.text('\n')
		} else {
			d.moved()
		}
	} else if (c < 0x40 || c > 0x7e) && n <= 32 {
		return
	}
	switch {
	case bytes.Equal(d.esc, pasteStart):
		d.paste = true
	case bytes.Equal(d.esc, pasteEnd):
		d.paste = false
	default:
		if len(d.esc) > 2 {
			d.moved()
		}
	}
	d.esc = nil
}

// Draft reports whether text typed into the program has not been sent, as
// far as can be told from the keys, and when something was last typed.
func (p *Pane) Draft() (bool, time.Time) {
	p.draftMu.Lock()
	defer p.draftMu.Unlock()
	return p.draft.n > 0, p.draft.at
}
