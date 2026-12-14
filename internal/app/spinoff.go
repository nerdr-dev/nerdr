package app

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/fleet"
	"github.com/nerdr-dev/nerdr/internal/spinoff"
	"github.com/nerdr-dev/nerdr/internal/workspace"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// An agent asked to split its work up sends the parts with `nerdr spinoff`
// (see internal/spinoff). They are kept on its tab, whose light is red
// until the user has been through them, and asked about one at a time in
// the spinoff dialog, shown when the user is in that tab. Each part made
// becomes a tab beside it, on a new branch in the same repositories, its
// agent given the part's prompt; when none are left and the agents of the
// tabs made have taken their prompts up, the agent that sent them is told
// what became of each.

// spinoffDialog asks about the next part of t's plan: the branch to make
// for it, whether it starts with the commits that already have its work,
// and the agent to run in it.
type spinoffDialog struct {
	t      *core.Tab
	branch textinput.Model
	// agents are the agents to pick from; agentIdx the one picked, t's own
	// to start with, and kept from one part to the next.
	agents   []agents.Kind
	agentIdx int
	// rewrite is set when the part's commits are to be written anew
	// rather than started from.
	rewrite bool
	// showPrompt is set while the prompt is shown in place of the summary,
	// promptTop its first line.
	showPrompt bool
	promptTop  int
	// waiting is set while the tab is to be made on another machine as
	// soon as the part's prompt comes: the agent sends it after the plan.
	// waitOn is the machine, as the user said with enter, and waitPart
	// the part. On the tab's own machine its core waits instead
	// (core.Tab.SpinoffWait), and stopped is the wait the user gave up,
	// by its WaitID, till core has heard: another, from another client,
	// is not hidden by it.
	waiting  bool
	waitOn   *fleet.Machine
	waitPart string
	stopped  string
	// repos are the repositories the new tab can be made in: the tab's,
	// those of others the agent named, and, while others is set, every
	// one nerdr has. repoOn says which the new tab gets a worktree in;
	// repoAt is the one space turns on or off while onRepos, when ↑↓ go
	// through them rather than the agents below them, and repoNote says
	// what of the agent's choice could not be followed.
	repos    []core.SpinoffRepo
	repoOn   []bool
	repoAt   int
	onRepos  bool
	others   bool
	repoNote string
	err      string
	// limited is why the tab was not made the last time, when the tab
	// limit stood in the way: told the agent should the part be skipped.
	limited string
	// on is the machine to make the tab on, picked with ctrl+t; nil for
	// the tab's own (see target). On another, found is where it has the
	// tab's repositories, by its answer to find, nil while it is asked.
	on    *fleet.Machine
	find  string
	found *core.SpinoffFoundMsg
}

// target is the machine the new tab is to be made on: the one picked,
// while it can be reached, else the tab's own.
func (d *spinoffDialog) target(m *Model) *fleet.Machine {
	if mc := d.on; mc != nil && m.fleet.Named(mc.Name) == mc && !grey(mc) && !mc.Away {
		return mc
	}
	return m.machineOf(d.t)
}

// remote reports whether the new tab is to be made on another machine
// than the tab's.
func (d *spinoffDialog) remote(m *Model) bool { return d.target(m) != m.machineOf(d.t) }

// openSpinoff opens the dialog for t's next part, if it has one.
func (m *Model) openSpinoff(t *core.Tab) tea.Cmd {
	if t.Spinoff == nil || len(t.Spinoff.Next) == 0 {
		return nil
	}
	gone := ""
	if d := m.parkedFor(t); d != nil {
		// Still waiting to make the tab on another machine, as the user
		// left it, while that machine is there: kept as it is, should
		// the user leave the tab again before the prompt comes.
		switch {
		case d.waiting && d.waitPart == t.Spinoff.Next[0].ID && d.target(m) == d.waitOn:
			m.dialog = d
			return d.branch.Focus()
		case d.waiting && d.waitPart == t.Spinoff.Next[0].ID:
			gone = machineLabel(d.waitOn) + " cannot be reached now: pick where to make the tab, and press enter again"
		}
		m.unpark(d)
	}
	d := &spinoffDialog{t: t, err: gone}
	d.branch = newInput()
	d.branch.Prompt = "branch: "
	d.branch.CharLimit = 100
	if !d.reset(m) {
		return m.spinoffNoAgent(t)
	}
	if f := t.SpinoffFailed; f.For(t.Spinoff.Next[0].ID) {
		// Failed while the dialog was closed, the user away at another
		// tab: said in a toast then, and here again, with the name tried.
		if f.Branch != "" {
			d.branch.SetValue(f.Branch)
			d.branch.CursorEnd()
		}
		d.err = f.Err
	}
	if gone != "" {
		d.err = gone
	}
	m.dialog = d
	return d.branch.Focus()
}

// spinoffNoAgent gives up t's first part, sent by an agent in a sandbox,
// with no agent set sandboxed to run it. The next part comes back to the
// dialog, which may give up that one too: one a part.
func (m *Model) spinoffNoAgent(t *core.Tab) tea.Cmd {
	if d, ok := m.dialog.(*spinoffDialog); ok && d.t == t {
		m.dialog = nil
	}
	m.toast(t.Name + ": an agent in a sandbox sent a part to spin off, and no agent is set sandboxed to run it")
	return m.spinoffNext(t, spinoff.Outcome{Part: t.Spinoff.Next[0],
		Err: "no agent is set sandboxed = true to run it in, and you run in a sandbox"})
}

// reset fills the dialog in for the part now first in line: its branch,
// and the agents it may run, the one picked kept where it can be. It
// reports false when an agent in a sandbox sent the part and none set
// sandboxed is there to run it. With no agent at all, the dialog says so
// when the part is to be made.
func (d *spinoffDialog) reset(m *Model) bool {
	pt := d.t.Spinoff.Next[0]
	d.branch.SetValue(pt.Branch)
	d.branch.CursorEnd()
	d.rewrite, d.showPrompt, d.promptTop, d.err, d.waiting, d.stopped = false, false, 0, "", false, ""
	d.limited = ""
	if !d.resetTarget(m) {
		return false
	}
	if w := d.coreWait(); w != nil && !d.remote(m) {
		d.fromWait(w)
	}
	return true
}

// coreWait is the tab the user said to make for the part asked about, on
// the tab's own machine, that its core waits for the prompt to make: nil
// when there is none, or the user stopped it.
func (d *spinoffDialog) coreWait() *core.SpinoffCreate {
	w := d.t.SpinoffWait
	if w == nil || d.t.Spinoff == nil || len(d.t.Spinoff.Next) == 0 || w.Part.ID != d.part().ID || w.WaitID == d.stopped {
		return nil
	}
	return w
}

// isWaiting reports whether the tab is to be made as soon as the part's
// prompt comes.
func (d *spinoffDialog) isWaiting() bool { return d.waiting || d.coreWait() != nil }

// stopWaiting gives up making the tab as soon as the prompt comes, for
// the user to change something first.
func (d *spinoffDialog) stopWaiting(m *Model) (tea.Cmd, bool) {
	d.waiting = false
	m.unpark(d)
	w := d.coreWait()
	if w == nil {
		return nil, true
	}
	id := w.WaitID
	cmd, ok := m.doChecked(core.SpinoffUnwait{T: m.fleet.Ref(d.t), Part: w.Part.ID, WaitID: id})
	if !ok {
		// Core still waits, and makes the tab as the prompt comes.
		d.err = "could not tell nerdr to stop waiting: the tab is still made as soon as the prompt comes"
		return cmd, false
	}
	d.stopped = id
	return cmd, true
}

// parkedFor is the dialog left waiting for t's part's prompt, to make the
// tab on another machine, nil when there is none.
func (m *Model) parkedFor(t *core.Tab) *spinoffDialog {
	d := m.spinoffParked[m.fleet.Ref(t)]
	if d == nil || d.t != t {
		return nil
	}
	return d
}

// park keeps d, waiting, when it closes: one for each tab.
func (m *Model) park(d *spinoffDialog) {
	if m.spinoffParked == nil {
		m.spinoffParked = map[core.TabRef]*spinoffDialog{}
	}
	m.spinoffParked[m.fleet.Ref(d.t)] = d
}

// unpark lets go of d, if it is the one kept for its tab.
func (m *Model) unpark(d *spinoffDialog) {
	ref := m.fleet.Ref(d.t)
	if m.spinoffParked[ref] == d {
		delete(m.spinoffParked, ref)
	}
}

// fromWait fills the dialog in with what the user chose for the tab its
// core waits to make, w: they come back to it as they left it.
func (d *spinoffDialog) fromWait(w *core.SpinoffCreate) {
	d.branch.SetValue(w.Name)
	d.branch.CursorEnd()
	if i := slices.Index(d.agents, w.Kind); i >= 0 {
		d.agentIdx = i
	}
	for i, r := range d.repos {
		d.repoOn[i] = slices.ContainsFunc(w.Repos, func(x workspace.Repo) bool { return x.Path == r.Path })
	}
	for _, x := range w.Repos {
		if !slices.ContainsFunc(d.repos, func(r core.SpinoffRepo) bool { return r.Path == x.Path }) {
			d.repos = append(d.repos, core.SpinoffRepo{Repo: x, Label: x.Name})
			d.repoOn = append(d.repoOn, true)
		}
	}
	d.rewrite = len(d.part().Commits) > 0 && !w.Reuse && d.ownTicked()
	d.repoAt, d.onRepos = max(slices.Index(d.repoOn, true), 0), d.pickRepos()
}

// resetTarget fills in what the dialog offers of the machine the tab is
// to be made on: the agents, the one picked kept where it can be, and the
// repositories. It reports false as reset does: only on the tab's own
// machine, where nothing else is to be had.
func (d *spinoffDialog) resetTarget(m *Model) bool {
	pt := d.t.Spinoff.Next[0]
	tc := &d.target(m).Core
	picked := d.t.Agent
	if d.agentIdx < len(d.agents) {
		picked = d.agents[d.agentIdx]
	}
	d.agents, d.agentIdx = tc.SpinoffKinds(pt), 0
	if len(d.agents) == 0 && pt.Sandboxed && len(tc.Available()) > 0 && !d.remote(m) {
		return false
	}
	if i := slices.Index(d.agents, picked); i >= 0 {
		d.agentIdx = i
	}
	var there func(int, *core.SpinoffRepo)
	if d.remote(m) {
		there = func(i int, r *core.SpinoffRepo) {
			// There, the repository with its origin, as found.
			r.From, r.Origin, r.Path = r.Path, d.t.Worktrees[i].Origin, ""
			switch {
			case d.found == nil:
				r.Err = "being looked for"
			case i < len(d.found.Repos):
				f := d.found.Repos[i]
				r.Path, r.CloneInto, r.Err = f.Path, f.CloneInto, f.Err
			default:
				r.Err = "not found"
			}
		}
	}
	c := core.ChooseSpinoff(d.t.Worktrees, pt, there, tc.OtherRepos)
	d.repos, d.repoOn, d.others, d.repoNote = c.Repos, c.On, false, ""
	switch {
	case len(c.Unknown) > 0:
		d.repoNote = "the agent named " + strings.Join(c.Unknown, ", ") + ", which nerdr does not have"
	case len(c.Confined) > 0:
		d.repoNote = "the agent, in a sandbox, named " + strings.Join(c.Confined, ", ") + ": ctrl+r to tick it yourself"
	}
	d.repoAt, d.onRepos = max(slices.Index(d.repoOn, true), 0), d.pickRepos()
	return true
}

// showOthers puts every repository nerdr has in the list, unticked, or
// takes those not ticked out of it again.
func (d *spinoffDialog) showOthers(m *Model) {
	d.err = ""
	if d.others {
		d.others = false
		for i := len(d.repos) - 1; i >= 0; i-- {
			if !d.repos[i].Own && !d.repoOn[i] {
				d.repos, d.repoOn = slices.Delete(d.repos, i, i+1), slices.Delete(d.repoOn, i, i+1)
			}
		}
		d.repoAt = min(d.repoAt, len(d.repos)-1)
		d.onRepos = d.onRepos && d.pickRepos()
		return
	}
	more := d.target(m).Core.OtherRepos(d.repos)
	if len(more) == 0 {
		d.err = "nerdr has no other repository: repo_dirs says where it looks"
		return
	}
	d.others, d.onRepos, d.repoAt = true, true, len(d.repos)
	for _, r := range more {
		d.repos = append(d.repos, core.SpinoffRepo{Repo: r, Label: r.Name})
		d.repoOn = append(d.repoOn, false)
	}
}

// choice is the repositories the dialog offers, and those ticked.
func (d *spinoffDialog) choice() core.SpinoffChoice {
	return core.SpinoffChoice{Repos: d.repos, On: d.repoOn}
}

// ownTicked reports whether one of the tab's own repositories is ticked:
// the part's commits can be brought in only there.
func (d *spinoffDialog) ownTicked() bool { return d.choice().OwnTicked() }

// othersTicked reports whether a repository not the tab's is ticked.
func (d *spinoffDialog) othersTicked() bool { return d.choice().OthersTicked() }

// whereNote says, for repository r of the tab's on another machine,
// where it is there, in room columns: "" for another. A path too long
// for them is cut in the middle, so the row stays one line: a Mac's
// temporary folders are long.
func (d *spinoffDialog) whereNote(r core.SpinoffRepo, room int) string {
	switch {
	case r.From == "":
		return ""
	case r.Err != "":
		return warn("  " + r.Err)
	case r.CloneInto != "":
		const say = "  cloned from origin into "
		return warn(say + cutMiddle(r.CloneInto, room-len(say)))
	}
	return dim("  " + cutMiddle(r.Path, room-2))
}

// pickRepos reports whether the dialog asks which repositories: when
// there are several to pick from.
func (d *spinoffDialog) pickRepos() bool { return len(d.repos) > 1 }

func (d *spinoffDialog) part() spinoff.Part { return d.t.Spinoff.Next[0] }

func (d *spinoffDialog) key(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	if m.fleet.TabIndex(d.t) < 0 || d.t.Spinoff == nil || len(d.t.Spinoff.Next) == 0 {
		m.dialog = nil
		return nil
	}
	if d.busy(m) != "" {
		if k := msg.String(); k == "esc" || k == "ctrl+c" {
			m.dialog = nil
		}
		return nil // wait for it
	}
	if d.isWaiting() && msg.String() == "enter" {
		// Said already: once more would make it now, or not at all while
		// another part is made elsewhere, rather than wait.
		return nil
	}
	if d.isWaiting() {
		// Any other key is to change what is made, or not make it.
		id := d.part().ID
		stop, ok := d.stopWaiting(m)
		if k := msg.String(); k == "esc" || k == "ctrl+c" || !ok {
			return stop
		}
		// What core told while it was asked may have closed the dialog,
		// or gone on to another part: the key is not for that one.
		if m.dialog != d || m.fleet.TabIndex(d.t) < 0 || d.t.Spinoff == nil || len(d.t.Spinoff.Next) == 0 ||
			d.part().ID != id || d.busy(m) != "" {
			return stop
		}
		return tea.Batch(stop, d.edit(m, msg))
	}
	return d.edit(m, msg)
}

// edit takes key msg in the dialog, not waiting.
func (d *spinoffDialog) edit(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "ctrl+c":
		// Skips every part left, rather than putting them off: put off,
		// they kept the light red with no way back to them but leaving the
		// tab and coming back. Skipping loses nothing: the agent is told,
		// keeps the work, and can send it again.
		return m.spinoffSkip(d.t, true)
	case "tab", "shift+tab":
		if len(d.part().Commits) > 0 {
			d.rewrite = !d.rewrite
		}
		return nil
	case "up":
		// One list: the repositories, then the agents under them.
		switch {
		case d.onRepos:
			d.repoAt = max(d.repoAt-1, 0)
		case d.agentIdx == 0 && d.pickRepos():
			d.onRepos, d.repoAt = true, len(d.repoOn)-1
		default:
			d.agentIdx = max(d.agentIdx-1, 0)
		}
		return nil
	case "down":
		switch {
		case d.onRepos && d.repoAt < len(d.repoOn)-1:
			d.repoAt++
		case d.onRepos:
			d.onRepos = len(d.agents) == 0
		default:
			d.agentIdx = min(d.agentIdx+1, max(len(d.agents)-1, 0))
		}
		return nil
	case "ctrl+o":
		d.showPrompt, d.promptTop = !d.showPrompt, 0
		return nil
	case "ctrl+r":
		d.showOthers(m)
		return nil
	case "ctrl+t":
		return d.nextMachine(m)
	case "pgup":
		d.promptTop = max(d.promptTop-10, 0)
		return nil
	case "pgdown":
		d.promptTop += 10
		return nil
	case "ctrl+x":
		return m.spinoffSkip(d.t, false)
	case "enter":
		return m.spinoffMake(d)
	case "space":
		// No branch name has a space: it is for the repositories.
		if d.onRepos {
			d.tick(d.repoAt)
			return nil
		}
	}
	var cmd tea.Cmd
	d.branch, cmd = d.branch.Update(m.typed(msg))
	return cmd
}

// tick turns repository i on or off, when it can be had.
func (d *spinoffDialog) tick(i int) {
	if r := d.repos[i]; r.Err != "" && !d.repoOn[i] {
		d.err = r.Label + ": " + r.Err
		return
	}
	d.err = ""
	d.repoOn[i] = !d.repoOn[i]
}

// busy is what is being done about the part asked about, "" while
// nothing is.
func (d *spinoffDialog) busy(m *Model) string {
	// The run's own first: it says how far it has come, where the hold it
	// has in core says only that it goes on.
	if r := m.spinoffRun; r != nil && m.fleet.ByRef(r.ref) == d.t {
		return r.busy
	}
	return d.t.SpinoffBusy
}

// spinoffMake makes the branch and worktrees for the part asked about, in
// the background.
func (m *Model) spinoffMake(d *spinoffDialog) tea.Cmd {
	on := ""
	if d.remote(m) {
		on = " there"
	}
	d.limited = ""
	if d.target(m).Core.TabLimitReached() {
		d.limited = "the tab limit (max_tabs) was reached" + on
		d.err = "the tab limit (max_tabs) is reached" + on + ": close a tab" + on + " first, or skip this part"
		return nil
	}
	switch {
	case len(d.agents) == 0 && d.part().Sandboxed && len(d.target(m).Core.Available()) > 0:
		d.err = "an agent in a sandbox sent this part, and no agent" + on + " is set sandboxed = true: pick another machine, or skip it"
		return nil
	case len(d.agents) == 0:
		d.err = "found no agent on PATH" + on
		return nil
	}
	t, pt, kind := d.t, d.part(), d.agents[d.agentIdx]
	if pt.Sandboxed && !d.target(m).Core.SandboxedKind(kind) {
		d.err = "an agent in a sandbox sent this part: pick one set sandboxed"
		return nil
	}
	name := strings.TrimSpace(d.branch.Value())
	q, err := d.choice().Create(t, m.fleet.Ref(t), pt, kind, name, d.rewrite)
	switch {
	case errors.Is(err, core.ErrSpinoffNoRepos):
		d.err = "pick at least one repository: ↑↓ to it, space ticks it"
		return nil
	case err != nil:
		d.err = err.Error()
		return nil
	}
	d.err = ""
	if pt.Prompt == "" && d.remote(m) {
		// The agent writes it still: made as soon as it comes, by this
		// client, which goes through the steps there. Kept when the
		// dialog closes, for the user to go to another tab meanwhile.
		d.waiting, d.waitOn, d.waitPart = true, d.target(m), pt.ID
		m.park(d)
		return nil
	}
	d.waiting = false
	m.unpark(d)
	if pt.Prompt == "" {
		// The agent writes it still: its core makes it as soon as it
		// comes, whichever tab the user is in then.
		d.stopped, q.Wait = "", true
		return m.do(q)
	}
	if d.remote(m) {
		return m.spinoffRemote(d, kind, name, q.Reuse, q.Elsewhere, q.Group)
	}
	return m.do(q)
}

// spinoffPrompted goes on with the dialog for t waiting for the prompt of
// the part it asks about to make the tab on another machine, once it has
// come: the dialog shown, or the one left waiting when it closed. One on
// the tab's own machine its core makes (core.Tab.SpinoffWait).
func (m *Model) spinoffPrompted(t *core.Tab) tea.Cmd {
	d, shown := m.dialog.(*spinoffDialog)
	if shown = shown && d.t == t; !shown {
		d = m.parkedFor(t)
	}
	if d == nil || d.t != t || !d.waiting || t.Spinoff == nil || len(t.Spinoff.Next) == 0 ||
		d.part().ID != d.waitPart || d.part().Prompt == "" {
		return nil
	}
	var cmd tea.Cmd
	switch {
	case m.spinoffRun != nil && d.waitOn != m.machineOf(t):
		// Another part is being made on another machine: this one is
		// made once it is (spinoffParkedNext), still waiting meanwhile.
		return nil
	case d.target(m) != d.waitOn:
		// Gone meanwhile: the tab would be made elsewhere than said, with
		// the repositories found there.
		d.waiting = false
		d.err = machineLabel(d.waitOn) + " cannot be reached now: pick where to make the tab, and press enter again"
	default:
		// Tried once: should it fail, the user says again.
		d.waiting = false
		m.unpark(d)
		cmd = m.spinoffMake(d)
	}
	if !shown {
		// No dialog to say why it was not made.
		m.unpark(d)
		if d.err != "" {
			m.toast("spinoff " + strings.TrimSpace(d.branch.Value()) + ": " + d.err)
		}
	}
	return cmd
}

// spinoffParkedNext makes the next part waiting for another part to be
// made on another machine first, its prompt come, once none is.
func (m *Model) spinoffParkedNext() tea.Cmd {
	var cmds []tea.Cmd
	for _, d := range m.spinoffParked {
		if m.spinoffRun != nil {
			break
		}
		if d.t.Spinoff != nil && len(d.t.Spinoff.Next) > 0 && d.part().Prompt != "" {
			cmds = append(cmds, m.spinoffPrompted(d.t))
		}
	}
	return tea.Batch(cmds...)
}

// spinoffFailed is the tab for t's part with the id part not made: said
// in the dialog when it is open for t and asks about that part, else in a
// toast.
func (m *Model) spinoffFailed(t *core.Tab, part, branch, err string) {
	if d, ok := m.dialog.(*spinoffDialog); ok && d.t == t && t.Spinoff != nil && len(t.Spinoff.Next) > 0 && d.part().ID == part {
		d.err = err
		return
	}
	m.toast("spinoff " + branch + ": " + err)
}

// spinoffSkip leaves the part asked about without a tab, or with all set,
// every part left.
func (m *Model) spinoffSkip(t *core.Tab, all bool) tea.Cmd {
	var cmds []tea.Cmd
	for t.Spinoff != nil && len(t.Spinoff.Next) > 0 {
		left := len(t.Spinoff.Next)
		o := spinoff.Outcome{Part: t.Spinoff.Next[0], Skipped: true}
		if d, ok := m.dialog.(*spinoffDialog); ok && d.t == t && d.limited != "" {
			o.Err, o.Branch = d.limited, strings.TrimSpace(d.branch.Value())
			d.limited = "" // of this part alone
		}
		cmds = append(cmds, m.spinoffNext(t, o))
		// A core that could not be reached left the part where it was:
		// asking again would never end.
		if !all || t.Spinoff == nil || len(t.Spinoff.Next) >= left {
			break
		}
	}
	return tea.Batch(cmds...)
}

// spinoffNext has core record what became of t's first part, and move on.
func (m *Model) spinoffNext(t *core.Tab, o spinoff.Outcome) tea.Cmd {
	return m.do(core.SpinoffNext{T: m.fleet.Ref(t), Outcome: o})
}

// spinoffMoved is t's first part done with, left more to go through: the
// next is asked about, in the dialog when it is shown or when nothing else
// is; with none left, the dialog closes. The last may have been gone
// through since it was told: t is as its core has it now.
func (m *Model) spinoffMoved(t *core.Tab, left int) tea.Cmd {
	if p := m.parkedFor(t); p != nil {
		m.unpark(p) // its part is done with
	}
	d, shown := m.dialog.(*spinoffDialog)
	shown = shown && d.t == t
	if left == 0 || t.Spinoff == nil || len(t.Spinoff.Next) == 0 {
		if shown {
			m.dialog = nil
		}
		return nil
	}
	if shown {
		if !d.reset(m) {
			return m.spinoffNoAgent(t)
		}
		return d.branch.Focus()
	}
	if m.dialog == nil && t == m.Cur() {
		return m.openSpinoff(t)
	}
	return nil
}

func (d *spinoffDialog) view(m *Model, width, height int) string {
	t := d.t
	if t.Spinoff == nil || len(t.Spinoff.Next) == 0 {
		return box("Split off", []string{dim("Nothing left to ask about.")}, width)
	}
	pt := d.part()
	inner := min(max(width-10, 40), 90)
	sel := lipgloss.NewStyle().Foreground(lipgloss.Color("110")).Bold(true)
	i, n := t.Spinoff.Count()
	parentBranch := t.Name
	if len(t.Worktrees) > 0 && t.Worktrees[0].Branch != "" {
		parentBranch = t.Worktrees[0].Branch
	}
	lines := []string{dim(fmt.Sprintf("%s's agent split its work up; part %d of %d:", t.Name, i, n)), ""}
	if d.showPrompt && pt.Prompt == "" {
		lines = append(lines, dim("The agent is still writing the prompt for the new agent."))
	} else if d.showPrompt {
		room := max(height-18, 5)
		rows := wrapLines(pt.Prompt, inner, 1<<20)
		d.promptTop = min(d.promptTop, max(len(rows)-room, 0))
		end := min(d.promptTop+room, len(rows))
		lines = append(lines, dim(fmt.Sprintf("The prompt for the new agent, lines %d–%d of %d:", d.promptTop+1, end, len(rows))))
		lines = append(lines, rows[d.promptTop:end]...)
	} else {
		lines = append(lines, wrapLines(pt.Summary, inner, 8)...)
	}
	lines = append(lines, "", d.branch.View(), "")
	remote, there := d.remote(m), machineLabel(d.target(m))
	if len(m.spinoffMachines()) > 1 || remote {
		label := "Machine: " + there
		if !remote {
			label += dim("  (the tab's own)")
		}
		lines = append(lines, m.onClick(label, func(m *Model) tea.Cmd { return d.nextMachine(m) }), "")
	}
	if remote && d.found == nil {
		lines = append(lines, dim("Asking "+there+" where it has the repositories…"), "")
	}
	if len(pt.Commits) > 0 {
		var short []string
		for _, c := range pt.Commits {
			short = append(short, c[:min(len(c), 7)])
		}
		carried := ""
		if remote {
			carried = dim("  (carried over to " + there + ")")
		}
		code := "Code already written in " + parentBranch + " " + dim("("+strings.Join(short, " ")+")") + ":"
		if !d.ownTicked() {
			lines = append(lines, code, dim("  in this tab's repositories, none of them ticked: the new agent writes it anew"), "")
		} else {
			lines = append(lines, code,
				m.onClick(cursorLine(!d.rewrite, "Start the branch with its "+core.Plural(len(pt.Commits), "commit")+carried, sel), func(m *Model) tea.Cmd {
					d.rewrite = false
					return nil
				}),
				m.onClick(cursorLine(d.rewrite, "Write it anew from the prompt", sel), func(m *Model) tea.Cmd {
					d.rewrite = true
					return nil
				}), "")
		}
	}
	if d.pickRepos() {
		lines = append(lines, "Repositories:")
		var rows []string
		for i, r := range d.repos {
			label := "[ ] " + r.Label
			if d.repoOn[i] {
				label = "[x] " + r.Label
			}
			if !r.Own {
				label += dim("  not in this tab")
			}
			if note := d.whereNote(r, inner-lipgloss.Width(label)); note != "" {
				label += note
			}
			rows = append(rows, m.onClick(cursorLine(d.onRepos && i == d.repoAt, label, sel), func(m *Model) tea.Cmd {
				d.onRepos, d.repoAt = true, i
				d.tick(i)
				return nil
			}))
		}
		if d.others {
			rows = scrollRows(rows, d.repoAt, min(len(rows)+2, max(height-26, 6)))
		}
		lines = append(lines, rows...)
		if d.repoNote != "" {
			lines = append(lines, warn("  "+d.repoNote))
		}
		lines = append(lines, "")
	} else if d.repoNote != "" {
		// With no list, what the agent asked for and did not get is to be
		// seen all the same.
		lines = append(lines, warn("Repository: "+d.repoNote), "")
	} else if remote && d.found != nil && len(d.repos) == 1 {
		// As where it lands there is.
		head := "Repository: " + d.repos[0].Label
		lines = append(lines, head+d.whereNote(d.repos[0], inner-lipgloss.Width(head)), "")
	}
	if len(d.agents) == 0 {
		lines = append(lines, warn("Found no agent on PATH: claude, opencode, copilot, codex, cursor-agent, gemini or agy."), "")
	} else {
		lines = append(lines, "Agent:")
		for i, a := range d.agents {
			lines = append(lines, m.onClick(cursorLine(i == d.agentIdx, string(a), sel), func(m *Model) tea.Cmd {
				d.agentIdx, d.onRepos = i, false
				return nil
			}))
		}
		lines = append(lines, "")
	}
	where := "in the same repositories"
	switch {
	case d.othersTicked() && !d.ownTicked():
		where = "in the repositories ticked, not this tab's"
	case d.pickRepos():
		where = "in the repositories ticked"
	}
	if remote {
		where += " on " + there
	}
	given := "the agent is given a prompt of " + core.Plural(len(pt.Prompt), "character")
	if pt.Prompt == "" {
		given = "the agent that split its work up is still writing the prompt for the new one"
	}
	lines = append(lines, dim(fmt.Sprintf("A new branch from origin's main %s; %s.", where, given)))
	if busy := d.busy(m); busy != "" {
		lines = append(lines, "", warn(busy), dim("esc hides this; the tab opens when it is ready"))
	} else if d.waiting && pt.Prompt != "" {
		lines = append(lines, "", warn("The prompt has come: the tab is made once the part being made on another machine is."),
			dim("any other key stops waiting, to change something first"))
	} else if d.isWaiting() {
		lines = append(lines, "", warn("Waiting for the prompt: the tab is made as soon as it comes, in this tab or not."),
			dim("any other key stops waiting, to change something first"))
	} else {
		pairs := []string{"enter", "make tab"}
		if len(pt.Commits) > 0 && d.ownTicked() {
			pairs = append(pairs, "tab", "code")
		}
		switch {
		case d.pickRepos():
			pairs = append(pairs, "↑↓", "repository or agent", "space", "tick")
		case len(d.agents) > 1:
			pairs = append(pairs, "↑↓", "agent")
		}
		prompt := "show prompt"
		if d.showPrompt {
			prompt = "show summary"
		}
		others := "other repositories"
		if d.others {
			others = "fewer repositories"
		}
		pairs = append(pairs, "ctrl+o", prompt, "ctrl+r", others)
		if len(m.spinoffMachines()) > 1 {
			pairs = append(pairs, "ctrl+t", "machine")
		}
		if n-i > 0 {
			pairs = append(pairs, "ctrl+x", "skip", "esc", "skip all")
		} else {
			pairs = append(pairs, "esc", "skip")
		}
		lines = append(lines, "", m.keys(pairs...))
	}
	if d.err != "" {
		lines = append(lines, "", warn(d.err))
	}
	return box(fmt.Sprintf("New tab %d of %d", i, n), lines, width)
}
