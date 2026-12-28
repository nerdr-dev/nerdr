package app

import (
	"strings"
	"testing"

	"github.com/nerdr-dev/nerdr/internal/prompts"
	"github.com/nerdr-dev/nerdr/internal/state"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// whereIs is where the screen shows s.
func whereIs(t *testing.T, m *Model, s string) (x, y int) {
	t.Helper()
	view := ansi.Strip(m.View().Content)
	for y, line := range strings.Split(view, "\n") {
		if i := strings.Index(line, s); i >= 0 {
			return ansi.StringWidth(line[:i]), y
		}
	}
	t.Fatalf("%q is not on the screen:\n%s", s, view)
	return 0, 0
}

// dragOver presses on from and moves the pointer to to, the button held.
func dragOver(t *testing.T, m *Model, from, to string) (x, y int) {
	t.Helper()
	x, y = whereIs(t, m, from)
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	x, y = whereIs(t, m, to)
	m.Update(tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseLeft})
	return x, y
}

func drop(m *Model, x, y int) { m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft}) }

// savedOrder is the prompts in the file, in order.
func savedOrder(t *testing.T) string {
	t.Helper()
	ps, err := prompts.Load()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, p := range ps {
		out = append(out, strings.TrimPrefix(p.Text, "prompt "))
	}
	return strings.Join(out, " ")
}

func savedModel(t *testing.T) *Model {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := testModel(t)
	if err := prompts.Save([]prompts.Prompt{{Text: "prompt a"}, {Text: "prompt b", Enter: true}, {Text: "prompt c"}}); err != nil {
		t.Fatal(err)
	}
	return m
}

// TestDragTask: a task dragged past others goes where it is let go, those
// of the other view keeping their places, also when one was sent meanwhile.
func TestDragTask(t *testing.T) {
	m := testModel(t)
	login := m.Cur()
	mine := func(s string) state.Message { return state.Message{Text: "message " + s, By: state.ByUser} }
	login.Messages = []state.Message{mine("a"), {Text: "message x", By: state.ByReview}, mine("b"), mine("c"), mine("d")}
	m.Update(tea.KeyPressMsg{Code: tea.KeyF3})

	x, y := dragOver(t, m, "message a", "message c")
	if v := ansi.Strip(m.View().Content); !strings.Contains(v, "▼ [ ] message c") || !strings.Contains(v, "≡ [ ] message a") || !strings.Contains(v, "esc leaves it") {
		t.Fatalf("where it goes is not shown:\n%s", v)
	}
	if got := order(login.Messages); got != "a x b c d" {
		t.Fatalf("moved before it was let go: %s", got)
	}
	drop(m, x, y)
	if got := order(login.Messages); got != "b x c a d" || m.msgCursor != 2 {
		t.Fatalf("dragged down: %s, cursor %d", got, m.msgCursor)
	}
	x, y = dragOver(t, m, "message d", "message b")
	if v := ansi.Strip(m.View().Content); !strings.Contains(v, "▲ [ ] message b") {
		t.Fatalf("where it goes is not shown:\n%s", v)
	}
	login.Messages = login.Messages[1:] // b, the one it is let go on, sent
	drop(m, x, y)
	if got := order(login.Messages); got != "x c a d" || m.drag != dragNone {
		t.Fatalf("its place gone, it stays: %s", got)
	}
	// Esc leaves it, and only that; a click picks.
	x, y = dragOver(t, m, "message d", "message c")
	m.Update(keyMsg("esc"))
	drop(m, x, y)
	if got := order(login.Messages); got != "x c a d" || !m.panelMessages() || m.drag != dragNone {
		t.Fatalf("esc: %s", got)
	}
	clickOn(t, m, "message a", tea.MouseLeft)
	if m.msgCursor != 1 {
		t.Fatalf("a click picks: %d", m.msgCursor)
	}
}

// TestDragTaskStaysWithItsAgent: a task is not dragged to another agent's.
func TestDragTaskStaysWithItsAgent(t *testing.T) {
	m := testModel(t)
	o := m.Cur()
	o.Messages = []state.Message{{Text: "message a", By: state.ByUser}, {Text: "message b", By: state.ByUser}}
	o.Inactive = []state.Message{{Text: "message z", By: state.ByUser, Gone: 2}}
	m.Update(tea.KeyPressMsg{Code: tea.KeyF3})
	x, y := dragOver(t, m, "message a", "message z")
	drop(m, x, y)
	if order(o.Messages) != "a b" || order(o.Inactive) != "z" {
		t.Fatalf("%s | %s", order(o.Messages), order(o.Inactive))
	}
}

// TestMoveSavedPrompt: the keys and the mouse move a saved prompt in F3,
// and the file with it; not over a file changed by hand meanwhile.
func TestMoveSavedPrompt(t *testing.T) {
	m := savedModel(t)
	m.openF3(f3Saved)
	for _, c := range []struct{ key, want string }{
		{"J", "b a c"}, {"shift+down", "b c a"}, {"J", "b c a"}, {"K", "b a c"}, {"shift+up", "a b c"}, {"K", "a b c"},
	} {
		if m.Update(keyMsg(c.key)); savedOrder(t) != c.want {
			t.Fatalf("%s: %s, want %s", c.key, savedOrder(t), c.want)
		}
	}
	x, y := dragOver(t, m, "prompt a", "prompt c")
	drop(m, x, y)
	if got := savedOrder(t); got != "b c a" || m.saved.cursor != 2 {
		t.Fatalf("dragged: %s, cursor %d", got, m.saved.cursor)
	}
	x, y = dragOver(t, m, "prompt a", "prompt b")
	if err := prompts.Save([]prompts.Prompt{{Text: "prompt a"}, {Text: "prompt new"}}); err != nil {
		t.Fatal(err)
	}
	drop(m, x, y)
	if got := savedOrder(t); got != "a new" {
		t.Fatalf("written over what was changed by hand: %s", got)
	}
	// Changed between the two only, the ends as they were.
	write := func(ss ...string) {
		var ps []prompts.Prompt
		for _, s := range ss {
			ps = append(ps, prompts.Prompt{Text: "prompt " + s})
		}
		if err := prompts.Save(ps); err != nil {
			t.Fatal(err)
		}
		m.loadPrompts()
	}
	write("a", "b", "c")
	x, y = dragOver(t, m, "prompt a", "prompt c")
	shown := m.saved.list
	write("a", "x", "c")
	m.saved.list = shown // not read again since
	drop(m, x, y)
	if got := savedOrder(t); got != "a x c" {
		t.Fatalf("moved past one not shown: %s", got)
	}
	write("a", "new")
	// The hints are buttons.
	m.saved.cursor = 0
	clickOn(t, m, "J move down", tea.MouseLeft)
	if got := savedOrder(t); got != "new a" {
		t.Fatalf("J clicked: %s", got)
	}
}

// TestMoveInPromptPicker: the list the prefix + p opens is moved in too,
// and says how; filtered it is not, and a click still uses a prompt.
func TestMoveInPromptPicker(t *testing.T) {
	m := savedModel(t)
	tb := runningTab(t, m)
	m.runCommand("p")
	d := m.dialog.(*promptPicker)
	if v := ansi.Strip(m.View().Content); !strings.Contains(v, "shift+↓ move down · shift+↑ move up · or drag") {
		t.Fatalf("the keys are not shown:\n%s", v)
	}
	m.Update(keyMsg("shift+down"))
	if got := savedOrder(t); got != "b a c" || d.cursor != 1 {
		t.Fatalf("shift+down: %s, cursor %d", got, d.cursor)
	}
	clickOn(t, m, "shift+↑ move up", tea.MouseLeft)
	if got := savedOrder(t); got != "a b c" || d.cursor != 0 {
		t.Fatalf("shift+up clicked: %s, cursor %d", got, d.cursor)
	}
	x, y := dragOver(t, m, "prompt c", "prompt a")
	drop(m, x, y)
	if got := savedOrder(t); got != "c a b" || m.dialog != dialog(d) || len(tb.Said) != 0 {
		t.Fatalf("dragged: %s, used %q", got, tb.Said)
	}
	// Dragged off and back is no click.
	x0, y0 := whereIs(t, m, "prompt c")
	dragOver(t, m, "prompt c", "prompt b")
	drop(m, x0, y0)
	if got := savedOrder(t); got != "c a b" || len(tb.Said) != 0 {
		t.Fatalf("dragged back: %s, used %q", got, tb.Said)
	}
	m.Update(tea.KeyPressMsg{Code: 'b', Text: "b"})
	m.Update(keyMsg("shift+up"))
	if v := ansi.Strip(m.View().Content); savedOrder(t) != "c a b" || !strings.Contains(v, "clear the filter to move") {
		t.Fatalf("moved while filtered: %s\n%s", savedOrder(t), v)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	clickOn(t, m, "prompt a", tea.MouseLeft)
	if m.dialog != nil || len(tb.Said) != 1 || tb.Said[0] != "prompt a" {
		t.Fatalf("a click uses it: %q", tb.Said)
	}
}

// TestDragListChanged: with a task sent while the button is held, and the
// list drawn anew, no other task is moved or picked in its place; of two
// the same, neither.
func TestDragListChanged(t *testing.T) {
	mine := func(s string) state.Message { return state.Message{Text: "message " + s, By: state.ByUser} }
	for _, c := range []struct {
		queue    string
		from, to int
		want     string
	}{
		{"x a b a c", 3, 2, "a b a c"},
		{"a b c d", 1, 3, "b c d"},
		{"a b c d", 1, 1, "b c d"}, // a click
	} {
		m := testModel(t)
		o := m.Cur()
		for _, s := range strings.Fields(c.queue) {
			o.Messages = append(o.Messages, mine(s))
		}
		m.Update(tea.KeyPressMsg{Code: tea.KeyF3})
		x, y := whereIs(t, m, "message "+strings.Fields(c.queue)[0])
		m.Update(tea.MouseClickMsg{X: x, Y: y + c.from, Button: tea.MouseLeft})
		m.Update(tea.MouseMotionMsg{X: x, Y: y + c.to, Button: tea.MouseLeft})
		m.View()
		o.Messages = o.Messages[1:]
		if v := ansi.Strip(m.draw()); strings.ContainsAny(v, "≡▲▼") {
			t.Errorf("%s: marks at rows that have moved:\n%s", c.queue, v)
		}
		m.View()
		drop(m, x, y+c.to)
		if got := order(o.Messages); got != c.want || m.msgCursor >= 0 || m.drag != dragNone {
			t.Errorf("%s: %s, want %s, cursor %d", c.queue, got, c.want, m.msgCursor)
		}
	}
}

// TestPickerCursorInShorterList: a prompt gone from the file, moving it
// leaves the cursor in the list there is now.
func TestPickerCursorInShorterList(t *testing.T) {
	m := savedModel(t)
	m.runCommand("p")
	d := m.dialog.(*promptPicker)
	d.cursor = 2
	if err := prompts.Save([]prompts.Prompt{{Text: "prompt a"}}); err != nil {
		t.Fatal(err)
	}
	m.Update(keyMsg("shift+up"))
	if d.cursor != 0 || len(d.matches(m)) != 1 {
		t.Fatalf("cursor %d of %d", d.cursor, len(d.matches(m)))
	}
}

// TestDragTaskRemote: with core in another process a task goes past
// several in one, and not part of the way when one of them has changed.
func TestDragTaskRemote(t *testing.T) {
	m, c, tb, told := remoteTUI(t, "sh", "-c", "sleep 60")
	mine := func(s string) state.Message { return state.Message{Text: "message " + s, By: state.ByUser} }
	set := func(ss ...string) {
		c.Mu.Lock()
		tb.Messages = nil
		for _, s := range ss {
			tb.Messages = append(tb.Messages, mine(s))
		}
		c.Mu.Unlock()
		c.Notify()
	}
	got := func() string {
		c.Mu.Lock()
		defer c.Mu.Unlock()
		return order(tb.Messages)
	}
	pump(t, m, told, "the tab", func(v string) bool { return strings.Contains(v, "login") })
	m.Update(tea.KeyPressMsg{Code: tea.KeyF3})
	set("a", "b", "c")
	pump(t, m, told, "the tasks", func(v string) bool { return strings.Contains(v, "message c") })
	x, y := dragOver(t, m, "message a", "message c")
	drop(m, x, y)
	if got() != "b c a" || m.msgCursor != 2 {
		t.Fatalf("dragged: %s, cursor %d", got(), m.msgCursor)
	}
	// Another client changes the last one, which this one has not seen.
	x, y = dragOver(t, m, "message b", "message a")
	c.Mu.Lock()
	tb.Messages[2].Auto = true
	c.Mu.Unlock()
	drop(m, x, y)
	if got() != "b c a" {
		t.Fatalf("moved part of the way: %s", got())
	}

	// One step, of two the same: the one dragged gone from core, the other
	// is not moved in its place.
	set("a", "b", "a", "c")
	pump(t, m, told, "the tasks anew", func(string) bool {
		return order(m.Cur().Messages) == "a b a c"
	})
	x, y = whereIs(t, m, "message b")
	m.Update(tea.MouseClickMsg{X: x, Y: y + 1, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseLeft})
	if m.rowDrag == nil || m.rowDrag.from != 2 || m.rowDrag.to != 1 {
		t.Fatalf("not dragging the second a over b: %+v", m.rowDrag)
	}
	c.Mu.Lock()
	tb.Messages = append(tb.Messages[:2:2], tb.Messages[3:]...)
	c.Mu.Unlock()
	drop(m, x, y)
	if got() != "a b c" {
		t.Fatalf("the other one was moved: %s", got())
	}
}
