package app

import (
	"strings"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/brief"
	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/prompts"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// typeKeys types s in the dialog, a key at a time.
func typeKeys(m *Model, s string) {
	for _, r := range s {
		m.dialog.key(m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

// TestBriefSent: the prefix + y asks the questions; the goal and enter is
// enough, and what is picked is said with it.
func TestBriefSent(t *testing.T) {
	m := testModel(t)
	tb := runningTab(t, m)

	m.runCommand("y")
	if _, ok := m.dialog.(*briefForm); !ok {
		t.Fatalf("the prefix + y asks the questions, got %T", m.dialog)
	}
	m.dialog.key(m, keyMsg("enter"))
	if f := m.dialog.(*briefForm); f.err == "" || len(tb.Said) != 0 {
		t.Fatal("nothing answered, nothing is sent")
	}
	typeKeys(m, "fix the login")
	if cmd := m.dialog.key(m, keyMsg("enter")); cmd == nil || m.dialog != nil || len(tb.Said) != 1 || tb.Said[0] != "fix the login" {
		t.Fatalf("the goal alone is sent as written: %q", tb.Said)
	}

	m.runCommand("y")
	f := m.dialog.(*briefForm)
	if !f.answers().Empty() {
		t.Fatal("sent, the next one starts empty")
	}
	typeKeys(m, "fix it")
	m.dialog.key(m, keyMsg("tab"))
	m.dialog.key(m, keyMsg("right"))
	m.dialog.key(m, keyMsg("right"))
	if view := ansi.Strip(f.view(m, 120, 40)); !strings.Contains(view, "[plan, ask me]") || !strings.Contains(view, "Adds: Look into it") {
		t.Fatalf("the choice and what it adds are shown:\n%s", view)
	}
	m.dialog.key(m, keyMsg("ctrl+l"))
	if view := ansi.Strip(f.view(m, 120, 40)); !strings.Contains(view, "Goal:") {
		t.Fatalf("ctrl+l shows the prompt:\n%s", view)
	}
	m.dialog.key(m, keyMsg("esc"))
	if m.dialog != f || f.preview {
		t.Fatal("esc goes back from the prompt to the questions")
	}
	m.dialog.key(m, keyMsg("ctrl+s"))
	if len(tb.Said) != 2 || !strings.HasPrefix(tb.Said[1], brief.Questions[brief.Approach].Choices[1].Says) {
		t.Fatalf("the approach is said first: %q", tb.Said)
	}
}

// TestBriefKept: answers are not lost when the form is left, or when the
// agent cannot take them.
func TestBriefKept(t *testing.T) {
	m := testModel(t)
	tb := runningTab(t, m)
	tb.Light = core.StBlocked
	m.runCommand("y")
	typeKeys(m, "fix it")
	m.dialog.key(m, keyMsg("enter"))
	f, ok := m.dialog.(*briefForm)
	if !ok || f.err == "" || len(tb.Said) != 0 {
		t.Fatal("an agent that is asking gets nothing, and the form stays")
	}
	m.dialog.key(m, keyMsg("esc"))
	if m.dialog != nil {
		t.Fatal("esc leaves it")
	}
	tb.Light = core.StIdle
	m.runCommand("y")
	m.dialog.key(m, keyMsg("enter"))
	if len(tb.Said) != 1 || tb.Said[0] != "fix it" {
		t.Fatalf("the answers were kept: %q", tb.Said)
	}
}

// TestBriefArrows: up and down go through a text's rows before the next
// question.
func TestBriefArrows(t *testing.T) {
	m := testModel(t)
	f := newBriefForm("one\ntwo")
	f.view(m, 120, 40)
	f.key(m, keyMsg("up"))
	if f.cur != brief.Goal {
		t.Fatal("up goes to the first line")
	}
	f.key(m, keyMsg("down"))
	if f.cur != brief.Goal {
		t.Fatal("down goes to the second line")
	}
	f.key(m, keyMsg("down"))
	if f.cur != brief.Approach {
		t.Fatal("down on the last line goes to the next question")
	}
	f.key(m, keyMsg("left"))
	if n := len(brief.Questions[brief.Approach].Choices); f.ans.Pick[brief.Approach] != n {
		t.Fatal("left from none is the last choice")
	}
	f.key(m, keyMsg("backspace"))
	if f.ans.Pick[brief.Approach] != 0 {
		t.Fatal("backspace takes the choice away")
	}
}

// TestBriefInTask: in the task dialog ctrl+r asks the questions with the
// text as the goal, and what they make is the task; asked again, the
// answers are back, unless the text was changed by hand.
func TestBriefInTask(t *testing.T) {
	m := testModel(t)
	m.runCommand("m")
	d := m.dialog.(*messageDialog)
	typeKeys(m, "fix it")
	d.key(m, keyMsg("ctrl+r"))
	if !d.brief.open || d.brief.form.answers().Text[brief.Goal] != "fix it" {
		t.Fatal("the text is the goal")
	}
	d.key(m, keyMsg("tab"))
	d.key(m, keyMsg("right"))
	d.key(m, keyMsg("enter"))
	if m.dialog != d || d.brief.open || !strings.Contains(d.input.Value(), "Goal:\nfix it") {
		t.Fatalf("the prompt is the task: %q", d.input.Value())
	}
	d.key(m, keyMsg("ctrl+r"))
	if a := d.brief.form.answers(); a.Text[brief.Goal] != "fix it" || a.Pick[brief.Approach] != 1 {
		t.Fatalf("the answers are back: %+v", a)
	}
	d.key(m, keyMsg("esc"))
	if m.dialog != d || !strings.Contains(d.input.Value(), "Goal:\nfix it") {
		t.Fatal("esc leaves the task as it was")
	}
	typeKeys(m, "!")
	d.key(m, keyMsg("ctrl+r"))
	if a := d.brief.form.answers(); a.Pick[brief.Approach] != 0 || !strings.HasSuffix(a.Text[brief.Goal], "!") {
		t.Fatalf("changed by hand, the text is the goal: %+v", a)
	}
}

// TestBriefInNewTab: the new tab's first task can be written so too.
func TestBriefInNewTab(t *testing.T) {
	m := testModel(t)
	m.openWizardFor("/r/app")
	w := m.dialog.(*wizard)
	w.key(m, keyMsg("ctrl+r"))
	if !w.brief.open {
		t.Fatal("ctrl+r asks the questions")
	}
	typeKeys(m, "fix it")
	w.key(m, keyMsg("enter"))
	if m.dialog != w || w.brief.open || w.field != fieldTask || w.task.Value() != "fix it" {
		t.Fatalf("the prompt is the task: %q", w.task.Value())
	}
}

// TestBriefFits: the box fits the screen, with the row of the keyboard on
// it, however low or narrow, and long the text.
func TestBriefFits(t *testing.T) {
	m := testModel(t)
	for _, size := range [][2]int{{120, 40}, {80, 24}, {60, 20}} {
		f := newBriefForm(strings.Repeat("a long goal ", 80))
		f.toSend = true
		f.intro = func(*Model) string { return "For login (claude)." }
		for id := range brief.Count {
			f.focus(id)
			view := ansi.Strip(f.view(m, size[0], size[1]))
			if w, h := lipgloss.Width(view), lipgloss.Height(view); w > size[0] || h > size[1] {
				t.Errorf("%v, %s: the box is %d×%d", size, brief.Questions[id].Label, w, h)
			}
			if !strings.Contains(view, "❯ "+brief.Questions[id].Label) && id != brief.Goal {
				t.Errorf("%v: %s is not on the screen:\n%s", size, brief.Questions[id].Label, view)
			}
		}
	}
}

// TestBriefKeepsItsSize: the box is as wide and as high whichever question
// has the keyboard, picked or not, with a text of several rows too, and
// fits the screen; an error or the whole prompt makes it no wider. The
// keys to choose with are always there.
func TestBriefKeepsItsSize(t *testing.T) {
	m := testModel(t)
	for _, size := range [][2]int{{200, 50}, {120, 40}, {120, 33}, {80, 24}, {60, 28}, {60, 20}, {50, 20}, {40, 18}, {35, 18}, {26, 20}, {60, 14}, {40, 12}} {
		for _, goal := range []string{"", "hello\nworld", strings.Repeat("a long goal ", 80)} {
			f := newBriefForm(goal)
			f.toSend = true
			f.intro = func(*Model) string { return "For login (claude)." }
			first := f.view(m, size[0], size[1])
			same := func(what string, height bool) string {
				t.Helper()
				view := f.view(m, size[0], size[1])
				w, h := lipgloss.Width(view), lipgloss.Height(view)
				if w != lipgloss.Width(first) || height && h != lipgloss.Height(first) {
					t.Errorf("%v, %.12q, %s: %d×%d, was %d×%d", size, goal, what, w, h, lipgloss.Width(first), lipgloss.Height(first))
				}
				if h > size[1] {
					t.Errorf("%v, %.12q, %s: %d rows", size, goal, what, h)
				}
				return ansi.Strip(view)
			}
			for id := range brief.Count {
				f.focus(id)
				view := same(brief.Questions[id].Label, true)
				if !inWords(id) && !strings.Contains(view, "← → or 1") {
					t.Errorf("%v, %s: no keys to choose with:\n%s", size, brief.Questions[id].Label, view)
				}
				for n := range brief.Questions[id].Choices {
					f.pick(id, n+1)
					same(brief.Questions[id].Choices[n].Label, true)
				}
				f.pick(id, 0)
			}
			f.err = "not known to be sent: look at the agent before you send it again; your answers are kept"
			for id := range brief.Count {
				f.focus(id)
				if view := same("an error", false); !strings.Contains(view, "❯") && id != brief.Goal || !strings.Contains(view, "esc") {
					t.Errorf("%v, %.12q, %s: the question or the keys are gone:\n%s", size, goal, brief.Questions[id].Label, view)
				}
			}
			f.preview = true
			same("the prompt with an error", false)
			f.err = ""
			same("the prompt", false)
		}
	}
}

// TestBriefDigits: a digit picks that choice, and is text where the answer
// is in words.
func TestBriefDigits(t *testing.T) {
	m := testModel(t)
	f := newBriefForm("")
	m.dialog = f
	typeKeys(m, "2")
	if f.answers().Text[brief.Goal] != "2" {
		t.Fatal("a digit is typed in the goal")
	}
	f.focus(brief.Care)
	typeKeys(m, "3")
	if f.ans.Pick[brief.Care] != 3 {
		t.Fatal("3 picks the third choice")
	}
	typeKeys(m, "4")
	if f.ans.Pick[brief.Care] != 3 {
		t.Fatal("there is no fourth choice")
	}
}

// TestBriefNotTaken: core turning the prompt down, as for an agent that
// has exited, leaves the form with its answers.
func TestBriefNotTaken(t *testing.T) {
	for name, stop := range map[string]func(*core.Tab){
		"exited":  func(a *core.Tab) { a.Light = core.StExited },
		"no pane": func(a *core.Tab) { a.Pane = nil },
	} {
		t.Run(name, func(t *testing.T) {
			m := testModel(t)
			tb := runningTab(t, m)
			m.runCommand("y")
			typeKeys(m, "fix it")
			stop(tb)
			m.dialog.key(m, keyMsg("enter"))
			f, ok := m.dialog.(*briefForm)
			if !ok || f.err == "" || m.briefDraft != f || f.answers().Text[brief.Goal] != "fix it" || len(tb.Said) != 0 {
				t.Fatalf("the form should stay with its answers: %T", m.dialog)
			}
		})
	}
}

// refusingClient is the TUI as a core tells it that turned down what was
// to be typed in, for a reason the TUI did not know.
type refusingClient struct{ *Model }

func (c refusingClient) Tell(ev core.Event) core.Cmd {
	if _, ok := ev.(core.TypedInMsg); ok {
		return nil
	}
	return c.Model.Tell(ev)
}

// TestBriefNotConfirmed: without core's word that it was typed in, the
// answers stay, though the request went through.
func TestBriefNotConfirmed(t *testing.T) {
	m := testModel(t)
	runningTab(t, m)
	m.home().Core.Client = refusingClient{m}
	m.runCommand("y")
	typeKeys(m, "fix it")
	m.dialog.key(m, keyMsg("enter"))
	if f, ok := m.dialog.(*briefForm); !ok || f.err == "" || m.briefDraft != f {
		t.Fatalf("the form should stay: %T", m.dialog)
	}
}

// TestBriefClickOutside: a click outside the box, or in its text, does not
// close it; closed by something else, its answers are still there.
func TestBriefClickOutside(t *testing.T) {
	m := testModel(t)
	runningTab(t, m)
	m.runCommand("y")
	f := m.dialog
	typeKeys(m, "fix it")
	m.View()
	m.Update(tea.MouseClickMsg{X: 0, Y: 28, Button: tea.MouseLeft})
	clickOn(t, m, "fix it", tea.MouseLeft)
	if m.dialog != f {
		t.Fatalf("a click closed it: %T", m.dialog)
	}
	m.dialog = nil
	m.runCommand("y")
	if a := m.dialog.(*briefForm).answers(); a.Text[brief.Goal] != "fix it" {
		t.Fatalf("the answers were lost: %+v", a)
	}
}

// TestBriefCursorShown: the row written on is on a low screen, after lines
// that fill the width, which the text box wraps a row more for.
func TestBriefCursorShown(t *testing.T) {
	m := testModel(t)
	f := newBriefForm("")
	f.toSend = true
	f.view(m, 60, 20)
	in := &f.inputs[brief.Goal]
	full := strings.Repeat("x", in.Width())
	for n := 1; n <= 8; n++ {
		in.SetValue(strings.Repeat(full+"\n", n) + "last")
		for range 2 { // as first drawn, and after
			view := ansi.Strip(f.view(m, 60, 16))
			if !strings.Contains(view, "last") {
				t.Fatalf("%d full lines: the last is not shown:\n%s", n, view)
			}
		}
	}
	in.SetValue("a\nb")
	f.view(m, 60, 20)
	if in.Height() != 2 {
		t.Fatalf("two short lines are %d rows", in.Height())
	}
}

// TestBriefLongPaste: what drawing a long log pasted in takes grows with
// its length, not with its square: ten times the lines, some ten times
// the time. The quickest of a few, as the machine may be busy.
func TestBriefLongPaste(t *testing.T) {
	m := testModel(t)
	draw := func(lines int) time.Duration {
		text := strings.Repeat("some line of a log, long enough to be wrapped in the box it is in, twice\n", lines)
		best := time.Hour
		for range 4 {
			f := newBriefForm(text)
			start := time.Now()
			f.view(m, 80, 24)
			best = min(best, time.Since(start))
		}
		return best
	}
	if short, long := draw(200), draw(2000); long > 40*short {
		t.Fatalf("200 lines took %v, 2000 took %v", short, long)
	}
}

// oldClient is the TUI as told by a core from before the tokens.
type oldClient struct{ *Model }

func (c oldClient) Tell(ev core.Event) core.Cmd {
	if q, ok := ev.(core.TypedInMsg); ok {
		q.Token = ""
		ev = q
	}
	return c.Model.Tell(ev)
}

// TestBriefOldCore: an answer that does not say what it is for is not
// taken for a yes, nor for a no.
func TestBriefOldCore(t *testing.T) {
	m := testModel(t)
	runningTab(t, m)
	m.home().Core.Client = oldClient{m}
	m.runCommand("y")
	typeKeys(m, "fix it")
	f := m.dialog.(*briefForm)
	m.dialog.key(m, keyMsg("enter"))
	if m.dialog != f || m.briefDraft != f || !strings.Contains(f.err, "not known") {
		t.Fatalf("it should say it does not know: %q", f.err)
	}
	if len(m.briefTries) != 0 {
		t.Errorf("answered, it waits no more: %d tries", len(m.briefTries))
	}
}

// TestBriefCutOff: nothing is asked of a core known to be gone, and
// nothing is left waiting for it.
func TestBriefCutOff(t *testing.T) {
	m, _, _, _ := remoteTUI(t, "cat")
	locked(m, func() {
		m.runCommand("y")
		f := m.dialog.(*briefForm)
		typeKeys(m, "fix it")
		m.machineOf(m.Cur()).Away = true
		f.key(m, keyMsg("enter"))
		if m.dialog != f || m.briefDraft != f || !strings.Contains(f.err, "not sent") || len(m.briefTries) != 0 {
			t.Errorf("%T, %q, %d tries", m.dialog, f.err, len(m.briefTries))
		}
	})
}

// TestBriefGivenUpOn: a try never answered for is let go of, and an
// answer after that leaves the user where they are.
func TestBriefGivenUpOn(t *testing.T) {
	m, _, _, _, f, free := lateBrief(t)
	defer free()
	var token string
	locked(m, func() {
		for token = range m.briefTries {
		}
	})
	m.Update(briefLateMsg{token}) // takes the lock itself
	locked(m, func() {
		m.Tell(core.TypedInMsg{A: m.fleet.Ref(m.Cur()), Enter: true, Token: token})
		if len(m.briefTries) != 0 || m.dialog != f || m.briefDraft != f {
			t.Errorf("%d tries, %T", len(m.briefTries), m.dialog)
		}
	})
}

// TestBriefWhileTheQueueSends: put in while a task from the queue waits
// for its enter, the prompt would be sent with it: it is turned down, and
// the answers stay.
func TestBriefWhileTheQueueSends(t *testing.T) {
	m := testModel(t)
	tb := runningTab(t, m)
	m.runCommand("y")
	typeKeys(m, "a draft")
	f := m.dialog.(*briefForm)
	enter := tb.TypeMessage("a task", time.Now())
	tb.AwaitWork = false // seen working before the enter, as Classify has it
	before := tb.Pane.Inputs()
	f.key(m, keyMsg("ctrl+s"))
	if m.dialog != f || m.briefDraft != f || !strings.Contains(f.err, "not sent") || tb.Pane.Inputs() != before || len(tb.Said) != 0 {
		t.Fatalf("typed in beside the task: %T, %q, said %q", m.dialog, f.err, tb.Said)
	}
	m.home().Core.SendEnter(enter().(core.SendEnter))
	if got := tb.Pane.Inputs() - before; got != 1 {
		t.Fatalf("%d keys, want the task's enter alone", got)
	}
	f.key(m, keyMsg("ctrl+s"))
	if m.dialog != nil || len(tb.Said) != 1 {
		t.Fatalf("the task sent, the draft can be put in: %T, %q", m.dialog, f.err)
	}
}

// lateBrief is a TUI of a core in another process, with a prompt by
// questions, "first", that core did not answer for in time: core is held
// until free is called.
func lateBrief(t *testing.T) (m *Model, c *core.Core, tb *core.Tab, told chan any, f *briefForm, free func()) {
	m, c, tb, told = remoteTUI(t, "cat")
	was := core.RunWait
	t.Cleanup(func() { core.RunWait = was })
	core.RunWait = 50 * time.Millisecond
	c.Mu.Lock()
	locked(m, func() {
		m.runCommand("y")
		f = m.dialog.(*briefForm)
		typeKeys(m, "first")
		f.key(m, keyMsg("enter"))
		if m.dialog != f || m.briefDraft != f || !strings.Contains(f.err, "not known") {
			t.Errorf("not answered in time, it should say it does not know: %q", f.err)
		}
	})
	core.RunWait = 10 * time.Second
	return m, c, tb, told, f, c.Mu.Unlock
}

// TestBriefAnsweredLate: the answer coming after the wait closes the form,
// so the prompt is not sent twice.
func TestBriefAnsweredLate(t *testing.T) {
	m, _, _, told, f, free := lateBrief(t)
	free()
	pump(t, m, told, "the form closed", func(v string) bool { return !strings.Contains(v, "Prompt by questions") })
	locked(m, func() {
		if m.dialog == f || m.briefDraft != nil || len(m.briefTries) != 0 {
			t.Errorf("sent after all, the form is done: draft %v, tries %v", m.briefDraft, m.briefTries)
		}
	})
}

// TestBriefLateAnswerIsNotTheNext: the answer for the first prompt, coming
// while a changed one is sent and turned down, is not taken for the
// second's: what was changed stays.
func TestBriefLateAnswerIsNotTheNext(t *testing.T) {
	m, c, tb, _, f, free := lateBrief(t)
	free()
	// Core types the first in, unheard by the TUI, and the agent exits.
	deadline := time.Now().Add(10 * time.Second)
	for said := false; !said; {
		if time.Now().After(deadline) {
			t.Fatal("core never typed the first in")
		}
		time.Sleep(time.Millisecond)
		c.Mu.Lock()
		if said = len(tb.Said) == 1; said {
			tb.Light = core.StExited
		}
		c.Mu.Unlock()
	}
	locked(m, func() {
		typeKeys(m, " and second")
		f.key(m, keyMsg("enter"))
		if m.dialog != f || m.briefDraft != f || f.answers().Text[brief.Goal] != "first and second" || !strings.Contains(f.err, "not sent") {
			t.Errorf("what was changed should stay: %T, %q", m.dialog, f.err)
		}
	})
	c.Mu.Lock()
	defer c.Mu.Unlock()
	if len(tb.Said) != 1 {
		t.Errorf("core typed in %q", tb.Said)
	}
}

// TestBriefEnterIsForItsOwn: enter for a prompt answered late does not
// send one put in after it, for the user to change first.
func TestBriefEnterIsForItsOwn(t *testing.T) {
	m, c, tb, _, f, free := lateBrief(t)
	var first string
	locked(m, func() {
		for token := range m.briefTries {
			first = token
		}
	})
	free()
	locked(m, func() {
		typeKeys(m, " and second")
		f.key(m, keyMsg("ctrl+s"))
		if m.dialog != nil || m.briefDraft != nil {
			t.Errorf("the second was typed in: %T", m.dialog)
		}
	})
	c.Mu.Lock()
	said, before := len(tb.Said), tb.Pane.Inputs()
	c.Mu.Unlock()
	if said != 2 {
		t.Fatalf("both are typed in: %d", said)
	}
	locked(m, func() { m.promptEnter(m.Cur(), first) })
	c.Mu.Lock()
	defer c.Mu.Unlock()
	if got := tb.Pane.Inputs() - before; got != 0 {
		t.Errorf("%d keys for the first, want none", got)
	}
}

// TestBriefLateLeavesTheUserBe: an answer coming once the user has left
// the form and gone to another tab takes neither the keyboard back nor
// the form opened there away.
func TestBriefLateLeavesTheUserBe(t *testing.T) {
	for _, again := range []bool{false, true} {
		m := testModel(t)
		tb := runningTab(t, m)
		m.runCommand("y")
		f := m.dialog.(*briefForm)
		typeKeys(m, "fix it")
		m.briefTries = map[string]briefTry{"late": {form: f, opening: f.opening, text: "fix it"}}
		f.key(m, keyMsg("esc"))
		m.selectTab(1)
		other := runningTab(t, m)
		if again {
			m.runCommand("y")
		}
		cmd := m.Tell(core.TypedInMsg{A: m.fleet.Ref(tb), Enter: true, Token: "late"})
		if m.Cur() != other || cmd == nil {
			t.Fatalf("again %v: the tab should stay, and enter follow", again)
		}
		if again && (m.dialog != f || m.briefDraft != f || f.err == "") {
			t.Fatalf("the form opened since should stay, and say so: %T, %q", m.dialog, f.err)
		}
		if !again && (m.dialog != nil || m.briefDraft != nil) {
			t.Fatal("sent, the draft is done with")
		}
	}
}

// TestPromptEnterIsForThePromptAlone: enter that comes late sends nothing
// the user has typed since, and is pressed once.
func TestPromptEnterIsForThePromptAlone(t *testing.T) {
	m := testModel(t)
	tb := runningTab(t, m)
	c := &m.home().Core
	enter := func(token string) uint64 {
		before := tb.Pane.Inputs()
		m.do(core.PromptEnter{A: m.fleet.Ref(tb), Token: token})
		return tb.Pane.Inputs() - before
	}
	m.do(core.TypeIn{A: m.fleet.Ref(tb), Text: "first", Enter: true, Token: "a"})
	c.Program(core.ProgramRef{Pane: c.PaneRef(tb.PaneOf())}).Input([]byte("\x03and by hand"))
	if n := enter("a"); n != 0 {
		t.Fatalf("%d keys after the prompt was cleared", n)
	}
	m.do(core.TypeIn{A: m.fleet.Ref(tb), Text: "second", Enter: true, Token: "b"})
	if n := enter("b"); n != 1 {
		t.Fatalf("%d keys for the prompt put in last", n)
	}
	if n := enter("b"); n != 0 {
		t.Fatalf("%d keys the second time", n)
	}
	m.do(core.TypeIn{A: m.fleet.Ref(tb), Text: "third", Enter: true, Token: "c"})
	tb.Light = core.StBlocked
	if n := enter("c"); n != 0 {
		t.Fatalf("%d keys to an agent that has come to ask something", n)
	}
}

// TestSavedPromptsOneAfterAnother: the enter for a saved prompt does not
// send one put in after it to be changed first.
func TestSavedPromptsOneAfterAnother(t *testing.T) {
	m := testModel(t)
	tb := runningTab(t, m)
	m.usePrompt(tb, prompts.Prompt{Text: "send me", Enter: true})
	first := tb.PromptedToken
	if !strings.HasPrefix(first, savedToken) || tb.PromptedInto == nil {
		t.Fatalf("no enter to come: %q", first)
	}
	m.usePrompt(tb, prompts.Prompt{Text: "change me"})
	before := tb.Pane.Inputs()
	m.promptEnter(tb, first)
	if n := tb.Pane.Inputs() - before; n != 0 {
		t.Fatalf("%d keys after the second", n)
	}
	m.usePrompt(tb, prompts.Prompt{Text: "and me", Enter: true})
	second := tb.PromptedToken
	before = tb.Pane.Inputs()
	m.promptEnter(tb, first)
	m.promptEnter(tb, second)
	if n := tb.Pane.Inputs() - before; second == first || n != 1 {
		t.Fatalf("%d keys, want the third's own enter", n)
	}
}
