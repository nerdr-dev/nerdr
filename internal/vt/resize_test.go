package vt

import (
	"fmt"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
)

// TestResizeKeepsSavedCursorOn: a cursor saved (DECSC) before the screen
// is made smaller is restored (DECRC) on it, not off it.
func TestResizeKeepsSavedCursorOn(t *testing.T) {
	term := newTestTerminal(t, 20, 10)
	term.Write([]byte("\x1b[9;18H\x1b7")) // to (17, 8), saved
	term.Write([]byte("\x1b[1;1H"))
	term.Resize(5, 3)
	term.Write([]byte("\x1b8"))
	if pos := term.CursorPosition(); pos != uv.Pos(4, 2) {
		t.Fatalf("restored cursor at %v, want (4, 2)", pos)
	}
	term.Write([]byte("X")) // must not write off the screen
}

// TestResizeKeepsOtherScreensCursorOn: the main screen's cursor, while the
// alternate one is shown, is kept on it when the screen is made smaller.
func TestResizeKeepsOtherScreensCursorOn(t *testing.T) {
	term := newTestTerminal(t, 20, 10)
	term.Write([]byte("\x1b[9;18H"))  // main screen's cursor at (17, 8)
	term.Write([]byte("\x1b[?1049h")) // alternate screen
	term.Resize(5, 3)
	for i := range term.scrs {
		for _, c := range []Cursor{term.scrs[i].cur, term.scrs[i].saved} {
			if c.X < 0 || c.X >= 5 || c.Y < 0 || c.Y >= 3 {
				t.Errorf("screen %d has a cursor at %v, off the 5x3 screen", i, c.Position)
			}
		}
	}
	term.Write([]byte("\x1b[?1049l"))
	if pos := term.CursorPosition(); pos.X >= 5 || pos.Y >= 3 {
		t.Fatalf("main screen's cursor at %v, off the 5x3 screen", pos)
	}
	term.Write([]byte("X"))
}

// rowText is row y of the screen shown, without the blanks after it.
func rowText(term *Emulator, y int) string {
	var b strings.Builder
	for x := 0; x < term.Width(); x++ {
		if c := term.CellAt(x, y); c != nil && c.Content != "" {
			b.WriteString(c.Content)
		} else {
			b.WriteString(" ")
		}
	}
	return strings.TrimRight(b.String(), " ")
}

// TestResizeLowerKeepsTheCursorsLine: a full screen made lower keeps the
// lines written last and the cursor on its own; the lines at the top go
// to the scrollback, and what is written next follows the last line. A
// pane gets lower when nerdr shows a line above it, as an agent writes.
func TestResizeLowerKeepsTheCursorsLine(t *testing.T) {
	term := newTestTerminal(t, 20, 10)
	for i := 0; i < 10; i++ {
		if i > 0 {
			term.Write([]byte("\r\n"))
		}
		fmt.Fprintf(term, "l%d", i)
	}
	// Saved on l5, above the new bottom, where only moving it with its
	// line keeps it right; then back to the end of the last line.
	term.Write([]byte("\x1b[6;3H\x1b7\x1b[10;3H"))
	term.Resize(20, 7)
	for y := 0; y < 7; y++ {
		if got, want := rowText(term, y), fmt.Sprintf("l%d", y+3); got != want {
			t.Errorf("row %d is %q, want %q", y, got, want)
		}
	}
	if pos := term.CursorPosition(); pos != uv.Pos(2, 6) {
		t.Errorf("cursor at %v, want (2, 6)", pos)
	}
	if n := term.ScrollbackLen(); n != 3 {
		t.Errorf("%d lines in the scrollback, want the 3 from the top", n)
	}
	term.Write([]byte("\r\nnext"))
	if got := rowText(term, 5); got != "l9" {
		t.Errorf("the line before the new one is %q, want l9", got)
	}
	if got := rowText(term, 6); got != "next" {
		t.Errorf("the new line is %q", got)
	}
	// The saved cursor went up with l5, from row 5 to row 2.
	term.Write([]byte("\x1b8"))
	if pos := term.CursorPosition(); pos != uv.Pos(2, 2) {
		t.Errorf("restored cursor at %v, want (2, 2)", pos)
	}
}

// TestResizeLowerAboveTheCursorCutsBelow: a screen made lower with the
// cursor above the new bottom keeps its top, and loses only the lines
// below, as before.
func TestResizeLowerAboveTheCursorCutsBelow(t *testing.T) {
	term := newTestTerminal(t, 20, 10)
	term.Write([]byte("l0\r\nl1\r\nl2"))
	term.Resize(20, 7)
	if got := rowText(term, 0); got != "l0" {
		t.Errorf("row 0 is %q, want l0", got)
	}
	if pos := term.CursorPosition(); pos != uv.Pos(2, 2) {
		t.Errorf("cursor at %v, want (2, 2)", pos)
	}
	if n := term.ScrollbackLen(); n != 0 {
		t.Errorf("%d lines in the scrollback, want none", n)
	}
}
