package input

import (
	"io"
	"os"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestOutputKeepsTheKeyboardAsItIs(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	out := Output{w}
	// What bubbletea v2 writes as it starts and stops, around a frame.
	in := ansi.SetModifyOtherKeys2 + ansi.PushKittyKeyboard(1) + ansi.RequestKittyKeyboard +
		ansi.RequestModeSynchronizedOutput + ansi.RequestModeUnicodeCore +
		"\x1b[Hhello\nworld" + ansi.KittyKeyboard(1, 1) +
		ansi.ResetModifyOtherKeys + ansi.PopKittyKeyboard(1)
	n, err := io.WriteString(out, in)
	if err != nil || n != len(in) {
		t.Fatalf("wrote %d of %d: %v", n, len(in), err)
	}
	if n, err := out.Write([]byte(ansi.PushKittyKeyboard(1))); err != nil || n != len(ansi.PushKittyKeyboard(1)) {
		t.Fatalf("a write of nothing but what is dropped: %d, %v", n, err)
	}
	w.Close()
	got, _ := io.ReadAll(r)
	if string(got) != "\x1b[Hhello\r\nworld" {
		t.Fatalf("the terminal got %q", got)
	}
}
