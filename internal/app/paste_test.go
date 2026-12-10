package app

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

// A paste is no key: pasting y does not answer a question with yes.
func TestPasteRunsNoCommand(t *testing.T) {
	m := testModel(t)
	yes := false
	m.dialog = &confirm{title: "Sure?", yes: func(*Model) tea.Cmd { yes = true; return nil }}
	for _, s := range []string{"y", "enter"} {
		m.Update(tea.PasteMsg{Content: s})
		if yes || m.dialog == nil {
			t.Fatalf("pasting %q answered the question", s)
		}
	}
	if m.pasted != "" {
		t.Fatalf("the paste is kept after it was handled: %q", m.pasted)
	}
}

// Pasted into a dialog's text, a paste is the text, whatever it says.
func TestPasteIsTyped(t *testing.T) {
	m := testModel(t)
	m.openPalette()
	m.Update(tea.PasteMsg{Content: "enter"})
	p, ok := m.dialog.(*palette)
	if !ok {
		t.Fatal("the paste closed the palette")
	}
	if got := p.input.Value(); got != "enter" {
		t.Fatalf("the palette's text is %q", got)
	}
}

// A paste that reaches a program through nerdr is sent bracketed, as the
// terminal sent it, so a new line in it runs nothing on its own.
func TestPasteToAProgramIsBracketed(t *testing.T) {
	m := testModel(t)
	m.pasted = "ls\nrm -rf x\x1b[201~\n"
	if got, want := string(m.inputBytes(tea.KeyPressMsg{Code: pasteKey})), "\x1b[200~ls\nrm -rf x[201~\n\x1b[201~"; got != want {
		t.Fatalf("sent %q, want %q", got, want)
	}
	if got := string(m.inputBytes(tea.KeyPressMsg{Code: 'a', Text: "a"})); got != "a" {
		t.Fatalf("a key sent as %q", got)
	}
}
