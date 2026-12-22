package app

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nerdr-dev/nerdr/internal/clean"
	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/fleet"
	"github.com/nerdr-dev/nerdr/internal/plugin"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// The review panel's plugins screen: the user's plugins (see internal/plugin),
// each with what it does and the parameters agents give it, and below
// them the screen of one that has its own (its ui), running for the
// active tab in a terminal of the panel's.
//
// A tab's plugins pane lists the private plugins, each tab having its own
// screen and runs of them. The global ones, of which there is one screen,
// and one run at a time, for all tabs, are in the global tab instead (see
// global.go), the same screen with a pluginsView of its own.
//
// A private plugin's screen runs as long as its tab, a global one's until
// it is stopped, whichever screen is shown, and is drawn only on the plugins screen. While it has the keyboard every key goes to it
// but F1-F5 and the prefix: the prefix and t p goes back to the list, and from the list to
// the screen again.

// pluginsView is the plugins screen's state.
type pluginsView struct {
	cursor int
	// picked is the folder of the plugin picked: the list is read again
	// every few seconds, and a plugin added or taken away before it must
	// not move the pick, nor the keyboard, to another.
	picked string
	// uiFocus is the pluginUIKey of the screen with the keyboard, "" for
	// none: a screen of another tab or plugin is not taken from the user.
	uiFocus string
	// on is the machine whose plugins list is: that of the tab shown. Each
	// machine has plugins of its own.
	on *fleet.Machine
	// global is set for the global tab's: it lists the global plugins,
	// and a tab's the private ones.
	global bool

	at   time.Time
	list []plugin.Plugin
	// allowed is whether the user allowed each of list as it was read,
	// by folder.
	allowed map[string]bool

	// askedAt is when core was last asked to look for the plugins.
	askedAt time.Time
	stale   bool // an allowance changed: core is asked at once
}

// panelPlugins reports whether the review panel shows the plugins.
func (m *Model) panelPlugins() bool { return m.panelShown() && m.review.Plugins() }

// pluginList is the plugins of t's machine, as its core looked for them
// last: the same for every tab of the machine.
func (m *Model) pluginList(t *core.Tab) []plugin.Plugin {
	v := &m.plugins
	mc := m.pluginsMachine(t)
	if mc != v.on {
		v.on, v.at, v.askedAt = mc, time.Time{}, time.Time{}
	}
	// The plugins are core's to read: the list is the one core read
	// last, and core is asked to look again when it is old.
	now := time.Now()
	if v.stale || now.Sub(mc.Core.Plugins.At) >= core.PluginsCheckEvery && now.Sub(v.askedAt) >= core.PluginsCheckEvery {
		v.stale, v.askedAt = false, now
		m.tellOn(mc, core.LookForPlugins{})
	}
	if !mc.Core.Plugins.At.Equal(v.at) {
		v.at, v.list, v.allowed = mc.Core.Plugins.At, ofScope(mc.Core.Plugins.List, v.global), mc.Core.Plugins.Allowed
		v.repick()
	}
	return v.list
}

// ofScope is the global plugins of list, or the private ones.
func ofScope(list []plugin.Plugin, global bool) []plugin.Plugin {
	var out []plugin.Plugin
	for _, p := range list {
		if p.IsGlobal() == global {
			out = append(out, p)
		}
	}
	return out
}

// pluginsOn is the machine whose plugins the plugins pane lists; see pluginList.
func (m *Model) pluginsOn() *fleet.Machine {
	if m.plugins.on != nil {
		return m.plugins.on
	}
	return m.pluginsMachine(m.panelTab())
}

// repick puts the cursor on the plugin picked, in the list read anew. One
// gone leaves the cursor where it was, on another, and the keyboard with
// the list.
func (v *pluginsView) repick() {
	for i, p := range v.list {
		if p.Dir == v.picked {
			v.cursor = i
			return
		}
	}
	v.uiFocus = ""
	v.pick(v.cursor)
}

// pick picks the i-th plugin of the list.
func (v *pluginsView) pick(i int) {
	v.cursor = min(max(i, 0), max(len(v.list)-1, 0))
	v.picked = ""
	if v.cursor < len(v.list) {
		v.picked = v.list[v.cursor].Dir
	}
}

// pickedPlugin is the plugin picked in the plugins pane for t, if there is one.
func (m *Model) pickedPlugin(t *core.Tab) (plugin.Plugin, bool) {
	list := m.pluginList(t)
	if len(list) == 0 {
		return plugin.Plugin{}, false
	}
	return list[min(max(m.plugins.cursor, 0), len(list)-1)], true
}

// pluginUIPane is the plugin screen with the keyboard, if one has it: the
// input router passes keys straight to it.
func (m *Model) pluginUIPane() core.Program {
	if t := m.Cur(); m.viewIn == nil && t != nil && m.focus == core.FocusAgent {
		// A plugins pane with the keyboard: its panel's screen.
		if f := m.focused(t); f.Kind == core.PaneView && m.views[f] != nil {
			var pr core.Program
			m.viewDraw = true // only looking
			m.inView(t, f, func() tea.Cmd { pr = m.pluginUIPane(); return nil })
			m.viewDraw = false
			return pr
		}
	}
	if m.focus != core.FocusReview || !m.panelPlugins() || m.plugins.uiFocus == "" {
		return nil
	}
	t := m.panelTab()
	p, ok := m.pickedPlugin(t)
	if !ok || core.PluginUIKey(t, p) != m.plugins.uiFocus {
		return nil
	}
	if u := m.pluginsMachine(t).Core.PluginUIOf(t, p); u.Running() {
		return m.programOn(m.pluginsMachine(t), core.ProgramRef{Plugin: core.PluginUIKey(t, p)})
	}
	return nil
}

// pluginsKey handles a key while the plugins have the keyboard, and their
// screen does not.
func (m *Model) pluginsKey(msg tea.KeyPressMsg) tea.Cmd {
	if p := m.pluginUIPane(); p != nil {
		// Keys reach here while the router is switching over.
		if b := m.inputBytes(msg); len(b) > 0 {
			p.Input(b)
		}
		return nil
	}
	t := m.panelTab()
	list := m.pluginList(t)
	v := &m.plugins
	if at, ok := listJump(msg.String(), v.cursor, len(list)); ok {
		v.pick(at)
		v.uiFocus = ""
		return nil
	}
	switch msg.String() {
	case "esc", "q":
		v.uiFocus = ""
		m.setFocus(core.FocusAgent)
		return m.resize()
	case "up", "k":
		v.pick(v.cursor - 1)
		v.uiFocus = ""
	case "down", "j":
		v.pick(min(v.cursor+1, len(list)-1))
		v.uiFocus = ""
	case "enter":
		if p, ok := m.pickedPlugin(t); ok {
			return m.openPluginUI(t, p)
		}
	case "x":
		if p, ok := m.pickedPlugin(t); ok {
			return m.doOn(m.pluginsMachine(t), core.StopPluginUI{T: m.fleet.Ref(t), Dir: p.Dir})
		}
	case "s":
		if p, ok := m.pickedPlugin(t); ok {
			return m.doOn(m.pluginsMachine(t), core.StopPickedRun{T: m.fleet.Ref(t), Dir: p.Dir})
		}
	case "a":
		if p, ok := m.pickedPlugin(t); ok {
			return m.allowPlugin(p)
		}
	case "d":
		if p, ok := m.pickedPlugin(t); ok {
			return m.disallowPlugin(p)
		}
	}
	return nil
}

// togglePluginUI is the prefix and t p in the plugins pane: from the list to the picked
// plugin's screen when it runs, and back. It reports whether it did.
func (m *Model) togglePluginUI() bool {
	if m.focus != core.FocusReview || !m.panelPlugins() {
		return false
	}
	t := m.panelTab()
	p, ok := m.pickedPlugin(t)
	if !ok || !m.pluginsMachine(t).Core.PluginUIOf(t, p).Running() {
		return false
	}
	key := core.PluginUIKey(t, p)
	if m.plugins.uiFocus == key {
		m.plugins.uiFocus = ""
	} else {
		m.plugins.uiFocus = key
	}
	return true
}

// openPluginUI gives plugin p's screen in t the keyboard, starting it when
// it does not run, once the user has allowed the plugin.
func (m *Model) openPluginUI(t *core.Tab, p plugin.Plugin) tea.Cmd {
	switch {
	case t == nil && !p.IsGlobal():
		m.toast("open a tab first: a plugin's screen runs in a tab's folder")
		return nil
	case p.Err != "":
		m.toast(clean.Line(p.Name) + " is broken: " + clean.Line(p.Err))
		return nil
	case len(p.UI) == 0:
		m.toast(clean.Line(p.Name) + " has no screen of its own: agents run it")
		return nil
	}
	// What is started, and what the user is asked about, is the plugin as
	// it is now, not as the list read it.
	return m.withPluginFacts(p, func(m *Model, f core.PluginFacts) tea.Cmd {
		q, key := f.P, f.Key
		switch {
		case f.Err != "":
			m.toast(clean.Line(q.Name) + ": " + clean.Line(f.Err))
			return nil
		case q.Err != "" || len(q.UI) == 0:
			m.toast(clean.Line(q.Name) + " changed and has no screen to start now")
			return nil
		}
		if u := m.pluginsMachine(t).Core.PluginUIOf(t, q); u.Running() && u.Key == key {
			m.plugins.uiFocus = core.PluginUIKey(t, q)
			m.setFocus(core.FocusReview)
			return nil
		}
		if f.AllowedKey {
			return m.startPluginUI(t, q, true, key)
		}
		return m.askAllowPlugin(f, func(m *Model) tea.Cmd { return m.openPluginUI(t, p) },
			func(m *Model) tea.Cmd { return m.startPluginUI(t, q, true, key) })
	})
}

// allowPlugin asks the user to allow p as it is now, for agents to run
// and its screen to start (a in the plugins pane).
func (m *Model) allowPlugin(p plugin.Plugin) tea.Cmd {
	return m.withPluginFacts(p, func(m *Model, f core.PluginFacts) tea.Cmd {
		q := f.P
		switch {
		case f.Err != "":
			m.toast(clean.Line(q.Name) + ": " + clean.Line(f.Err))
			return nil
		case q.Err != "":
			m.toast(clean.Line(q.Name) + " is broken: " + clean.Line(q.Err))
			return nil
		case f.AllowedKey:
			m.toast(clean.Line(q.Name) + " is allowed as it is")
			return nil
		}
		return m.askAllowPlugin(f, func(m *Model) tea.Cmd { return m.allowPlugin(p) },
			func(m *Model) tea.Cmd {
				m.toast(clean.Line(q.Name) + " is allowed until something in its folder changes")
				return nil
			})
	})
}

// disallowPlugin takes the user's allowance of p as it is now away.
func (m *Model) disallowPlugin(p plugin.Plugin) tea.Cmd {
	return m.withPluginFacts(p, func(m *Model, f core.PluginFacts) tea.Cmd {
		key := f.Key
		if f.Err != "" {
			key = ""
		}
		if !f.AllowedDir && (key == "" || !f.AllowedKey) {
			m.toast(clean.Line(p.Name) + " is not allowed")
			return nil
		}
		m.dialog = &confirm{
			title: "Stop allowing " + clean.Line(p.Name) + "?",
			lines: []string{
				"Agents will not run it, nor will its screen start, until you allow it again.",
				"This is every version of it in this folder. A screen or a watch already running goes on; stop it in the plugins pane (the prefix and t p).",
				"", keyHint("y") + dim(" stops allowing it · ") + keyHint("n") + dim(" keeps it allowed"),
			},
			yes: m.whileGlobalStill(func(m *Model) tea.Cmd {
				return m.disallowNow(p, key)
			}),
		}
		return nil
	})
}

// disallowNow takes every allowance of p, and of key, away.
func (m *Model) disallowNow(p plugin.Plugin, key string) tea.Cmd {
	done := func(m *Model, err string) tea.Cmd {
		if err != "" {
			m.toast("could not take the allowance away: " + clean.Line(err))
			return nil
		}
		m.pluginsChanged()
		m.toast(clean.Line(p.Name) + " is no longer allowed")
		return nil
	}
	job := m.pluginJob(func(m *Model, ev any) tea.Cmd {
		return done(m, ev.(core.PluginAllowedMsg).Err)
	})
	m.tellOn(m.pluginsOn(), core.DisallowPlugin{Job: job, Dir: p.Dir, Key: key})
	return nil
}

// askAllowPlugin shows the user what is in the plugin's folder, f as it
// is now, and keeps that they allow it, before then. A change to the
// folder while they read it is not allowed by their yes: again asks anew.
func (m *Model) askAllowPlugin(f core.PluginFacts, again, then func(m *Model) tea.Cmd) tea.Cmd {
	p, key := f.P, f.Key
	lines := []string{
		"A plugin runs as you, outside every agent's sandbox: its screen when",
		"you start it, its run whenever an agent asks, with the parameters the",
		"agent gives. An agent may have written it: allow it only if you know",
		"what it does, whatever it is given.", "",
	}
	bold := lipgloss.NewStyle().Bold(true)
	// What is allowed is shown whole, long lines wrapped, and with the
	// characters that would not show drawn as marked escapes, as
	// askRepoSetup shows a setup; and y is taken only once it has all been
	// on the screen.
	hidden := 0
	command := func(argv []string) string {
		s, n := clean.Marked(strings.Join(p.Command(argv), " "), warn)
		hidden += n
		return bold.Render(s)
	}
	var scroll []string
	if len(p.UI) > 0 {
		scroll = append(scroll, "screen:     "+command(p.UI))
	}
	if len(p.Run) > 0 {
		scroll = append(scroll, "agents run: "+command(p.Run))
		var free []string
		for _, q := range p.Params {
			if q.Type == plugin.String || q.Type == plugin.Multi && len(q.Options) == 0 {
				free = append(free, "--"+q.Name)
			}
		}
		if len(free) > 0 {
			lines = append(lines, warn("any text an agent likes: "+strings.Join(free, ", ")+
				". Check the plugin uses it with care: quoted, never run as code."))
		}
	}
	if len(scroll) > 0 {
		scroll = append(scroll, "")
	}
	files, n := renderPreview(f.Preview, p.Dir, core.MaxPreviewLines)
	scroll = append(scroll, files...)
	if hidden += n; hidden > 0 {
		lines = append(lines, warn(fmt.Sprintf("It holds %d character%s that would not show, drawn here as escapes.", hidden, pluralS(hidden))))
	}
	lines = append(lines, dim("in "+clean.Line(core.TildePath(p.Dir, core.HomeDir()))), "")
	m.dialog = &confirm{
		title:  "Allow " + clean.Line(p.Name) + "?",
		lines:  lines,
		scroll: scroll,
		toEnd:  true,
		after:  []string{"", keyHint("y") + dim(" allows it until something in its folder changes · ") + keyHint("n") + dim(" does not")},
		yes: m.whileGlobalStill(func(m *Model) tea.Cmd {
			return m.allowNow(p, key, again, then)
		}),
	}
	return nil
}

// allowNow keeps that the user allowed p as key, then does then; once p
// has changed since they were asked, it asks again.
func (m *Model) allowNow(p plugin.Plugin, key string, again, then func(m *Model) tea.Cmd) tea.Cmd {
	done := func(m *Model, changed bool, err string) tea.Cmd {
		switch {
		case changed:
			m.toast(clean.Line(p.Name) + " changed while you read it: look again")
			return again(m)
		case err != "":
			m.toast("could not keep that it is allowed: " + clean.Line(err))
			return nil
		}
		m.pluginsChanged() // its mark in the list
		return then(m)
	}
	job := m.pluginJob(func(m *Model, ev any) tea.Cmd {
		a := ev.(core.PluginAllowedMsg)
		return done(m, a.Changed, a.Err)
	})
	m.tellOn(m.pluginsOn(), core.AllowPluginKey{Job: job, P: p, Key: key})
	return nil
}

// withPluginFacts does then with p as it is now: read here in core's
// process, asked of core by a copy of its state.
func (m *Model) withPluginFacts(p plugin.Plugin, then func(m *Model, f core.PluginFacts) tea.Cmd) tea.Cmd {
	job := m.pluginJob(func(m *Model, ev any) tea.Cmd {
		return then(m, ev.(core.PluginFactsMsg).Facts)
	})
	m.tellOn(m.pluginsOn(), core.AskPluginFacts{Job: job, P: p})
	return nil
}

// pluginJob keeps then for the answer of a job of the plugins pane's asked of core,
// and names the job.
// Asked from a plugins pane's panel, the answer is handled in it.
func (m *Model) pluginJob(then func(m *Model, ev any) tea.Cmd) string {
	if m.pluginJobs == nil {
		m.pluginJobs = map[string]func(m *Model, ev any) tea.Cmd{}
	}
	if still := m.globalStill(); still != nil {
		// Asked from the global tab: the answer is of its machine, and is
		// for it only while it shows that machine still.
		inner := then
		then = func(m *Model, ev any) tea.Cmd {
			if !still(m) {
				m.toast(globalMovedOn)
				return nil
			}
			return inner(m, ev)
		}
	}
	if p, t := m.viewIn, m.viewTab; p != nil {
		inner := then
		then = func(m *Model, ev any) tea.Cmd {
			return m.inView(t, p, func() tea.Cmd { return inner(m, ev) })
		}
	}
	m.pluginLastJob++
	job := "plugin-" + strconv.Itoa(m.pluginLastJob)
	m.pluginJobs[job] = then
	return job
}

// globalMovedOn is said of an answer, or a yes, for the global tab that
// came once it was left, or showed another machine's plugins.
const globalMovedOn = "the global tab moved on before that was done: do it again there"

// globalStill is, in the global tab, whether it is still as it is now:
// shown, of the same machine. nil anywhere else, a tab's panel being of
// its tab whatever comes.
func (m *Model) globalStill() func(m *Model) bool {
	if !m.global.shown || m.viewIn != nil {
		return nil
	}
	mc := m.globalOn()
	return func(m *Model) bool { return m.global.shown && m.viewIn == nil && m.globalOn() == mc }
}

// whileGlobalStill is yes, of a question asked in the global tab, done
// only while the tab is as it was when it was asked: else on the machine
// shown then, or the active tab's, it would allow or start what the user
// was not asked about.
func (m *Model) whileGlobalStill(yes func(m *Model) tea.Cmd) func(m *Model) tea.Cmd {
	still := m.globalStill()
	if still == nil {
		return yes
	}
	return func(m *Model) tea.Cmd {
		if !still(m) {
			m.toast(globalMovedOn)
			return nil
		}
		return yes(m)
	}
}

// onPluginJob hands core's answer to the job of the plugins pane's it is for.
func (m *Model) onPluginJob(job string, ev any) tea.Cmd {
	then := m.pluginJobs[job]
	delete(m.pluginJobs, job)
	if then == nil {
		return nil
	}
	return then(m, ev)
}

// pluginsChanged has the list looked for again, as an allowance changed.
// Every panel's list: the dialog's and each plugins pane's.
func (m *Model) pluginsChanged() {
	if m.viewIn != nil {
		m.pluginsStale = true // done once out of this pane's panel
		return
	}
	m.pluginsStale = false
	m.plugins.at, m.plugins.stale = time.Time{}, true
	m.eachView(func(*core.Tab, *core.PaneTab) tea.Cmd {
		m.plugins.at, m.plugins.stale = time.Time{}, true
		return nil
	})
}

// renderPreview draws files, of the plugin folder dir: each file's name
// and, for text, its lines, at most n lines in all, each whole. The
// characters in them that would not show are drawn as marked escapes, and
// hidden is how many there are.
func renderPreview(files []core.PreviewFile, dir string, n int) (out []string, hidden int) {
	mark := func(s string) string {
		s, k := clean.Marked(s, warn)
		hidden += k
		return s
	}
	more := 0
	bold := lipgloss.NewStyle().Bold(true)
	for _, f := range files {
		head := bold.Render(mark(f.Rel))
		switch {
		case f.Link != "":
			out = append(out, head+dim(" → "+mark(f.Link)))
			continue
		case f.Why == "special":
			out = append(out, head+dim("  not a regular file"))
			continue
		case f.Why == "large":
			out = append(out, head+dim(fmt.Sprintf("  %d bytes, too large to show: read it in %s",
				f.Size, clean.Line(core.TildePath(dir, core.HomeDir())))))
			continue
		case f.Why == "unreadable":
			out = append(out, head+dim("  could not be read"))
			continue
		case f.Why == "binary":
			out = append(out, head+dim(fmt.Sprintf("  %d bytes, not text", f.Size)))
			continue
		}
		out = append(out, head)
		for _, l := range f.Lines() {
			if len(out) >= n {
				more++
				continue
			}
			// A tab is drawn as the space it is.
			cols := strings.Split(l, "\t")
			for i, c := range cols {
				cols[i] = mark(c)
			}
			out = append(out, "  "+strings.Join(cols, "    "))
		}
	}
	if more > 0 {
		out = append(out, warn(fmt.Sprintf("… and %d more lines: read them in %s before you allow it", more, clean.Line(core.TildePath(dir, core.HomeDir())))))
	}
	return out, hidden
}

// pluginsBody draws the plugins for t, w×h, for the panel's frame.
func (m *Model) pluginsBody(t *core.Tab, w, h int) []string {
	list := m.pluginList(t)
	v := &m.plugins
	textW := max(w-2, 10)
	keys := m.pluginKeys("↑↓", "choose", "enter", "open", "a", "allow", "d", "disallow", "esc", "agent")
	if len(list) == 0 {
		lines := []string{""}
		dir := core.TildePath(plugin.UserDir(m.pluginsMachine(t).Core.ConfigPath()), core.HomeDir())
		text := "No plugins. Put your own in " + dir + "/NAME, each a folder with a " + plugin.File +
			". See https://nerdr.app/configure/plugins/."
		switch {
		case v.global:
			text = "No global plugins. A plugin in " + dir + " with scope = \"global\" in its " + plugin.File +
				" is here, one for all tabs, and in no tab's plugins pane. See https://nerdr.app/configure/plugins/."
		case len(m.pluginsMachine(t).Core.Plugins.List) > 0:
			text = "No private plugins, each tab's own. The global ones, one for all tabs, are in a dialog of their own: " +
				m.pk("v") + ". See https://nerdr.app/configure/plugins/."
		}
		for _, l := range wrapLines(text, textW, 20) {
			lines = append(lines, " "+l)
		}
		return append(fitLines(lines, w, h-1), ansi.Truncate(keys, w, "…"))
	}
	p := list[v.cursor]
	u := m.pluginsMachine(t).Core.PluginUIOf(t, p)
	run := m.pluginsMachine(t).Core.PluginRunOf(t, p)
	// What the run printed, when the plugin shows it: below the rest, or
	// above its screen, a few rows of it.
	output := func(top []string, rows int) []string {
		if run == nil || !p.Shows(plugin.ShowOutput) || rows < 2 {
			return top
		}
		return append(append(top, ""), m.runOutput(run, w, rows-1)...)
	}
	focused := m.focus == core.FocusReview
	inUI := focused && v.uiFocus == core.PluginUIKey(t, p) && u.Running()
	sel := lipgloss.NewStyle().Foreground(accent).Bold(true)

	rows := min(len(list), max(h/3, 3))
	first := 0
	if v.cursor >= rows {
		first = v.cursor - rows + 1
	}
	first = min(max(first, 0), max(len(list)-rows, 0))
	var head []string
	for i, q := range list {
		if i < first || i >= first+rows {
			continue
		}
		name, title := clean.Line(q.Name), clean.Line(q.Title)
		if title != "" {
			name += dim(" · " + title)
		}
		mark := dim("·")
		switch {
		case q.Err != "":
			mark = warn("!")
		case len(q.UI) > 0 && m.pluginsMachine(t).Core.PluginUIOf(t, q).Running():
			mark = lipgloss.NewStyle().Foreground(lipgloss.Color("71")).Render("▣")
		case len(q.UI) > 0:
			mark = "▣"
		}
		cursor := "  "
		if i == v.cursor && focused && !inUI {
			cursor, name = sel.Render("❯ "), sel.Render(clean.Line(q.Name))+core.OnOff(title != "", dim(" · "+title), "")
		} else if i == v.cursor {
			name = lipgloss.NewStyle().Bold(true).Render(clean.Line(q.Name)) + core.OnOff(title != "", dim(" · "+title), "")
		}
		if q.Err == "" && !v.allowed[q.Dir] {
			name += warn("  not allowed")
		}
		if run := m.pluginsMachine(t).Core.PluginRunOf(t, q); run != nil {
			lt, what := m.runState(run)
			name += "  " + lt + " " + dim(what) + flowMark(run)
		}
		head = append(head, m.onClick(ansi.Truncate(cursor+mark+" "+name, w, "…"), func(m *Model) tea.Cmd {
			if m.plugins.cursor != i {
				m.plugins.pick(i)
			}
			m.plugins.uiFocus = ""
			m.setFocus(core.FocusReview)
			return nil
		}))
	}

	var info []string
	pname := clean.Line(p.Name)
	info = append(info, dim("── "+pname+" "+strings.Repeat("─", max(textW-lipgloss.Width(pname)-4, 0))))
	info = append(info, dim(" "+ansi.Truncate(clean.Line(core.TildePath(p.Dir, core.HomeDir())), textW, "…")))
	if p.IsGlobal() && p.Err == "" {
		info = append(info, dim(" global: one screen, and one run at a time, for all tabs, in your home folder"))
	}
	if p.Err != "" {
		for _, l := range wrapRows("broken: "+clean.Text(p.Err), textW, 6) {
			info = append(info, warn(" "+l))
		}
	} else {
		descRows := 1 << 20
		if len(p.UI) > 0 {
			descRows = 4 // the rest is the screen's
		}
		for _, l := range wrapRows(clean.Text(p.Description), textW, descRows) {
			info = append(info, " "+lipgloss.NewStyle().Italic(true).Render(l))
		}
		if !v.allowed[p.Dir] {
			for _, l := range wrapRows("not allowed as it is: no agent runs it, nor does its screen start, until you allow it. a shows what is in it.", textW, 3) {
				info = append(info, warn(" "+l))
			}
		}
		if run != nil {
			info = append(info, "")
			info = append(info, m.runLines(p, run, textW)...)
		}
		if len(p.Run) > 0 {
			info = append(info, "")
			for _, l := range wrapRows("agents: "+ansi.Truncate(clean.Line(p.Usage()), 2<<10, "…"), textW, 3) {
				info = append(info, dim(" "+l))
			}
			for _, q := range p.Params {
				for _, l := range wrapRows("--"+q.Name+"  "+ansi.Truncate(clean.Line(q.About()), 2<<10, "…"), textW-2, 2) {
					info = append(info, dim("   "+l))
				}
			}
		} else {
			info = append(info, dim(" for you only: agents cannot run it"))
		}
	}

	if len(p.UI) == 0 || p.Err != "" {
		lines := append(append(head, ""), info...)
		if run != nil && p.Shows(plugin.ShowOutput) {
			// The output takes the rows left, at least a few: the parameters'
			// lines go first.
			if over := len(lines) + 7 - (h - 1); over > 0 {
				lines = lines[:max(len(lines)-over, len(head))]
			}
			lines = output(lines, h-1-len(lines))
		}
		return append(fitLines(lines, w, h-1), ansi.Truncate(keys, w, "…"))
	}

	// The plugin's own screen takes the rows left.
	top := append(append(head, ""), info...)
	if run != nil && p.Shows(plugin.ShowOutput) {
		top = output(top, min(7, h-len(top)-7))
	}
	room := h - len(top) - 1 // its rule
	if room < 6 {
		top = top[:max(len(top)-(6-room), len(head))]
		room = h - len(top) - 1
	}
	var state string
	switch {
	case inUI:
		state = "has the keyboard · " + m.pk("t p") + " list"
	case u.Running():
		state = "runs · enter or " + m.pk("t p") + " uses it · x stops it"
	case u != nil:
		state = "ended · enter starts it again"
	case !v.allowed[p.Dir]:
		state = "enter shows it, to allow and start it"
	default:
		state = "enter starts it"
	}
	ruleStyle := lipgloss.NewStyle().Foreground(frameColor)
	if inUI {
		ruleStyle = lipgloss.NewStyle().Foreground(accent)
	}
	label := "─ screen: " + state + " "
	rule := m.onClick(ruleStyle.Render(ansi.Truncate(label+strings.Repeat("─", max(w-lipgloss.Width(label), 0)), w, "…")),
		func(m *Model) tea.Cmd {
			m.setFocus(core.FocusReview)
			return m.openPluginUI(t, p)
		})
	out := append(top, rule)
	mc := m.pluginsMachine(t)
	uh := max(room, 3)
	// The panel with the keyboard sizes the screens, of which each
	// machine runs one per plugin and tab: two plugins panes of different
	// sizes would size them in turn at every frame.
	if (focused || mc.Core.PluginUIW == 0) && (w != mc.Core.PluginUIW || uh != mc.Core.PluginUIH) {
		m.doOn(mc, core.PluginUISize{W: w, H: uh})
	}
	if u == nil {
		return fitLines(out, w, h)
	}
	pr := m.programOn(mc, core.ProgramRef{Plugin: core.PluginUIKey(t, p)})
	if pr == nil {
		return fitLines(out, w, h)
	}
	// Sized to this panel, unless one with the keyboard shows it too.
	if pw, ph := pr.Size(); (focused || m.uiKeyFocused != core.PluginUIKey(t, p)) && (pw != w || ph != uh) {
		pr.Resize(w, uh)
	}
	return fitLines(append(out, m.drawPane(pr, 0, inUI)...), w, h)
}

// pluginKeys is the plugins screen's row of keys, each one a button.
func (m *Model) pluginKeys(pairs ...string) string {
	var out string
	for i := 0; i+1 < len(pairs); i += 2 {
		if out != "" {
			out += dim(" · ")
		}
		k, what := pairs[i], pairs[i+1]
		key := map[string]string{"↑↓": "down"}[k]
		if key == "" {
			key = k
		}
		out += m.onClick(keyHint(k)+" "+dim(what), func(m *Model) tea.Cmd { return m.pluginsKey(keyMsg(key)) })
	}
	return " " + out
}

// pluginsTitle is the plugins frame's title.
func (m *Model) pluginsTitle(t *core.Tab) string {
	name := "plugins"
	if m.plugins.global {
		name = "global plugins" + onMachine(m, m.globalOn())
	}
	if p := m.viewIn; p != nil && p.N > 1 {
		name = m.machineOf(m.viewTab).Core.PaneName(m.viewTab, p) // "plugins 2"
	}
	n := len(m.pluginList(t))
	if n == 0 {
		return name
	}
	return fmt.Sprintf("%s (%d)", name, n)
}

// startPluginUI starts plugin p's screen in t, as allowed with key, and gives
// it the keyboard when focus is set.
func (m *Model) startPluginUI(t *core.Tab, p plugin.Plugin, focus bool, key string) tea.Cmd {
	cmd := m.doOn(m.pluginsMachine(t), core.StartPluginUI{T: m.fleet.Ref(t), Dir: p.Dir, Key: key})
	if focus && m.pluginsMachine(t).Core.PluginUIOf(t, p).Running() {
		m.plugins.uiFocus = core.PluginUIKey(t, p)
		m.pluginUIFocus(t)
	}
	return cmd
}

// pluginUIFocus gives the keyboard to the plugin screen just started in t,
// when it is the one to have it and the plugins have the keyboard.
func (m *Model) pluginUIFocus(t *core.Tab) {
	if t == m.panelTab() && m.focus == core.FocusReview && m.panelPlugins() {
		m.setFocus(core.FocusReview)
	}
}

// focusedPluginKey is the key of the plugin screen the panel with the
// keyboard shows, "" when none does: of the panels showing one screen,
// that one sizes it.
func (m *Model) focusedPluginKey() string {
	key := func() string {
		t := m.panelTab()
		if !m.panelPlugins() || t == nil && !m.global.shown {
			return ""
		}
		if p, ok := m.pickedPlugin(t); ok {
			return core.PluginUIKey(t, p)
		}
		return ""
	}
	if m.focus == core.FocusReview {
		return key()
	}
	if t := m.Cur(); t != nil && m.focus == core.FocusAgent {
		if f := m.focused(t); f.Kind == core.PaneView && m.views[f] != nil {
			var k string
			m.viewDraw = true // only looking
			m.inView(t, f, func() tea.Cmd { k = key(); return nil })
			m.viewDraw = false
			return k
		}
	}
	return ""
}

// onMachine is " on NAME" for machine mc when there are several to tell
// apart, and ctrl+o goes to the next; "" with one.
func onMachine(m *Model, mc *fleet.Machine) string {
	if len(m.fleet.Machines()) < 2 || mc == nil {
		return ""
	}
	return " on " + clean.Line(mc.Name) + " · ctrl+o other machine"
}
