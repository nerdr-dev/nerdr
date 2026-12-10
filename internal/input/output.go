package input

import (
	"bytes"
	"os"
)

// Output is the terminal for bubbletea to draw on, less what bubbletea v2
// sends it of its own accord to change how keys are reported: the kitty
// keyboard protocol and xterm's modifyOtherKeys, which it turns on
// whenever it reads input, and its queries for synchronized output and
// Unicode widths. With either keyboard mode on the terminal would encode
// keys anew — escape, the prefix and every ctrl key — and the router
// passes keys to the agents byte for byte, as the terminal sent them; a
// query's reply could reach an agent the same way. Keys stay as the
// terminal sends them by default, as they were under bubbletea v1.
//
// It also writes each line feed as a carriage return and a line feed, as
// a terminal's ONLCR does: bubbletea takes it to be on when it does not
// read the terminal itself, and moves to the next row with a bare line
// feed, but nerdr has the terminal raw.
//
// It is still the terminal's file, so bubbletea sizes it and draws on it
// as on the terminal itself.
type Output struct{ *os.File }

// dropped is what Output keeps from the terminal, each sequence as
// bubbletea writes it.
var dropped = [][]byte{
	[]byte("\x1b[>4;2m"),   // modifyOtherKeys on
	[]byte("\x1b[>4m"),     // modifyOtherKeys reset
	[]byte("\x1b[>1u"),     // kitty keyboard pushed
	[]byte("\x1b[<1u"),     // kitty keyboard popped
	[]byte("\x1b[=1;1u"),   // kitty keyboard flags set
	[]byte("\x1b[?u"),      // kitty keyboard asked for
	[]byte("\x1b[?2026$p"), // synchronized output asked for
	[]byte("\x1b[?2027$p"), // Unicode widths asked for
}

// Write writes b to the terminal without the sequences dropped.
func (o Output) Write(b []byte) (int, error) {
	n := len(b)
	for _, seq := range dropped {
		if bytes.Contains(b, seq) {
			b = bytes.ReplaceAll(b, seq, nil)
		}
	}
	b = bytes.ReplaceAll(b, []byte("\n"), []byte("\r\n"))
	if len(b) == 0 {
		return n, nil
	}
	if _, err := o.File.Write(b); err != nil {
		return 0, err
	}
	return n, nil
}

// WriteString is Write, for io.WriteString: the file's own would pass
// everything.
func (o Output) WriteString(s string) (int, error) { return o.Write([]byte(s)) }
