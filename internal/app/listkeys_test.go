package app

import (
	"strings"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/state"

	"github.com/charmbracelet/x/ansi"
)

// TestListJump: the page and end keys stay within the list, an empty one
// too, and other keys are not theirs.
func TestListJump(t *testing.T) {
	for _, c := range []struct {
		k           string
		at, n, want int
		ok          bool
	}{
		{"pgdown", 0, 25, 10, true}, {"pgdown", 20, 25, 24, true}, {"pgup", 5, 25, 0, true},
		{"end", 0, 25, 24, true}, {"G", 0, 0, 0, true}, {"home", 9, 25, 0, true}, {"x", 3, 25, 3, false},
	} {
		if at, ok := listJump(c.k, c.at, c.n); at != c.want || ok != c.ok {
			t.Errorf("%s from %d of %d: %d %v", c.k, c.at, c.n, at, ok)
		}
	}
}

// TestHintClicks: clicking a hint of two keys presses one of them, and so
// does not close a dialog any other key closes.
func TestHintClicks(t *testing.T) {
	for k, want := range map[string]string{"↑↓": "down", "← →": "right", "- +": "+"} {
		if got := keyMsg(k).String(); got != want {
			t.Errorf("%s presses %q, not %q", k, got, want)
		}
	}
	m := testModel(t)
	m.dialog = &callsDialog{mc: m.home()}
	press("↑↓")(m)
	if m.dialog == nil {
		t.Error("clicking ↑↓ closes the calls")
	}
	m.prPanel = nil // not loaded yet
	m.setFocus(core.FocusReview)
	m.allPRsKey(keyMsg("x"))
}

// TestDialogsCloseOnlyOnCloseKeys: a key that does nothing in a dialog
// one can act in leaves it open; esc, q and ctrl+c close it.
func TestDialogsCloseOnlyOnCloseKeys(t *testing.T) {
	m := testModel(t)
	for name, open := range map[string]func() dialog{
		"usage": func() dialog { return &usageDialog{} },
		"calls": func() dialog { return &callsDialog{mc: m.home()} },
		"sent": func() dialog {
			return &sentDialog{list: []state.Prompt{{Text: "hi", At: time.Now()}}}
		},
	} {
		for _, k := range []string{"z", "enter"} {
			m.dialog = open()
			m.dialog.key(m, keyMsg(k))
			if m.dialog == nil {
				t.Errorf("%s closes %s", k, name)
			}
		}
		for _, k := range []string{"esc", "q", "ctrl+c"} {
			m.dialog = open()
			m.dialog.key(m, keyMsg(k))
			if m.dialog != nil {
				t.Errorf("%s does not close %s", k, name)
			}
		}
	}
}

// TestPanelHintsWrap: in a narrow panel the hints of F3 and F4 go on to
// more rows, so the last key is there to read and click.
func TestPanelHintsWrap(t *testing.T) {
	m := tabsModel(t, state.Tab{ID: "a", Name: "a", Dir: "/w/a"})
	for _, w := range []int{40, 60} {
		for name, body := range map[string][]string{
			"tasks":   m.messagesBody(m.Cur(), w, 30),
			"prompts": m.savedBody(w, 30),
			"skills":  m.skillsBody(m.Cur(), w, 30),
		} {
			if len(body) != 30 {
				t.Errorf("%s at %d: %d rows", name, w, len(body))
			}
			text := ansi.Strip(strings.Join(body, "\n"))
			if !strings.Contains(text, "esc agent") {
				t.Errorf("%s at %d has no esc:\n%s", name, w, text)
			}
		}
	}
}
