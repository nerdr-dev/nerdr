package app

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/fleet"
	"github.com/nerdr-dev/nerdr/internal/schedule"
	"github.com/nerdr-dev/nerdr/internal/workspace"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// The scheduled tasks, the prefix and z: what nerdr starts by itself at
// set times, each time in a new tab. Core keeps and runs them (see
// core/schedules.go); here they are listed, added and changed.

// schedulesDialog lists the scheduled tasks of machine mc.
type schedulesDialog struct {
	mc     *fleet.Machine
	cursor int
}

func (m *Model) openSchedules() tea.Cmd {
	m.dialog = &schedulesDialog{mc: m.dialogOn()}
	return nil
}

func (d *schedulesDialog) machine() *fleet.Machine { return d.mc }

// reopen lists the tasks of the machine chosen instead.
func (d *schedulesDialog) reopen(m *Model) tea.Cmd { return m.openSchedules() }

func (d *schedulesDialog) key(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	list := d.mc.Core.Schedules
	d.cursor = max(min(d.cursor, len(list)-1), 0)
	k := msg.String()
	switch k {
	case "esc", "q", "ctrl+c":
		m.dialog = nil
		return nil
	case "up", "k":
		d.cursor = max(d.cursor-1, 0)
		return nil
	case "down", "j":
		d.cursor = min(d.cursor+1, max(len(list)-1, 0))
		return nil
	case "n", "a":
		return m.openScheduleForm(d, schedule.Schedule{})
	}
	if at, ok := listJump(k, d.cursor, len(list)); ok {
		d.cursor = at
		return nil
	}
	if d.cursor >= len(list) {
		return nil
	}
	s := list[d.cursor]
	switch k {
	case "enter", "e":
		return m.openScheduleForm(d, s)
	case "space":
		return m.doOn(d.mc, core.PauseSchedule{ID: s.ID, Paused: !s.Paused})
	case "r":
		m.toast("running " + s.Name + " now: its tab comes when its worktree is made")
		return m.doOn(d.mc, core.RunSchedule{ID: s.ID})
	case "x", "delete":
		back := func(m *Model) tea.Cmd {
			m.dialog = d
			return nil
		}
		m.dialog = &confirm{
			title:     "Delete the scheduled task " + s.Name + "?",
			lines:     []string{"It does not run again. The tabs it made stay."},
			defaultNo: true,
			yesLabel:  "Delete", noLabel: "Cancel",
			yes: func(m *Model) tea.Cmd {
				m.dialog = d
				return m.doOn(d.mc, core.DeleteSchedule{ID: s.ID})
			},
			no: back,
		}
	}
	return nil
}

func (d *schedulesDialog) view(m *Model, w, h int) string {
	list := d.mc.Core.Schedules
	d.cursor = max(min(d.cursor, len(list)-1), 0)
	sel := lipgloss.NewStyle().Foreground(lipgloss.Color("110")).Bold(true)
	inner := boxInner(w)
	var lines []string
	if len(list) == 0 {
		lines = append(lines, "None yet. A scheduled task runs by itself at its time, such as",
			"“update the dependencies” every Wednesday at 10:00: nerdr makes a",
			"new tab on a branch of its own, and gives its agent the task.")
	}
	// Two rows each; the box's own, and the keys, take 8.
	room := max((h-8)/2, 1)
	top := max(min(d.cursor-room/2, len(list)-room), 0)
	for i := top; i < min(top+room, len(list)); i++ {
		s := list[i]
		head := cursorLine(i == d.cursor, s.Name+"  "+s.When+" · "+scheduleRepos(s.Repos), sel)
		sub := "    " + dim(scheduleState(s))
		if with := scheduleWith(s); with != "" {
			sub += dim(" · " + with)
		}
		if s.LastErr != "" {
			sub += warn(" · " + s.LastErr)
		}
		lines = append(lines, m.onClick(ansi.Truncate(head, inner, "…")+"\n"+ansi.Truncate(sub, inner, "…"), func(*Model) tea.Cmd {
			d.cursor = i
			return nil
		}))
	}
	if len(list) > room {
		lines = append(lines, dim("    "+core.Plural(len(list), "task")+" · ↑↓ for more"))
	}
	keys := []string{"n", "new"}
	if len(list) > 0 {
		keys = append(keys, "enter", "change", " ", core.OnOff(list[d.cursor].Paused, "resume", "pause"), "r", "run now", "x", "delete")
	}
	lines = append(lines, "", m.withMachineKey(m.keys(append(keys, "esc", "close")...)))
	return box(m.onTitle("Scheduled tasks"), lines, w)
}

// scheduleState is when s runs next, and when it last did, by the clock
// of its machine.
func scheduleState(s schedule.Schedule) string {
	const form = "Mon 2 Jan 15:04"
	out := "done"
	switch {
	case s.Paused:
		out = "paused"
	case !s.Next.IsZero():
		out = "next " + s.Next.Format(form)
	}
	if !s.LastRun.IsZero() {
		out += " · last ran " + s.LastRun.Format(form)
	}
	return out
}

// scheduleWith is the agent s names, with its model and effort; "" for the
// one a new tab has.
func scheduleWith(s schedule.Schedule) string {
	return strings.Join(strings.Fields(s.Agent+" "+s.Model+" "+s.Effort), " ")
}

func scheduleRepos(repos []workspace.Repo) string {
	var names []string
	for _, r := range repos {
		names = append(names, r.Name)
	}
	return strings.Join(names, ", ")
}

// The fields of a scheduleForm, in order.
const (
	schedTask = iota
	schedWhen
	schedRepos
	schedAgent
	schedModel
	schedEffort
	schedName
	schedFields
)

// scheduleForm adds a scheduled task, or changes was, and goes back to
// the list it was opened from.
type scheduleForm struct {
	list       *schedulesDialog
	was        schedule.Schedule
	field      int
	task       textarea.Model
	when, name textinput.Model
	// repos are the repositories picked; find narrows those listed to
	// pick from, repoOn the path of the one of them the cursor is on: more
	// may be found, and listed before it, at any time (see cursorRepo).
	repos  []workspace.Repo
	find   textinput.Model
	repoOn string
	// findUsed is that what is typed has been picked from, or taken away
	// by: it is no name still to be picked.
	findUsed bool
	// kinds are the agents to pick from, "" first for the one a new tab
	// has; kind is the one picked, and with what each is started with, for
	// going past an agent not to lose what was picked for it.
	kinds []string
	kind  int
	with  map[string]agentWith
	// model narrows the models listed: the first it finds is the one
	// picked (picked), unless one of them was picked by hand since.
	model     textinput.Model
	modelUsed bool
	err       string
	// job names the saving asked of core, until it answers.
	job string
}

// agentWith is what an agent is started with, "" for its own; typed and
// used are scheduleForm's model and modelUsed while another agent is picked.
type agentWith struct {
	model, effort, typed string
	used                 bool
}

func (m *Model) openScheduleForm(list *schedulesDialog, s schedule.Schedule) tea.Cmd {
	c := &list.mc.Core
	f := &scheduleForm{list: list, was: s, repos: slices.Clone(s.Repos), kinds: []string{""}}
	f.task = newTextArea("what the agent is to do, such as: update the dependencies and open a pull request", min(max(m.width-16, 30), 90))
	f.task.SetValue(s.Task)
	input := func(prompt, placeholder, value string) textinput.Model {
		in := newInput()
		// No limit: a long value kept would lose its end, and the task
		// some of its times.
		in.Prompt, in.Placeholder, in.CharLimit = prompt, placeholder, 0
		in.SetValue(value)
		return in
	}
	f.when = input("when:   ", "wed 10:00", s.When)
	f.find = input("", "type to find one", "")
	f.model = input("", "type to narrow, or a model of your own", "")
	f.name = input("name:   ", "optional: else the start of the task", s.Name)
	if t := m.Cur(); s.ID == "" && t != nil && m.machineOf(t) == list.mc {
		for _, w := range t.Worktrees {
			f.pick(workspace.Repo{Name: core.BaseName(w.Repo), Path: w.Repo})
		}
	}
	for _, k := range c.Available() {
		f.kinds = append(f.kinds, string(k))
	}
	if s.Agent != "" && !slices.Contains(f.kinds, s.Agent) {
		f.kinds = append(f.kinds, s.Agent)
	}
	f.kind = max(slices.Index(f.kinds, s.Agent), 0)
	f.with = map[string]agentWith{s.Agent: {model: s.Model, effort: s.Effort}}
	m.dialog = f
	// The repositories as they are now, to pick from.
	return tea.Batch(f.focus(m, schedTask), m.doOn(list.mc, core.ScanRepos{}))
}

func (f *scheduleForm) machine() *fleet.Machine { return f.list.mc }

// agent is the agent picked, "" for the one a new tab has.
func (f *scheduleForm) agent() agents.Kind { return agents.Kind(f.kinds[f.kind]) }

// focus gives field i the keys.
func (f *scheduleForm) focus(m *Model, i int) tea.Cmd {
	if f.field == schedModel {
		f.keepTyped()
	}
	f.field = (i + schedFields) % schedFields
	f.task.Blur()
	for _, in := range []*textinput.Model{&f.when, &f.find, &f.model, &f.name} {
		in.Blur()
	}
	switch f.field {
	case schedTask:
		return f.task.Focus()
	case schedWhen:
		return f.when.Focus()
	case schedRepos:
		return f.find.Focus()
	case schedModel, schedEffort:
		if f.agent() == "" {
			return nil
		}
		ask := m.doOn(f.list.mc, core.AskModels{Kind: f.agent()})
		ask = tea.Batch(ask, m.doOn(f.list.mc, core.AskEfforts{Kind: f.agent()}))
		if f.field == schedModel {
			return tea.Batch(f.model.Focus(), ask)
		}
		return ask
	case schedName:
		return f.name.Focus()
	}
	return nil
}

func (f *scheduleForm) key(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	switch k {
	case "esc", "ctrl+c":
		m.dialog = f.list
		return nil
	case "tab":
		return f.focus(m, f.field+1)
	case "shift+tab":
		return f.focus(m, f.field-1)
	case "enter":
		if f.field == schedRepos && f.finding() {
			f.pickFound(true)
			return nil
		}
		return f.save(m)
	}
	switch f.field {
	case schedRepos:
		return f.reposKey(m, msg)
	case schedModel:
		if f.agent() != "" {
			return f.modelKey(m, msg)
		}
	}
	if f.field != schedTask {
		switch k {
		case "down":
			return f.focus(m, f.field+1)
		case "up":
			return f.focus(m, f.field-1)
		}
	}
	var cmd tea.Cmd
	switch f.field {
	case schedTask:
		f.task, cmd = f.task.Update(m.typed(msg))
	case schedWhen:
		f.when, cmd = f.when.Update(m.typed(msg))
	case schedName:
		f.name, cmd = f.name.Update(m.typed(msg))
	case schedAgent:
		if by := arrow(k); by != 0 {
			f.keepTyped()
			w := f.with[string(f.agent())]
			w.typed, w.used = f.model.Value(), f.modelUsed
			f.with[string(f.agent())] = w
			f.kind = (f.kind + len(f.kinds) + by) % len(f.kinds)
			w = f.with[string(f.agent())]
			f.model.SetValue(w.typed)
			f.modelUsed = w.used
		}
	case schedEffort:
		if es := f.efforts(); arrow(k) != 0 && len(es) > 1 {
			w := f.with[string(f.agent())]
			w.effort = es[(max(slices.Index(es, f.effort()), 0)+len(es)+arrow(k))%len(es)]
			f.with[string(f.agent())] = w
		}
	}
	return cmd
}

// arrow is which way k goes in a field of a few choices, 0 for neither.
func arrow(k string) int {
	switch k {
	case "right", "space":
		return 1
	case "left":
		return -1
	}
	return 0
}

// reposKey is a key while the repositories are picked: what is typed
// narrows the list, space picks from it, and backspace, with nothing typed,
// takes the last one picked away; ctrl+u takes them all.
func (f *scheduleForm) reposKey(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	found := f.found()
	at, _ := f.cursorRepo(found)
	typed := f.find.Value()
	switch msg.String() {
	case "up":
		if at > 0 {
			f.repoOn = found[at-1].Path
		}
		return nil
	case "down":
		if at+1 < len(found) {
			f.repoOn = found[at+1].Path
		}
		return nil
	case "space", ",":
		if len(found) > 0 {
			f.toggle(found[at])
			f.repoOn, f.findUsed = found[at].Path, true
		}
		return nil
	case "backspace":
		if typed == "" {
			f.repos = f.repos[:max(len(f.repos)-1, 0)]
			return nil
		}
	case "ctrl+u":
		if typed == "" {
			f.repos = nil
			return nil
		}
	}
	var cmd tea.Cmd
	f.find, cmd = f.find.Update(m.typed(msg))
	if f.find.Value() != typed {
		f.repoOn, f.findUsed = "", false
		// The one it is on now is the one meant, whichever are found later.
		if found := f.found(); len(found) > 0 {
			at, _ := f.cursorRepo(found)
			f.repoOn = found[at].Path
		}
	}
	return cmd
}

// finding is whether a repository's name is typed that is still to be
// picked.
func (f *scheduleForm) finding() bool {
	return strings.TrimSpace(f.find.Value()) != "" && !f.findUsed
}

// cursorRepo is the row of found the cursor is on: the repository it was
// put on, or, put on none, the only one named as what is typed. Not sure
// when it is neither, but the first: one it was put on may be gone, and
// another of its name is not it.
func (f *scheduleForm) cursorRepo(found []workspace.Repo) (at int, sure bool) {
	if i := slices.IndexFunc(found, func(r workspace.Repo) bool { return r.Path == f.repoOn }); i >= 0 {
		return i, true
	}
	if f.repoOn != "" {
		return 0, false
	}
	name, named := strings.TrimSpace(f.find.Value()), 0
	for i, r := range found {
		if r.Name == name {
			at = i
			named++
		}
	}
	if named == 1 {
		return at, true
	}
	return 0, false
}

// pickFound picks the repository the cursor is on of those found by what
// is typed, and clears that for the next; false when there is none. Unless
// the list is seen, that is not one the user has not chosen.
func (f *scheduleForm) pickFound(seen bool) bool {
	found, name := f.found(), strings.TrimSpace(f.find.Value())
	if len(found) == 0 {
		f.err = "there is no repository " + name
		return false
	}
	at, sure := f.cursorRepo(found)
	if !sure && !seen {
		f.err = "pick the repository meant by " + name
		return false
	}
	f.err = ""
	f.pick(found[at])
	f.find.SetValue("")
	f.repoOn = ""
	return true
}

func (f *scheduleForm) picks(r workspace.Repo) int {
	return slices.IndexFunc(f.repos, func(o workspace.Repo) bool { return filepath.Clean(o.Path) == filepath.Clean(r.Path) })
}

func (f *scheduleForm) pick(r workspace.Repo) {
	if f.picks(r) < 0 {
		f.repos = append(f.repos, r)
	}
}

func (f *scheduleForm) toggle(r workspace.Repo) {
	if i := f.picks(r); i >= 0 {
		f.repos = slices.Delete(f.repos, i, i+1)
		return
	}
	f.repos = append(f.repos, r)
}

// found are the repositories there are whose names have what is typed, by
// name: those of the task and of the tabs too, which the look at the
// folder may not have, or not have yet.
func (f *scheduleForm) found() []workspace.Repo {
	c := &f.list.mc.Core
	all := slices.Concat(f.was.Repos, f.repos, c.Scan.Repos)
	for _, t := range c.Tabs {
		for _, w := range t.Worktrees {
			all = append(all, workspace.Repo{Name: core.BaseName(w.Repo), Path: w.Repo})
		}
	}
	typed := strings.ToLower(strings.TrimSpace(f.find.Value()))
	seen := map[string]bool{}
	var out []workspace.Repo
	for _, r := range all {
		if p := filepath.Clean(r.Path); !seen[p] && strings.Contains(strings.ToLower(r.Name), typed) {
			seen[p] = true
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b workspace.Repo) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.Path, b.Path))
	})
	return out
}

// models are the models to pick from, the agent's own first. The one picked
// is among them though the agent does not list it, but not while one is
// typed, which it need not match.
func (f *scheduleForm) models() []core.PickChoice {
	picked := f.with[string(f.agent())].model
	if f.typingModel() {
		picked = ""
	}
	return modelChoices(&f.list.mc.Core, f.agent(), f.model.Value(), picked, "")
}

// typingModel is whether what is typed says which model is picked.
func (f *scheduleForm) typingModel() bool {
	return f.agent() != "" && strings.TrimSpace(f.model.Value()) != "" && !f.modelUsed
}

// picked is the model picked, "" for the agent's own: the first that what
// is typed finds among those listed now, which may have come since it was
// typed, or the one picked by hand. Not ok when it finds none.
func (f *scheduleForm) picked() (model string, ok bool) {
	if !f.typingModel() {
		return f.with[string(f.agent())].model, true
	}
	if cs := f.models(); len(cs) > 1 {
		return cs[1].Model, true
	}
	return "", false
}

// setModel picks model by hand.
func (f *scheduleForm) setModel(model string) {
	w := f.with[string(f.agent())]
	w.model = model
	f.with[string(f.agent())] = w
	f.modelUsed = true
}

// keepTyped picks the model that what is typed finds, if any, and clears
// that. While the agent is still listing its models that is not known, and
// what is typed stays, for picked to go by.
func (f *scheduleForm) keepTyped() {
	if f.list.mc.Core.AgentModels[f.agent()].Asking {
		return
	}
	if model, ok := f.picked(); ok {
		f.setModel(model)
		f.model.SetValue("")
	}
}

// modelKey is a key while the model is picked: the arrows pick another,
// and what is typed the first that matches it, or itself.
func (f *scheduleForm) modelKey(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	cs := f.models()
	model, _ := f.picked()
	at := slices.IndexFunc(cs, func(c core.PickChoice) bool { return c.Model == model })
	switch msg.String() {
	case "up":
		f.setModel(cs[max(at-1, 0)].Model)
		return nil
	case "down":
		f.setModel(cs[min(at+1, len(cs)-1)].Model)
		return nil
	}
	var cmd tea.Cmd
	before := f.model.Value()
	f.model, cmd = f.model.Update(m.typed(msg))
	if f.model.Value() != before {
		f.modelUsed = false
	}
	return cmd
}

// efforts are the reasoning efforts to pick from for the agent and model
// picked, "" first for its own; one picked that cannot be told of is among
// them.
func (f *scheduleForm) efforts() []string {
	k := f.agent()
	model, _ := f.picked()
	if k == "" || agents.EffortNeedsModel(k) && model == "" {
		return []string{""}
	}
	es, known := f.list.mc.Core.EffortsOf(k, model)
	if e := f.with[string(k)].effort; !known && e != "" {
		es = []string{e}
	}
	return append([]string{""}, es...)
}

// effort is the effort picked, "" when the model picked since is known not
// to take it.
func (f *scheduleForm) effort() string {
	e := f.with[string(f.agent())].effort
	if f.agent() != "" && !slices.Contains(f.efforts(), e) {
		return ""
	}
	return e
}

// save has core keep the task: the form stays until core has, or shows why
// it does not.
func (f *scheduleForm) save(m *Model) tea.Cmd {
	if f.job != "" {
		return nil // being saved
	}
	// A name typed and not picked is meant all the same.
	if f.finding() && !f.pickFound(false) {
		return f.focus(m, schedRepos)
	}
	model, ok := f.picked()
	if !ok {
		f.err = string(f.agent()) + " lists no model " + strings.TrimSpace(f.model.Value())
		return f.focus(m, schedModel)
	}
	s := f.was
	s.Task, s.When, s.Name, s.Repos = f.task.Value(), f.when.Value(), f.name.Value(), f.repos
	s.Agent, s.Model, s.Effort = string(f.agent()), model, f.effort()
	f.err, f.job = "", newJob("schedule")
	cmd, sent := m.doCheckedOn(f.list.mc, core.SaveSchedule{Job: f.job, S: s})
	if !sent {
		f.job = "" // its toast says why
	}
	return cmd
}

// onScheduleSaved goes from the form back to the list once core has saved
// what it says, or has it show why core did not.
func (m *Model) onScheduleSaved(ev core.ScheduleSavedMsg) {
	f, ok := m.dialog.(*scheduleForm)
	if !ok || !answers(ev.Job, f.job) {
		return
	}
	f.job = ""
	if f.err = ev.Err; f.err == "" {
		m.dialog = f.list
	}
}

// schedListRows is the most rows the list under a field takes.
const schedListRows = 8

func (f *scheduleForm) view(m *Model, w, h int) string {
	sel := lipgloss.NewStyle().Foreground(lipgloss.Color("110")).Bold(true)
	inner := boxInner(w)
	lines := []string{
		m.onClick(f.task.View(), func(m *Model) tea.Cmd { return f.focus(m, schedTask) }),
		"",
	}
	for _, in := range []*textinput.Model{&f.when, &f.name} {
		// A long one is scrolled to where the cursor is.
		if width := max(inner-12, 10); in.Width() != width {
			in.SetWidth(width)
			in.SetCursor(in.Position())
		}
	}
	// under is where the list of the field with the keys goes, of rows, the
	// cursor on its row at.
	under, at := 0, 0
	var rows []string
	row := func(i int, s, hint string) {
		lines = append(lines, m.onClick(cursorLine(f.field == i, ansi.Truncate(s, inner-2, "…"), sel), func(m *Model) tea.Cmd { return f.focus(m, i) }))
		if f.field == i {
			if hint != "" {
				lines = append(lines, dim(ansi.Truncate("          "+hint, inner, "…")))
			}
			under = len(lines)
		}
	}
	row(schedWhen, f.when.View(), "mon,thu 08:30 · weekdays 09:00 · daily 08:00,16:00 · 2027-01-15 14:00 (once) · several: mon 08:30; fri 14:00")
	repos := "repos:  " + scheduleRepos(f.repos)
	if f.field == schedRepos {
		if len(f.repos) > 0 {
			repos += ", "
		}
		repos += f.find.View()
		rows, at = f.repoRows(m, sel)
	} else if len(f.repos) == 0 {
		repos += dim("none picked")
	}
	row(schedRepos, repos, "space picks one or more · ↑↓ another · type to find")
	row(schedAgent, "agent:  "+f.agentLabel(), "← → another")
	model, found := f.picked()
	effort := f.effort()
	c := &f.list.mc.Core
	own := "its own"
	if !found {
		own = dim("none found")
	} else if model != "" {
		own = model
	} else if o := c.AgentModels[f.agent()].Own; f.agent() != "" && o != "" {
		own += dim(" (" + o + ")")
	}
	hint := "pick an agent first, to choose its model"
	if k := f.agent(); k != "" {
		switch l := c.AgentModels[k]; {
		case l.Asking:
			hint = "asking " + string(k) + " for its models…"
		case len(l.Models) == 0:
			hint = string(k) + " lists no models: type one"
		default:
			hint = "↑↓ another · type to narrow"
		}
		if f.field == schedModel {
			own += "  " + f.model.View()
			rows, at = f.modelRows(m, sel)
		}
	}
	row(schedModel, "model:  "+own, hint)
	if effort == "" {
		effort = "its own"
	}
	row(schedEffort, "effort: "+effort, f.effortHint())
	row(schedName, f.name.View(), "what the list and the branch call the task")
	about := []string{"",
		dim("Each time, in a new tab on a branch of its own from main. It runs while"),
		dim("nerdr does, its window open or closed, by the clock of its machine.")}
	foot := []string{"", m.keys("enter", core.OnOff(f.field == schedRepos && f.finding(), "pick", "save"),
		"", core.NewLineHint, "tab", "next field", "esc", "back")}
	if f.err != "" {
		foot = append(foot, "", warn(f.err))
	}
	// The box's own rows are 4.
	room := h - 4 - wrappedRows(slices.Concat(lines, foot), inner)
	if room-min(len(rows), 3) >= len(about) {
		foot = append(about, foot...)
		room -= len(about)
	}
	if show := max(min(room, schedListRows), 3); len(rows) > show {
		rows = scrollRows(rows, at, show)
	}
	lines = slices.Concat(lines[:under], rows, lines[under:], foot)
	title := "New scheduled task"
	if f.was.ID != "" {
		title = "Change scheduled task"
	}
	return box(m.onTitle(title), lines, w)
}

// agentLabel is the agent picked, and which one that is when it is the one
// a new tab has.
func (f *scheduleForm) agentLabel() string {
	if k := f.agent(); k != "" {
		return string(k)
	}
	label := "the one a new tab has"
	if k, missing := f.list.mc.Core.NewTabAgent(); missing != "" {
		label += dim(" (" + string(missing) + ", not found)")
	} else if k != "" {
		label += dim(" (" + string(k) + ")")
	}
	return label
}

// effortHint says how to pick an effort, or why there is none to pick.
func (f *scheduleForm) effortHint() string {
	k := f.agent()
	switch es := f.efforts(); {
	case k == "":
		return "pick an agent first, to choose its effort"
	case len(es) > 1:
		return "← → another: " + strings.Join(es[1:], ", ")
	case f.list.mc.Core.AgentEfforts[k].Asking:
		return "asking " + string(k) + " what it takes…"
	case k == agents.Cursor:
		return "cursor has it in the model's name"
	case !agents.TakesEffort(k):
		return "nerdr does not know how to give " + string(k) + " one"
	case agents.EffortNeedsModel(k) && !f.hasModel():
		return "pick a model first: " + string(k) + " takes it only along with one"
	}
	return "the model has none to choose from"
}

func (f *scheduleForm) hasModel() bool {
	model, _ := f.picked()
	return model != ""
}

// repoRows are the repositories to pick from, and the one the cursor is on.
func (f *scheduleForm) repoRows(m *Model, sel lipgloss.Style) (rows []string, at int) {
	found := f.found()
	at, _ = f.cursorRepo(found)
	names := map[string]int{}
	for _, r := range found {
		names[r.Name]++
	}
	for i, r := range found {
		label := "[ ] " + r.Name
		if f.picks(r) >= 0 {
			label = "[✓] " + r.Name
		}
		if names[r.Name] > 1 {
			label += dim("  " + r.Path)
		}
		rows = append(rows, f.listRow(m, i == at, label, sel, func() {
			f.repoOn, f.findUsed = r.Path, true
			f.toggle(r)
		}))
	}
	return rows, at
}

// modelRows are the models to pick from, and the one picked.
func (f *scheduleForm) modelRows(m *Model, sel lipgloss.Style) (rows []string, at int) {
	picked, ok := f.picked()
	for i, c := range f.models() {
		on := ok && c.Model == picked
		if on {
			at = i
		}
		rows = append(rows, f.listRow(m, on, c.Label, sel, func() { f.setModel(c.Model) }))
	}
	return rows, at
}

// listRow is a row of the list under a field, which a click does do on.
func (f *scheduleForm) listRow(m *Model, on bool, label string, sel lipgloss.Style, do func()) string {
	line := ansi.Truncate("        "+cursorLine(on, label, sel), boxInner(m.width), "…")
	return m.onClick(line, func(*Model) tea.Cmd {
		do()
		return nil
	})
}
