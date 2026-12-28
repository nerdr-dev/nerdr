package core

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/hooks"
	"github.com/nerdr-dev/nerdr/internal/spinoff"
	"github.com/nerdr-dev/nerdr/internal/state"
	"github.com/nerdr-dev/nerdr/internal/workspace"
)

// SpinoffRepo is a repository a part can be made in.
type SpinoffRepo struct {
	workspace.Repo
	// Label is what the dialog calls it: its folder in the tab for one of
	// the tab's, else its name.
	Label string
	// Own is set for one of the tab's: the part's commits can be brought
	// into it, and the new worktree shares the repository with the tab's.
	Own bool
	// For a part made on another machine than the tab's, one of the tab's
	// is the repository with its origin there: From is its path on the
	// tab's machine, Origin the origin. Path is "" when the machine has
	// none, and CloneInto is where it would be cloned, or Err why it
	// cannot be.
	From, Origin, CloneInto, Err string
}

// OtherRepos are the repositories nerdr has that are none of have.
func (m *Core) OtherRepos(have []SpinoffRepo) []workspace.Repo {
	var all []workspace.Repo
	if m.Copy {
		// Those of another machine's core are on its disk, not this one's:
		// its last look at them.
		all = slices.Clone(m.Scan.Repos)
	} else {
		all, _ = workspace.ScanAll(m.Root, m.Cfg.WorktreesDir, m.Cfg.RepoDirs)
	}
	var out []workspace.Repo
	for _, r := range all {
		r.Path = filepath.Clean(r.Path)
		if !slices.ContainsFunc(have, func(h SpinoffRepo) bool { return h.Path == r.Path }) {
			out = append(out, r)
		}
	}
	return out
}

// RepoName is what worktree w is called among a tab's: its folder in the
// tab's, which is its repository's name.
func RepoName(w workspace.Worktree) string { return filepath.Base(w.Path) }

// RepoNamed reports whether w is the repository called name: by its
// folder in the tab, or the repository's own.
func RepoNamed(w workspace.Worktree, name string) bool {
	return name == RepoName(w) || name == filepath.Base(w.Repo)
}

// SpinoffRepos is which of wts part pt is for at first: those the agent
// named, else those its commits are in (InRepos, as core found them), else
// all of them. It reads no disk: a client of a core elsewhere calls it,
// where the worktrees are not.
func SpinoffRepos(wts []workspace.Worktree, pt spinoff.Part) []bool {
	on := make([]bool, len(wts))
	some := false
	for _, names := range [][]string{pt.Repos, pt.InRepos} {
		for i, w := range wts {
			on[i] = slices.ContainsFunc(names, func(r string) bool { return RepoNamed(w, strings.TrimSpace(r)) })
			some = some || on[i]
		}
		if some {
			break
		}
	}
	if !some {
		for i := range on {
			on[i] = true
		}
	}
	return on
}

// commitRepos are, for a part that names no repositories, the folders of
// those of wts its commits are in: what SpinoffRepos picks at first. It is
// worked out here, where the worktrees are, as the part comes; the full
// ids nerdr spinoff sent are quick to look up.
func commitRepos(wts []workspace.Worktree, pt spinoff.Part) []string {
	if len(pt.Repos) > 0 || len(pt.Commits) == 0 || len(wts) < 2 {
		return nil
	}
	var out []string
	for _, w := range wts {
		if slices.ContainsFunc(pt.Commits, func(c string) bool {
			_, err := workspace.ResolveCommit(w.Path, c)
			return err == nil
		}) {
			out = append(out, RepoName(w))
		}
	}
	return out
}

// UnknownRepos are those of names that are none of wts.
func UnknownRepos(wts []workspace.Worktree, names []string) []string {
	var out []string
	for _, n := range names {
		n = strings.TrimSpace(n)
		if !slices.ContainsFunc(wts, func(w workspace.Worktree) bool { return RepoNamed(w, n) }) {
			out = append(out, n)
		}
	}
	return out
}

// SpinoffMsg is the result of making the tab for a part.
type SpinoffMsg struct {
	T        *Tab        // the tab that sent the plan
	Kind     agents.Kind // the agent to run in the new tab
	Group    string      // the group of the new tab, if it has several repositories
	Outcome  spinoff.Outcome
	Plan     workspace.Plan
	Wts      []workspace.Worktree
	Warnings []string
	// Err is set when nothing was made, for the user to put right in the
	// dialog: a branch name taken, say.
	Err error
}

// SpinoffStartWait is the longest the report on the parts waits for the
// agents of the tabs made to take their prompts up: one slow to start, or
// asleep, does not keep the agent that sent them waiting for ever.
const SpinoffStartWait = 2 * time.Minute

// SpinoffStart is what has become of the agent of the tab with the given
// id, made for a part, and its prompt, or "" while it is yet to take the
// prompt up.
func (m *Core) SpinoffStart(id string) string {
	i := slices.IndexFunc(m.Tabs, func(x *Tab) bool { return x.ID == id })
	if i < 0 {
		return spinoff.StartClosed
	}
	nt := m.Tabs[i]
	if slices.ContainsFunc(nt.Messages, func(x state.Message) bool { return x.Part != "" }) {
		// Still in its queue: what the agent has begun, or not taken up, is
		// something else.
		if nt.Light == StExited {
			return spinoff.StartExited
		}
		return ""
	}
	switch {
	case nt.Begun && nt.PartPutAt.IsZero():
		return spinoff.StartBegun
	case nt.QueuePaused && nt.Unsent:
		return spinoff.StartUnsent
	case nt.QueuePaused:
		return spinoff.StartStalled
	case nt.Light == StExited:
		return spinoff.StartExited
	}
	return ""
}

// spinoffPromptGrace is how long after the user is through the parts the
// agent that sent them is taken to be at work whatever its light says: it
// was red for the parts until then.
const spinoffPromptGrace = 5 * time.Second

// spinoffAwaits is what the tab made for o waits for its prompt with, nil
// when it has it, or is closed.
func (m *Core) spinoffAwaits(o spinoff.Outcome) *spinoff.Awaited {
	for _, t := range m.Tabs {
		if t.ID == o.Tab && t.SpinoffAwaits != nil && t.SpinoffAwaits.Part.ID == o.Part.ID {
			return t.SpinoffAwaits
		}
	}
	return nil
}

// spinoffWriting reports whether the agent with the id from, t's own when
// "", may be writing a prompt still: it is there, and not at its prompt.
func (m *Core) spinoffWriting(t *Tab, from string) bool {
	a := t
	if from != "" {
		a = m.AgentByID(from)
	}
	return a != nil && a.Light != StExited && a.Light != StAsleep && !a.AtPrompt()
}

// reportWhenBegun tells the agents that sent t's parts what became of
// them, once each made tab's agent has taken its prompt up, or stopped,
// or been waited for long enough. Told sooner, an agent that looked for
// itself found the tabs made last still starting, and took it that their
// prompts were lost.
func (m *Core) ReportWhenBegun(t *Tab, now time.Time) {
	if len(t.SpinoffReport) == 0 {
		return
	}
	for i := range t.SpinoffReport {
		if o := &t.SpinoffReport[i]; o.Since.IsZero() {
			o.Since = now
		}
	}
	// Each agent that sent parts is told once its own are ready, whatever
	// another's are waiting for. What became of a tab is as it is when it
	// is told: a prompt may come, or the tab be closed, until then.
	waits := map[string]bool{}
	outs := slices.Clone(t.SpinoffReport)
	for i := range outs {
		o := &outs[i]
		start, ok := m.spinoffOutcome(t, *o, now)
		if o.Start = start; !ok {
			waits[o.Part.From] = true
		}
		if start == spinoff.StartBegun {
			t.SpinoffReport[i].Start = start // closed after it, it has begun all the same
		}
	}
	var done, left []spinoff.Outcome
	for i, o := range outs {
		if !waits[o.Part.From] {
			done = append(done, o)
		} else {
			left = append(left, t.SpinoffReport[i])
		}
	}
	if len(done) == 0 {
		return
	}
	branch := ""
	if len(t.Worktrees) > 0 {
		branch = t.Worktrees[0].Branch
	}
	t.SpinoffReport = left
	m.ReportSpinoff(t, done, branch)
}

// spinoffOutcome is the Start of o, one of t's parts, as it is now, and
// whether the agent that sent the part can be told it.
func (m *Core) spinoffOutcome(t *Tab, o spinoff.Outcome, now time.Time) (string, bool) {
	// One made on another machine is that core's: this one cannot see it
	// start.
	if o.Tab == "" || o.Start != "" || o.Machine != "" {
		return o.Start, true
	}
	since := now.Sub(o.Since)
	if w := m.spinoffAwaits(o); w != nil {
		// Not told while the agent that sent the part may still be writing
		// its prompt: only once its turn is over without.
		return spinoff.StartWaits, since >= spinoffPromptGrace && !m.spinoffWriting(t, w.Part.From)
	}
	if start := m.SpinoffStart(o.Tab); start != "" {
		return start, true
	}
	return spinoff.StartSlow, since >= SpinoffStartWait
}

// reportSpinoff tells each agent that sent parts of t's what became of
// its own, and of no other's: an agent outside a sandbox is not given
// what one in a sandbox sent. Parts from before nerdr kept the sender go
// to t's own agent.
func (m *Core) ReportSpinoff(t *Tab, done []spinoff.Outcome, branch string) {
	var order []string
	by := map[string][]spinoff.Outcome{}
	for _, o := range done {
		if _, ok := by[o.Part.From]; !ok {
			order = append(order, o.Part.From)
		}
		by[o.Part.From] = append(by[o.Part.From], o)
	}
	for _, from := range order {
		to := t
		if from != "" {
			to = nil
			for _, a := range append([]*Tab{t}, t.ExtraAgents()...) {
				if a.ID == from {
					to = a
				}
			}
		}
		if to == nil {
			continue // the agent is gone
		}
		sandboxed := slices.ContainsFunc(by[from], func(o spinoff.Outcome) bool { return o.Part.Sandboxed })
		m.AddMessageFrom(to, state.ByNerdr, spinoff.Report(by[from], branch), true, sandboxed)
	}
}

// addTabBeside opens a tab for a part split off from another, in the
// group named group if it spans several repositories, and stays where the
// user is: there may be more parts to ask about. task, if any, is its
// agent's first message.
func (m *Core) AddTabBeside(name, dir, group string, wts []workspace.Worktree, kind agents.Kind, task string) (*Tab, Cmd) {
	return m.AddTabWith(name, dir, group, wts, kind, "", task, state.ByUser, false)
}

// addTabWith is addTabBeside, its agent started with model in place of
// the config's, if any, and task by by, marked as from a sandboxed agent when
// sandboxed is set.
func (m *Core) AddTabWith(name, dir, group string, wts []workspace.Worktree, kind agents.Kind, model, task, by string, sandboxed bool) (*Tab, Cmd) {
	return m.addTab(AddTab{ID: NewTabID(), Name: name, Dir: dir, Group: group, Wts: wts, Kind: kind, Model: model, Task: task, By: by, Sandboxed: sandboxed})
}

// newSessionTab is the session's part of a new tab.
func newSessionTab(id, name, dir string, kind agents.Kind, model, group string, wts []workspace.Worktree) state.Tab {
	return state.Tab{ID: id, Name: name, Dir: dir, Agent: kind, Model: model, Worktrees: wts, Group: group}
}

// partPlaces are the repositories part pt, sent from a tab on wts, is for:
// the tab's by path, whether the agent named them or InRepos says so, and
// those it named that are none of the tab's by name; sorted.
func partPlaces(wts []workspace.Worktree, pt spinoff.Part) []string {
	var out []string
	unknown := UnknownRepos(wts, pt.Repos)
	for _, n := range unknown {
		out = append(out, "name:"+n)
	}
	if len(unknown) == 0 || len(unknown) < len(pt.Repos) {
		for i, on := range SpinoffRepos(wts, pt) {
			if on {
				out = append(out, filepath.Clean(wts[i].Path))
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// sentAgain reports whether pt is the part w that waits, sent again: by
// the same agent, the same branch in the same repositories of a tab on
// wts. Both have their From and InRepos.
func sentAgain(wts []workspace.Worktree, w, pt spinoff.Part) bool {
	return w.From == pt.From && w.Branch == pt.Branch && slices.Equal(partPlaces(wts, w), partPlaces(wts, pt))
}

// onSpinoff takes the parts an agent sent. One that waits already, sent
// again, takes the place of the one before.
func (m *Core) OnSpinoff(r hooks.Report) Cmd {
	reply := Answerer(r)
	t := m.AgentByHook(r.Pane)
	if t == nil || t.ReviewOf != nil {
		reply(hooks.Answer{Err: "this agent is not one nerdr takes parts to split off from"})
		return nil
	}
	// An agent beside the tab's own splits off from the same worktree:
	// the parts are the tab's to go through.
	if tooLate(r) {
		// Told nerdr did not answer, the agent has not the parts' ids to
		// send their prompts by: it sends the plan again.
		return nil
	}
	sender, from, confined := t, t.ID, m.Confined(r, t)
	t.Preparing = ""
	t = t.Owner()
	if t.Spinoff == nil {
		t.Spinoff = &spinoff.Pending{}
	}
	// One plan is MaxParts at most; plans sent one after another wait
	// together, kept with the session, and are no more than one either:
	// the user goes through each.
	dropped := 0
	var ids, making, notes []string
	again := false // the part asked about was sent again
	for _, pt := range r.Spinoff {
		pt.From, pt.Sandboxed = from, confined
		pt.InRepos = commitRepos(t.Worktrees, pt)
		at := slices.IndexFunc(t.Spinoff.Next, func(w spinoff.Part) bool { return sentAgain(t.Worktrees, w, pt) })
		switch {
		case at == 0 && t.SpinoffBusy != "", at >= 0 && t.Spinoff.IsMaking(t.Spinoff.Next[at].ID):
			making = append(making, pt.Branch)
			continue
		case at < 0 && len(t.Spinoff.Next) >= spinoff.MaxParts:
			dropped++
			continue
		}
		pt.ID = NewTabID() // what its prompt comes by, if after (OnSpinoffPrompt)
		if at >= 0 {
			// In place of the one that waits: both kept, the tab made for
			// the first would stand in the way of the second's. Its new id
			// keeps an answer to the old one from being taken for it.
			old := t.Spinoff.Next[at].ID
			t.SpinoffFailedLater = slices.DeleteFunc(slices.Clone(t.SpinoffFailedLater), func(f SpinoffFailure) bool { return f.Part == old })
			t.Spinoff.Next[at] = pt
		} else {
			t.Spinoff.Add(pt)
		}
		if at == 0 {
			again = true
			t.SpinoffFailed = nil
		}
		ids = append(ids, pt.ID+"\t"+pt.Branch)
		if names := UnknownRepos(t.Worktrees, pt.Repos); confined && len(names) > 0 {
			// Whether nerdr has them is not for an agent in a sandbox.
			notes = append(notes, fmt.Sprintf("%s: you run in a sandbox, and %q is not in this tab's repositories, so nerdr does not pick it for you. "+
				"The user can, in the dialog: tell them to tick it there", pt.Branch, names))
		}
	}
	// A line with no tab in it is a note for the agent.
	reply(hooks.Answer{Text: strings.Join(append(ids, notes...), "\n")})
	if dropped > 0 {
		m.Toast(fmt.Sprintf("%s: %d part(s) to spin off left out: %d already wait", t.Name, dropped, spinoff.MaxParts))
		m.AddMessage(sender, state.ByNerdr, fmt.Sprintf("nerdr: %d of the parts you sent were left out: %d parts already wait for the user to go through. "+
			"Send them again once the user has been through those.", dropped, spinoff.MaxParts), true)
	}
	if len(making) > 0 {
		m.AddMessage(sender, state.ByNerdr, "nerdr: the tab for "+strings.Join(making, ", ")+" is being made already, from what you sent before: "+
			"what you sent now is left out. You are told what becomes of it.", true)
	}
	m.SaveSession()
	cmd := m.DetectAll(time.Now()) // the light turns red at once
	if again {
		// A dialog open on the old one is filled in anew.
		cmd = Batch(cmd, m.Tell(SpinoffNextMsg{T: m.Ref(t), Left: t.Spinoff.Asking()}))
	}
	if t == m.Front() && m.Client.DialogClosed() {
		return Batch(cmd, m.Tell(SpinoffAskMsg{T: m.Ref(t)}))
	}
	return cmd
}

// addPartPrompt adds prompt, that of the part with the id part, to the
// messages of t, the tab made for it, marked as such (state.Message.Part).
func (m *Core) addPartPrompt(t *Tab, part, prompt string, sandboxed bool) {
	if prompt = strings.TrimSpace(prompt); prompt == "" {
		return
	}
	t.Messages = append(t.Messages, state.Message{Text: prompt, Auto: true, Sandboxed: sandboxed, Part: part, By: state.BySpinoff})
	m.SaveSession()
}

// OnSpinoffPrompt takes the prompt of a part the agent sent without one,
// by the id nerdr gave the part (r.Part). It is kept with the part while
// the user is yet to go through it, or its tab is being made; with its tab
// made already, it is given to the agent there.
func (m *Core) OnSpinoffPrompt(r hooks.Report) Cmd {
	reply := Answerer(r)
	sender := m.AgentByHook(r.Pane)
	if sender == nil {
		reply(hooks.Answer{Err: "this agent is not in a nerdr tab nerdr knows"})
		return nil
	}
	t := sender.Owner()
	if t.Spinoff != nil {
		for i := range t.Spinoff.Next {
			pt := &t.Spinoff.Next[i]
			if pt.ID != r.Part || pt.From != sender.ID {
				continue
			}
			switch {
			case m.Confined(r, sender) && !pt.Sandboxed:
				// The agent was switched, or put in a sandbox, since it
				// sent the part: what it writes now is not to go to an
				// agent outside one.
				reply(hooks.Answer{Err: "you run in a sandbox, and the part " + pt.Branch + " was sent from outside one: " +
					"its prompt is not taken from you. Send the plan again"})
				return nil
			case pt.Prompt != "":
				// Its tab may be being made with it already.
				reply(hooks.Answer{Err: "nerdr already has the prompt for " + pt.Branch + ", and keeps it: " +
					"a prompt is sent once, and not replaced"})
				return nil
			}
			pt.Prompt = r.Text
			m.SaveSession()
			reply(hooks.Answer{Text: "nerdr has the prompt for " + pt.Branch + "."})
			return m.Tell(SpinoffPromptMsg{T: m.Ref(t)})
		}
	}
	for _, nt := range m.Tabs {
		w := nt.SpinoffAwaits
		if w == nil || w.Part.ID != r.Part || w.Part.From != sender.ID {
			continue
		}
		if m.Confined(r, sender) && !w.Part.Sandboxed {
			reply(hooks.Answer{Err: "you run in a sandbox, and the part " + w.Part.Branch + " was sent from outside one: " +
				"its prompt is not taken from you. Ask the user to give it to the agent in the new tab"})
			return nil
		}
		w.Part.Prompt, nt.SpinoffAwaits = r.Text, nil
		m.addPartPrompt(nt, w.Part.ID, spinoff.Prompt(w.Part, w.From, w.Outcome), w.Part.Sandboxed)
		for i := range t.SpinoffReport {
			if o := &t.SpinoffReport[i]; o.Part.ID == w.Part.ID {
				o.Since = time.Now() // its agent has as long from now to start on it
			}
		}
		m.SaveSession()
		reply(hooks.Answer{Text: "nerdr gives the prompt to the agent of the new tab on " + w.Outcome.Branch + "."})
		return m.Tell(PanesMsg{})
	}
	reply(hooks.Answer{Err: "no part of yours with the id " + r.Part + " waits for a prompt: the user skipped it, or closed its tab " +
		"(nerdr tells you what became of it), you sent the part again and it has a new id, or it is not an id nerdr gave you for a part. " +
		"For a part the user wants after all, send the plan again"})
	return nil
}

// spinoffCreate makes part pt's worktrees and tab, in the background.
// elsewhere is set when none of repos is the tab's own, and own says, by
// repository path, which are: the part's commits are brought into those
// alone, though a fork elsewhere may have them too.
func (m *Core) SpinoffCreate(t *Tab, pt spinoff.Part, kind agents.Kind, name string, reuse, elsewhere bool, group string, repos []workspace.Repo, own map[string]bool) Cmd {
	t.SpinoffBusy, t.SpinoffFailed = "making "+name+"…", nil
	wtRoot := m.WtRoot
	allowed := SetupAllowedFile()
	ports, release := m.HoldPorts(workspace.PlanDir(wtRoot, name, repos))
	return func() Event {
		res := SpinoffMsg{T: t, Kind: kind, Group: group,
			Outcome: spinoff.Outcome{Part: pt, Branch: name, Agent: string(kind), Reused: reuse, Elsewhere: elsewhere}}
		var pick func(workspace.Worktree) error
		if reuse {
			pick = func(w workspace.Worktree) error {
				if !own[filepath.Clean(w.Repo)] {
					return nil
				}
				_, err := workspace.Pick(w, pt.Commits)
				return err
			}
		}
		makePart(&res, wtRoot, allowed, ports, repos, pick)
		release(res.Err == nil)
		return res
	}
}

// spinoffGit is held while makePart has git make a part's worktrees.
var spinoffGit sync.Mutex

// makePart makes the branch res.Outcome.Branch and its worktrees in repos
// under wtRoot, for part res.Outcome.Part, and gets them ready with the
// setup allowed in the file allowed; then, with pick set, has it bring the
// part's commits into each worktree. What it made, and why it did not, go
// in res: Err when nothing was made, Outcome.PickFailed when a pick did
// not apply.
func makePart(res *SpinoffMsg, wtRoot, allowed string, ports workspace.Ports, repos []workspace.Repo, pick func(workspace.Worktree) error) {
	name, pt := res.Outcome.Branch, res.Outcome.Part
	if err := workspace.ValidBranch(name); err != nil {
		res.Err = err
		return
	}
	// One at a time: the parts of a plan are made beside each other, and
	// git does not take two fetches into one repository. Their setup, which
	// can take long, is not waited for.
	spinoffGit.Lock()
	unlock := sync.OnceFunc(spinoffGit.Unlock)
	defer unlock()
	plan, err := workspace.MakePlan(wtRoot, name, repos)
	// An unpinned base is one the agent that sent the part could have moved.
	plan.Sandboxed = pt.Sandboxed
	if err == nil {
		for _, it := range plan.Items {
			switch it.Mode {
			case "local":
				err = fmt.Errorf("%s: branch %s already exists; pick another name", it.Repo.Name, name)
			case "remote":
				err = fmt.Errorf("%s: origin already has a branch %s; pick another name", it.Repo.Name, name)
			}
		}
	}
	if err != nil {
		res.Err = err
		return
	}
	res.Warnings, err = plan.Sync()
	if err == nil {
		res.Wts, err = plan.Execute()
	}
	if err != nil {
		res.Err = err
		return
	}
	unlock()
	res.Plan, res.Outcome.Dir = plan, plan.Dir
	// Made ready before the agent's commits are brought in: setup runs
	// the code it finds as the user, and theirs is the agent's to run.
	res.Warnings = append(res.Warnings, workspace.PrepareWith(res.Wts, plan.SetupIn(), allowed, ports, func(string) {})...)
	if pick == nil {
		return
	}
	for _, w := range res.Wts {
		if err := pick(w); err != nil {
			res.Outcome.PickFailed = err.Error()
		}
	}
}

// SpinoffChoice is the repositories a part can be made in, and which of
// them it is to be: what the spinoff dialog offers, and the API goes by.
// Repos are the tab's own first, in the order of its worktrees.
type SpinoffChoice struct {
	Repos []SpinoffRepo
	On    []bool
	// Unknown are those the agent named that nerdr does not have, and
	// Confined those it named, in a sandbox, that are not the tab's: they
	// are among Repos, but not ticked for it, though the user may tick them.
	Unknown, Confined []string
}

// ChooseSpinoff is what part pt, sent from a tab on worktrees wts, is to
// be made in at first: as SpinoffRepos picks among the tab's, and the
// others the agent named, found among those others gives (OtherRepos, of
// the repositories had so far). When it named none of the tab's, none of
// the tab's is ticked, though those it named cannot be: the part is not
// made where nobody asked for it. there, when set, makes each of the tab's
// what it is on the machine the tab is to be made on: one with Err set is
// not ticked.
func ChooseSpinoff(wts []workspace.Worktree, pt spinoff.Part, there func(i int, r *SpinoffRepo),
	others func(have []SpinoffRepo) []workspace.Repo) SpinoffChoice {
	c := SpinoffChoice{On: SpinoffRepos(wts, pt)}
	for i, w := range wts {
		r := SpinoffRepo{Repo: workspace.Repo{Name: filepath.Base(w.Repo), Path: filepath.Clean(w.Repo)},
			Label: RepoName(w), Own: true}
		if there != nil {
			there(i, &r)
			if r.Err != "" {
				c.On[i] = false
			}
		}
		c.Repos = append(c.Repos, r)
	}
	// Those the agent named that the tab does not have are looked for
	// among the rest; an agent in a sandbox gets the tab's alone, as with
	// nerdr tab new, and the others are there for the user to tick.
	names := UnknownRepos(wts, pt.Repos)
	if len(names) == 0 {
		return c
	}
	// Named none of the tab's: not made there, found the others or not.
	if len(names) == len(pt.Repos) {
		clear(c.On)
	}
	all := others(c.Repos)
	for _, n := range names {
		i := slices.IndexFunc(all, func(r workspace.Repo) bool { return r.Name == n })
		switch {
		case i < 0:
			c.Unknown = append(c.Unknown, n)
		case pt.Sandboxed:
			c.Confined = append(c.Confined, n)
			// All of that name, from different folders: which one is
			// meant is the user's to say.
			for _, r := range all {
				if r.Name == n && !slices.ContainsFunc(c.Repos, func(h SpinoffRepo) bool { return h.Path == r.Path }) {
					c.Repos = append(c.Repos, SpinoffRepo{Repo: r, Label: r.Name})
					c.On = append(c.On, false)
				}
			}
		default:
			c.Repos = append(c.Repos, SpinoffRepo{Repo: all[i], Label: all[i].Name})
			c.On = append(c.On, true)
		}
	}
	return c
}

// OwnTicked reports whether one of the tab's own repositories is ticked:
// the part's commits can be brought in only there.
func (c SpinoffChoice) OwnTicked() bool {
	for i, r := range c.Repos {
		if r.Own && c.On[i] {
			return true
		}
	}
	return false
}

// OthersTicked reports whether a repository not the tab's is ticked.
func (c SpinoffChoice) OthersTicked() bool {
	for i, r := range c.Repos {
		if !r.Own && c.On[i] {
			return true
		}
	}
	return false
}

// Why a part cannot be made in the repositories chosen.
var (
	ErrSpinoffNoWorktrees = errors.New("this tab has no worktrees to make the new one beside")
	ErrSpinoffNoRepos     = errors.New("pick at least one repository")
)

// Create is the request that makes part pt of tab t, ref, in the
// repositories ticked, on branch name with agent kind: starting with the
// part's commits unless rewrite is set, when it has them and one of the
// tab's own repositories is ticked. In the tab's own repositories alone,
// the new tab goes in the tab's group; with others, in the one nerdr
// gives it.
func (c SpinoffChoice) Create(t *Tab, ref TabRef, pt spinoff.Part, kind agents.Kind, name string, rewrite bool) (SpinoffCreate, error) {
	q := SpinoffCreate{T: ref, Part: pt, Kind: kind, Name: name, Own: map[string]bool{},
		Reuse: len(pt.Commits) > 0 && !rewrite && c.OwnTicked(), Elsewhere: !c.OwnTicked(), Group: t.Group}
	for i, r := range c.Repos {
		if c.On[i] {
			q.Repos = append(q.Repos, r.Repo)
			q.Own[r.Path] = r.Own
		}
	}
	if c.OthersTicked() {
		q.Group = ""
	}
	switch {
	case len(t.Worktrees) == 0:
		return q, ErrSpinoffNoWorktrees
	case len(q.Repos) == 0:
		return q, ErrSpinoffNoRepos
	}
	return q, nil
}

// SpinoffKind is the agent the dialog picks for part pt of t at first:
// t's own, when it may run it, else the first that may.
func (m *Core) SpinoffKind(t *Tab, pt spinoff.Part) agents.Kind {
	kinds := m.SpinoffKinds(pt)
	switch {
	case slices.Contains(kinds, t.Agent):
		return t.Agent
	case len(kinds) > 0:
		return kinds[0]
	}
	return ""
}

// SpinoffFailure is why the tab for the part asked about was not made the
// last time it was tried, for the user to put right: Part is the part's
// id, and Branch the name it was to have.
type SpinoffFailure struct {
	Part, Branch, Err string
}

// For says whether the failure is of the part with the given id.
func (f *SpinoffFailure) For(part string) bool { return f != nil && f.Part == part }

// spinoffFailed records that the tab for t's part with the id part was
// not made, while it is the one asked about, and tells the client. One
// gone through since, an answer late, is not recorded: its failure would
// be taken for that of the part asked about now.
func (m *Core) spinoffFailed(t *Tab, part, branch, err string) Cmd {
	if t != nil && t.Spinoff.Asks() && t.Spinoff.Next[0].ID == part {
		t.SpinoffFailed = &SpinoffFailure{Part: part, Branch: branch, Err: err}
	}
	return m.Tell(SpinoffFailedMsg{T: m.Ref(t), Part: part, Branch: branch, Err: err})
}

// spinoffFirst is called when another of t's parts than before is first in
// line: what was done about the one before is not about it, and why its
// own tab was not made, if it was tried, is.
func (t *Tab) spinoffFirst() {
	t.SpinoffFailed, t.SpinoffBusy, t.SpinoffHold, t.SpinoffHeldUntil = nil, "", "", time.Time{}
	if !t.Spinoff.Asks() {
		return
	}
	id := t.Spinoff.Next[0].ID
	if i := slices.IndexFunc(t.SpinoffFailedLater, func(f SpinoffFailure) bool { return f.Part == id }); i >= 0 {
		f := t.SpinoffFailedLater[i]
		t.SpinoffFailed = &f
		t.SpinoffFailedLater = slices.Delete(slices.Clone(t.SpinoffFailedLater), i, i+1)
	}
}

// spinoffBehind has t's first part, to have the branch name, be made while
// the user is asked about the next.
func (m *Core) spinoffBehind(t *Tab, name string) Cmd {
	t.Spinoff.Make(name)
	t.spinoffFirst()
	m.SaveSession()
	return m.Tell(SpinoffNextMsg{T: m.Ref(t), Left: t.Spinoff.Asking()})
}

// spinoffBack has t's part with the id part, whose tab could not be made
// behind the dialog, be asked about again: after those still to be, so it
// does not take the place of the one the user is at.
func (m *Core) spinoffBack(t *Tab, part, branch, why string) Cmd {
	pt, ok := t.Spinoff.Made(part)
	if !ok {
		return nil
	}
	t.Spinoff.Add(pt)
	f := SpinoffFailure{Part: part, Branch: branch, Err: why}
	t.SpinoffFailedLater = append(t.SpinoffFailedLater, f)
	if t.Spinoff.Asking() == 1 {
		t.spinoffFirst()
	}
	m.SaveSession()
	// The light first: the tab is red again if nothing was asked about.
	cmd := m.DetectAll(time.Now())
	return Batch(cmd, m.Tell(SpinoffFailedMsg{T: m.Ref(t), Part: part, Branch: branch, Err: why}))
}

// spinoffMaking is how many tabs are being made for parts, each with its
// place under max_tabs.
func (m *Core) spinoffMaking() int {
	n := 0
	for _, t := range m.Tabs {
		if t.Spinoff != nil {
			n += len(t.Spinoff.Making)
		}
		if t.SpinoffMakes {
			n++
		}
	}
	return n
}
