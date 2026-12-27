package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/state"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// mixed are messages of the user's among others: a, x, b, y.
func mixed() []state.Message {
	return []state.Message{
		{Text: "task a", By: state.ByUser},
		{Text: "message x", By: "agent 2 (codex)", Auto: true},
		{Text: "task b"}, // of before By was kept
		{Text: "message y", By: state.ByReview},
	}
}

func order(list []state.Message) string {
	var out []string
	for _, msg := range list {
		out = append(out, msg.Text[strings.LastIndex(msg.Text, " ")+1:])
	}
	return strings.Join(out, " ")
}

// TestF3Views: the user's tasks and the others' messages are apart, with
// how many there are, who sent them and why they wait.
func TestF3Views(t *testing.T) {
	m := testModel(t)
	m.Cur().Messages = mixed()
	m.Update(tea.KeyPressMsg{Code: tea.KeyF3})
	screen := func() string { return ansi.Strip(m.View().Content) }
	v := screen()
	for _, want := range []string{"[my tasks 2]", "from agents 2", "task a", "task b"} {
		if !strings.Contains(v, want) {
			t.Errorf("no %q in the user's tasks:\n%s", want, v)
		}
	}
	if strings.Contains(v, "message x") || strings.Contains(v, "message y") {
		t.Errorf("the others' messages are not among them:\n%s", v)
	}
	clickOn(t, m, "from agents 2", tea.MouseLeft)
	v = screen()
	for _, want := range []string{"[from agents 2]", "message x", "from agent 2 (codex)", "message y", "from code review", `waits for you: send_findings = "ask"`} {
		if !strings.Contains(v, want) {
			t.Errorf("no %q in the others' messages:\n%s", want, v)
		}
	}
	if strings.Contains(v, "task a") {
		t.Errorf("the user's are not among them:\n%s", v)
	}
	m.Cur().QueuePaused = true
	m.Update(keyMsg("j"))
	if v = screen(); !strings.Contains(v, "paused: the agent did not take") {
		t.Errorf("the queue being paused is not said:\n%s", v)
	}
	// Round, both ways.
	for _, c := range []struct {
		key  string
		want f3View
	}{{"right", f3Saved}, {"right", f3Mine}, {"left", f3Saved}, {"left", f3Agents}, {"left", f3Mine}} {
		if m.Update(keyMsg(c.key)); m.f3 != c.want || m.msgCursor != core.NoMessage {
			t.Fatalf("%s: view %d, want %d, cursor %d", c.key, m.f3, c.want, m.msgCursor)
		}
	}
}

// TestF3KeysInAView: the cursor and the keys are for what the view lists,
// and the messages of the other view keep their places.
func TestF3KeysInAView(t *testing.T) {
	m := testModel(t)
	login := m.Cur()
	login.Messages = mixed()
	m.Update(tea.KeyPressMsg{Code: tea.KeyF3})
	press := func(keys ...string) {
		for _, k := range keys {
			m.Update(keyMsg(k))
		}
	}
	press("j", "j", "j")
	if m.msgCursor != 1 {
		t.Fatalf("the cursor stops at the last one shown: %d", m.msgCursor)
	}
	press("K")
	if got := order(login.Messages); got != "b x a y" || m.msgCursor != 0 {
		t.Fatalf("K: %s, cursor %d", got, m.msgCursor)
	}
	press("K") // the first already
	press("J")
	if got := order(login.Messages); got != "a x b y" || m.msgCursor != 1 {
		t.Fatalf("J: %s, cursor %d", got, m.msgCursor)
	}
	press("J")
	if got := order(login.Messages); got != "a x b y" {
		t.Fatalf("J on the last one shown: %s", got)
	}
	press(" ")
	if !login.Messages[2].Auto || login.Messages[3].Auto {
		t.Fatalf("space: %+v", login.Messages)
	}
	press("d")
	if got := order(login.Messages); got != "a x y" || m.msgCursor != 0 {
		t.Fatalf("d: %s, cursor %d", got, m.msgCursor)
	}
	press("right", "j", "j", "e")
	d, ok := m.dialog.(*messageDialog)
	if !ok || d.input.Value() != "message y" {
		t.Fatalf("e edits the one picked: %T", m.dialog)
	}
	d.input.SetValue("message z")
	press("enter")
	if got := order(login.Messages); got != "a x z" || m.f3 != f3Agents || login.Messages[2].Mine() {
		t.Fatalf("edited, it stays in its view: %s, view %d", got, m.f3)
	}
	// A new task is the user's, and shown.
	press("n")
	m.dialog.(*messageDialog).input.SetValue("task c")
	press("enter")
	if m.f3 != f3Mine || !login.Messages[3].Mine() || order(login.Messages) != "a x z c" {
		t.Fatalf("a new task: view %d, %+v", m.f3, login.Messages)
	}
}

// TestF3OpensWhereSomethingWaits: opened with nothing in the view it would
// show, F3 shows the one that has something.
func TestF3OpensWhereSomethingWaits(t *testing.T) {
	m := testModel(t)
	m.Cur().Messages = []state.Message{{Text: "findings", By: state.ByReview}}
	m.Update(tea.KeyPressMsg{Code: tea.KeyF3})
	if m.f3 != f3Agents {
		t.Fatalf("view %d", m.f3)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	if m.f3 != f3Mine {
		t.Fatalf("the empty view can still be shown: %d", m.f3)
	}
	refs := m.Cur().TaskRefs()
	if len(refs) != 1 || slices.Contains(f3Refs(m.Cur(), f3Mine), refs[0]) {
		t.Fatal("it is not the user's")
	}
}

// TestF3LongMessageFromAnAgent: picked, one longer than the panel is shown
// from its top, with who sent it.
func TestF3LongMessageFromAnAgent(t *testing.T) {
	m := testModel(t)
	m.Cur().Messages = []state.Message{
		{Text: "short", By: state.ByNerdr},
		{Text: "first line\n" + strings.Repeat("more\n", 100), By: "agent 2 (codex)", Sandboxed: true},
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyF3})
	m.Update(keyMsg("j"))
	m.Update(keyMsg("j"))
	body := ansi.Strip(strings.Join(m.messagesBody(m.Cur(), 60, 20), "\n"))
	for _, want := range []string{"from agent 2 (codex)", "waits for you: it comes from a sandbox", "first line"} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q:\n%s", want, body)
		}
	}
}
