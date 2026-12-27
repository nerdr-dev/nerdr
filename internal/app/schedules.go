package app

import (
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
	schedName
	schedFields
)

// scheduleForm adds a scheduled task, or changes was, and goes back to
// the list it was opened from.
type scheduleForm struct {
	list              *schedulesDialog
	was               schedule.Schedule
	field             int
	task              textarea.Model
	when, repos, name textinput.Model
	// kinds are the agents to pick from, "" first for the one a new tab
	// has; kind is the one picked.
	kinds []string
	kind  int
	err   string
	// job names the saving asked of core, until it answers.
	job string
}

func (m *Model) openScheduleForm(list *schedulesDialog, s schedule.Schedule) tea.Cmd {
	c := &list.mc.Core
	f := &scheduleForm{list: list, was: s, kinds: []string{""}}
	f.task = newTextArea("what the agent is to do, such as: update the dependencies and open a pull request", min(max(m.width-16, 30), 90))
	f.task.SetValue(s.Task)
	input := func(prompt, placeholder, value string) textinput.Model {
		in := newInput()
		in.Prompt, in.Placeholder, in.CharLimit = prompt, placeholder, 1000
		in.SetValue(value)
		return in
	}
	f.when = input("when:  ", "wed 10:00", s.When)
	repos := scheduleRepos(s.Repos)
	if t := m.Cur(); s.ID == "" && t != nil && m.machineOf(t) == list.mc {
		var rs []workspace.Repo
		for _, w := range t.Worktrees {
			rs = append(rs, workspace.Repo{Name: core.BaseName(w.Repo)})
		}
		repos = scheduleRepos(rs)
	}
	f.repos = input("repos: ", "api, web", repos)
	f.name = input("name:  ", "the start of the task", s.Name)
	for _, k := range c.Available() {
		f.kinds = append(f.kinds, string(k))
	}
	if s.Agent != "" && !slices.Contains(f.kinds, s.Agent) {
		f.kinds = append(f.kinds, s.Agent)
	}
	f.kind = max(slices.Index(f.kinds, s.Agent), 0)
	m.dialog = f
	// The repositories as they are now, for the names given.
	return tea.Batch(f.focus(schedTask), m.doOn(list.mc, core.ScanRepos{}))
}

func (f *scheduleForm) machine() *fleet.Machine { return f.list.mc }

// focus gives field i the keys.
func (f *scheduleForm) focus(i int) tea.Cmd {
	f.field = (i + schedFields) % schedFields
	f.task.Blur()
	for _, in := range []*textinput.Model{&f.when, &f.repos, &f.name} {
		in.Blur()
	}
	switch f.field {
	case schedTask:
		return f.task.Focus()
	case schedWhen:
		return f.when.Focus()
	case schedRepos:
		return f.repos.Focus()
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
		return f.focus(f.field + 1)
	case "shift+tab":
		return f.focus(f.field - 1)
	case "enter":
		return f.save(m)
	}
	if f.field != schedTask {
		switch k {
		case "down":
			return f.focus(f.field + 1)
		case "up":
			return f.focus(f.field - 1)
		}
	}
	var cmd tea.Cmd
	switch f.field {
	case schedTask:
		f.task, cmd = f.task.Update(m.typed(msg))
	case schedWhen:
		f.when, cmd = f.when.Update(m.typed(msg))
	case schedRepos:
		f.repos, cmd = f.repos.Update(m.typed(msg))
	case schedName:
		f.name, cmd = f.name.Update(m.typed(msg))
	case schedAgent:
		switch k {
		case "right", "space":
			f.kind = (f.kind + 1) % len(f.kinds)
		case "left":
			f.kind = (f.kind + len(f.kinds) - 1) % len(f.kinds)
		}
	}
	return cmd
}

// save has core keep the task: the form stays until core has, or shows why
// it does not.
func (f *scheduleForm) save(m *Model) tea.Cmd {
	if f.job != "" {
		return nil // being saved
	}
	s := f.was
	s.Task, s.When, s.Name, s.Agent = f.task.Value(), f.when.Value(), f.name.Value(), f.kinds[f.kind]
	if s.Model != "" && s.Agent != f.was.Agent {
		s.Model = "" // the other agent's
	}
	var err string
	if s.Repos, err = f.picked(); err != "" {
		f.err = err
		return f.focus(schedRepos)
	}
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

// picked are the repositories named in the form, or why one is not there.
func (f *scheduleForm) picked() (out []workspace.Repo, err string) {
	known := f.known()
	for _, name := range strings.Split(f.repos.Value(), ",") {
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		i := slices.IndexFunc(known, func(r workspace.Repo) bool { return r.Name == name })
		if i < 0 {
			return nil, "there is no repository " + name
		}
		if !slices.Contains(out, known[i]) {
			out = append(out, known[i])
		}
	}
	return out, ""
}

// known are the repositories there are: those of the task and of the
// tabs too, which the look at the folder may not have, or not have yet.
func (f *scheduleForm) known() []workspace.Repo {
	c := &f.list.mc.Core
	out := slices.Concat(f.was.Repos, c.Scan.Repos)
	for _, t := range c.Tabs {
		for _, w := range t.Worktrees {
			out = append(out, workspace.Repo{Name: core.BaseName(w.Repo), Path: w.Repo})
		}
	}
	return out
}

// offered are the names of the repositories the one being typed can
// become.
func (f *scheduleForm) offered() []string {
	parts := strings.Split(f.repos.Value(), ",")
	last := strings.ToLower(strings.TrimSpace(parts[len(parts)-1]))
	var out []string
	for _, r := range f.known() {
		if strings.Contains(strings.ToLower(r.Name), last) && !slices.Contains(out, r.Name) {
			out = append(out, r.Name)
		}
	}
	slices.Sort(out)
	return out
}

func (f *scheduleForm) view(m *Model, w, h int) string {
	sel := lipgloss.NewStyle().Foreground(lipgloss.Color("110")).Bold(true)
	inner := boxInner(w)
	row := func(i int, s string) string {
		return m.onClick(cursorLine(f.field == i, s, sel), func(*Model) tea.Cmd { return f.focus(i) })
	}
	hint := func(i int, s string) string {
		if f.field != i {
			return ""
		}
		return dim(ansi.Truncate("         "+s, inner, "…"))
	}
	kind := f.kinds[f.kind]
	if kind == "" {
		kind = "the one a new tab has"
		if k, missing := f.list.mc.Core.NewTabAgent(); missing != "" {
			kind += dim(" (" + string(missing) + ", not found)")
		} else if k != "" {
			kind += dim(" (" + string(k) + ")")
		}
	} else if name := agents.Kind(kind); f.was.Model != "" && string(name) == f.was.Agent {
		kind += dim(" " + f.was.Model)
	}
	lines := []string{
		m.onClick(f.task.View(), func(*Model) tea.Cmd { return f.focus(schedTask) }),
		"",
		row(schedWhen, f.when.View()),
		hint(schedWhen, "wed 10:00 · mon,thu 08:30 · weekdays 09:00 · daily 07:00 · 2027-01-15 14:00 (once)"),
		row(schedRepos, f.repos.View()),
		hint(schedRepos, "there are: "+strings.Join(f.offered(), ", ")),
		row(schedAgent, "agent: "+kind),
		hint(schedAgent, "← → another"),
		row(schedName, f.name.View()),
		"",
		dim("Each time, in a new tab on a branch of its own from main. It runs while"),
		dim("nerdr does, its window open or closed, by the clock of its machine."),
		"",
		m.keys("enter", "save", "", core.NewLineHint, "tab", "next field", "esc", "back"),
	}
	if f.err != "" {
		lines = append(lines, "", warn(f.err))
	}
	title := "New scheduled task"
	if f.was.ID != "" {
		title = "Change scheduled task"
	}
	return box(m.onTitle(title), lines, w)
}
