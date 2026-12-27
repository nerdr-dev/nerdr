package app

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/detect"
	"github.com/nerdr-dev/nerdr/internal/prompts"
	"github.com/nerdr-dev/nerdr/internal/state"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// TestSavedPromptPicked: the prefix + l lists the saved prompts; one is
// picked by its number or enter, typed into the agent, and enter pressed
// after it only when the prompt says so.
func TestSavedPromptPicked(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := testModel(t)
	tb := runningTab(t, m)
	if err := prompts.Save([]prompts.Prompt{
		{Text: "commit, push and open a pull request", Enter: true},
		{Text: "rebase on main"},
	}); err != nil {
		t.Fatal(err)
	}

	m.runCommand("p")
	d, ok := m.dialog.(*promptPicker)
	if !ok {
		t.Fatal("the prefix + p opens the saved prompts")
	}
	view := ansi.Strip(d.view(m, 100, 30))
	if !strings.Contains(view, "commit, push and open a pull request") || !strings.Contains(view, "rebase on main") {
		t.Fatalf("both are listed:\n%s", view)
	}
	before := tb.Pane.Inputs()
	d.key(m, keyMsg("2"))
	if m.dialog != nil || len(tb.Said) != 1 || tb.Said[0] != "rebase on main" || tb.Pane.Inputs() != before+1 {
		t.Fatalf("typed in as a paste, without enter: %q", tb.Said)
	}

	m.runCommand("p")
	d = m.dialog.(*promptPicker)
	for _, r := range "push" {
		d.key(m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if hits := d.matches(m); len(hits) != 1 || hits[0] != 0 {
		t.Fatalf("typing finds it: %v", hits)
	}
	cmd := d.key(m, keyMsg("enter"))
	if len(tb.Said) != 2 || tb.Said[1] != "commit, push and open a pull request" {
		t.Fatalf("enter uses the one found: %q", tb.Said)
	}
	before = tb.Pane.Inputs()
	m.Update(promptEnterMsg{t: tb, token: tb.PromptedToken})
	if tb.Pane.Inputs() != before+1 || cmd == nil {
		t.Fatal("enter is pressed after a prompt that says so")
	}
}

// TestSavedPromptWritten: a prompt is saved from the list and kept in the
// file, its enter as ticked; F3's second view lists, changes and deletes
// them.
func TestSavedPromptWritten(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := testModel(t)

	m.runCommand("p")
	m.dialog.key(m, keyMsg("ctrl+n"))
	e, ok := m.dialog.(*promptDialog)
	if !ok || !e.enter {
		t.Fatal("ctrl+n writes a new one, sent with enter to start with")
	}
	e.text.input.SetValue("run the tests")
	e.key(m, tea.KeyPressMsg{Code: tea.KeyTab})
	e.key(m, keyMsg("enter"))
	if _, ok := m.dialog.(*promptPicker); !ok {
		t.Fatal("saved, the list is back")
	}
	ps, _ := prompts.Load()
	if len(ps) != 1 || ps[0].Text != "run the tests" || ps[0].Enter {
		t.Fatalf("kept in the file, tab having turned enter off: %+v", ps)
	}
	m.dialog = nil

	m.handleKey(keyMsg("f3"))
	m.handleKey(keyMsg("right"))
	if m.f3 != f3Agents {
		t.Fatal("→ in F3 shows the messages from agents first")
	}
	m.handleKey(keyMsg("right"))
	if m.f3 != f3Saved {
		t.Fatal("→ in F3 shows the saved prompts")
	}
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "saved prompts") || !strings.Contains(view, "run the tests") {
		t.Fatalf("F3 lists them:\n%s", view)
	}
	m.handleKey(keyMsg(" "))
	if ps, _ := prompts.Load(); !ps[0].Enter {
		t.Fatal("space turns enter on")
	}
	m.handleKey(keyMsg("e"))
	e = m.dialog.(*promptDialog)
	e.text.input.SetValue("run all the tests")
	e.key(m, keyMsg("enter"))
	if ps, _ := prompts.Load(); len(ps) != 1 || ps[0].Text != "run all the tests" || !ps[0].Enter {
		t.Fatalf("changed in its place: %+v", ps)
	}
	m.handleKey(keyMsg("d"))
	if ps, _ := prompts.Load(); len(ps) != 0 {
		t.Fatalf("d deletes it: %+v", ps)
	}
	m.handleKey(keyMsg("left"))
	if m.f3 == f3Saved {
		t.Fatal("← goes back to the tasks")
	}
	m.handleKey(keyMsg("tab"))
	if m.f3 != f3Saved {
		t.Fatal("tab in F3 shows the saved prompts")
	}
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if m.f3 == f3Saved {
		t.Fatal("shift+tab goes back to the tasks")
	}
}

// TestSavedPromptFileKept: a file that does not read is not written over,
// and what was added to it by hand while the list was open stays; of two
// prompts with the same text, the one changed is the one picked.
func TestSavedPromptFileKept(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := testModel(t)
	if err := prompts.Save([]prompts.Prompt{{Text: "push", Enter: true}, {Text: "push"}}); err != nil {
		t.Fatal(err)
	}
	m.handleKey(keyMsg("f3"))
	m.handleKey(keyMsg("left"))

	// The second "push" is changed, not the first.
	m.handleKey(keyMsg("down"))
	m.handleKey(keyMsg("e"))
	e := m.dialog.(*promptDialog)
	e.text.input.SetValue("push the branch")
	e.key(m, keyMsg("enter"))
	ps, _ := prompts.Load()
	if len(ps) != 2 || ps[0] != (prompts.Prompt{Text: "push", Enter: true}) || ps[1] != (prompts.Prompt{Text: "push the branch"}) {
		t.Fatalf("the second should be changed: %+v", ps)
	}

	// Added by hand meanwhile: kept when one is changed in F3.
	if err := prompts.Save(append(ps, prompts.Prompt{Text: "rebase"})); err != nil {
		t.Fatal(err)
	}
	m.handleKey(keyMsg(" "))
	ps, _ = prompts.Load()
	if len(ps) != 3 || ps[2].Text != "rebase" || !ps[1].Enter {
		t.Fatalf("the one added by hand should stay: %+v", ps)
	}

	// A file that does not read is left as it is.
	bad := []byte("[[prompt]\ntext = \"half written\"\n")
	if err := os.WriteFile(prompts.Path(), bad, 0644); err != nil {
		t.Fatal(err)
	}
	m.handleKey(keyMsg("d"))
	m.handleKey(keyMsg("n"))
	e = m.dialog.(*promptDialog)
	e.text.input.SetValue("new one")
	e.key(m, keyMsg("enter"))
	if m.dialog != e || e.err == "" {
		t.Fatal("not saved, the dialog stays with what was written")
	}
	if got, _ := os.ReadFile(prompts.Path()); string(got) != string(bad) {
		t.Fatalf("the file was written over:\n%s", got)
	}
}

// TestSavedPromptEnterToItsAgent: the enter after a saved prompt goes to
// the program it was typed into, wherever the keyboard is, and to none
// started in its place since.
func TestSavedPromptEnterToItsAgent(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := testModel(t)
	tb := runningTab(t, m)
	cmd := m.usePrompt(tb, prompts.Prompt{Text: "push", Enter: true})
	if cmd == nil {
		t.Fatal("enter is to follow")
	}
	msg := promptEnterMsg{t: tb, token: tb.PromptedToken}
	m.handleKey(keyMsg("f3")) // the keyboard to the panel
	before := tb.Pane.Inputs()
	m.Update(msg)
	if tb.Pane.Inputs() != before+1 {
		t.Fatal("enter goes to the agent it was typed into")
	}

	m.usePrompt(tb, prompts.Prompt{Text: "push", Enter: true})
	msg.token = tb.PromptedToken
	old := tb.Pane
	runningTab(t, m) // restarted: another program in the tab
	if tb.Pane == old {
		t.Fatal("the pane should be a new one")
	}
	before = tb.Pane.Inputs()
	m.Update(msg)
	if tb.Pane.Inputs() != before {
		t.Fatal("no enter for a program that never had the prompt")
	}
}

// TestPrefixSentToTheAgentIsTyped: the prefix itself, sent with i, is a key
// like any other: ctrl+a goes to the start of the line, where backspace
// erases nothing, so a text put in is still there for the queue to wait
// for, and a late enter is not pressed.
func TestPrefixSentToTheAgentIsTyped(t *testing.T) {
	m := testModel(t)
	tb := runningTab(t, m)
	tb.Raw = detect.Idle
	c := &m.home().Core
	c.Cfg.Prefix = "ctrl+a"
	m.focus = core.FocusAgent
	m.do(core.TypeIn{A: m.fleet.Ref(tb), Text: "abc", Enter: true, Token: "a"})
	m.runCommand("i")
	before := tb.Pane.Inputs()
	m.do(core.PromptEnter{A: m.fleet.Ref(tb), Token: "a"})
	if tb.Pane.Inputs() != before {
		t.Fatal("enter pressed, though the user had typed the prefix")
	}
	c.Program(core.ProgramRef{Pane: c.PaneRef(tb.PaneOf())}).Input([]byte("\x7f\x7f\x7f"))
	defer func(d time.Duration) { core.DraftWait = d }(core.DraftWait)
	core.DraftWait = 0 // for what the keys alone say is there
	tb.Messages = []state.Message{{Text: "next", Auto: true}}
	time.Sleep(core.QueueQuiet + 100*time.Millisecond)
	if !tb.ReadyForMessage(false) {
		t.Fatal("not ready but for the draft: the test shows nothing")
	}
	if c.DeliverQueue(tb, time.Now()) != nil {
		t.Fatal("typed in after the draft")
	}
}
