package core

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/git"
	"github.com/nerdr-dev/nerdr/internal/hooks"
	"github.com/nerdr-dev/nerdr/internal/state"
	"github.com/nerdr-dev/nerdr/internal/tester"
)

// A tab's tester is an agent beside the tab's own that takes over its
// testing: it checks how well the work is covered, writes the tests that
// are missing and runs them, while the other agents of the tab — told so
// as it starts, and told again when it stops — leave the tests to it.
//
// It is an agent in a pane of the tab as any other (state.Tab.Tester
// marks it), so it is kept, resumed, moved to another machine and closed
// with the tab as they are. Unlike a reviewer it stays until it is closed:
// each time an agent of the tab ends a turn, nerdr waits a moment for the
// rest to settle (TesterWait), and when none of them is at work and the
// worktree has changed since the tester last looked, and one of the
// others changed it, it tells the tester which files changed. The tester
// sends its findings to the others itself, with nerdr send.

// TesterWait is how long after an agent of a tab with a tester ends a
// turn nerdr waits before it looks at the worktree for the tester: turns
// that end close together, one agent's after another's, make one look.
var TesterWait = 15 * time.Second

// TesterOf is the tester of t's tab, nil when it has none.
func (m *Core) TesterOf(t *Tab) *Tab {
	for _, a := range t.Owner().ExtraAgents() {
		if a.Tester {
			return a
		}
	}
	return nil
}

// TesterKind is the agent that tests t's work when the user names none:
// the config's, or with "other", another kind than t's, as ReviewKind
// picks; one in a sandbox for an agent in one.
func (m *Core) TesterKind(t *Tab) agents.Kind {
	return m.otherKind(t, m.Cfg.Tester.Agent, m.TesterConfined(t.Owner()))
}

// TesterSpec is a tester asked for.
type TesterSpec struct {
	// Kind and Model are the agent and its model, "" for the config's;
	// with ModelSet, a Model of "" is the agent's own, picked as such.
	Kind     agents.Kind
	Model    string
	ModelSet bool
	// Effort is its reasoning effort, "" for its own; an alias's.
	Effort string
	// Focus is what the one asking wants tested most, if anything.
	Focus string
	// By is the agent that asked (nerdr tester), nil for the user; Confined
	// is set when it runs in a sandbox, and Reply answers it.
	By       *Tab
	Confined bool
	Reply    func(hooks.Answer)
	// Deadline is when the agent that asked stops waiting for the answer;
	// zero for none.
	Deadline time.Time
	// Pane is the pane the user picked the tester in, which it takes; nil
	// for one in a new pane.
	Pane *PaneTab
}

// answer tells whoever asked for the tester how it went: the agent that
// asked, or the user.
func (m *Core) testerAnswer(o *Tab, spec TesterSpec, a hooks.Answer) {
	switch {
	case spec.Reply != nil:
		spec.Reply(a)
	case a.Err != "":
		m.Toast(o.Name + ": " + a.Err)
	}
}

// testerRefusal is why no tester can start in o's tab as spec asks, or "";
// spec's kind and model are filled in from the config when it names none.
func (m *Core) testerRefusal(o *Tab, spec *TesterSpec) string {
	if ts := m.TesterOf(o); ts != nil {
		return fmt.Sprintf("agent %d (%s) is the tab's tester already", ts.Num, ts.Agent)
	}
	if n := len(o.ExtraAgents()); n >= MaxAgents {
		return fmt.Sprintf("the tab has %d agents beside its first, the most it can have: close one first", n)
	}
	if o.ReposBusy {
		return "the tab's repositories are being changed; try again in a moment"
	}
	if spec.Kind == "" {
		by := m.TesterPick(o)
		m.noteBadConfigAgent(o, "tester", m.Cfg.Tester.Agent, by.Kind)
		spec.Kind, spec.Effort = by.Kind, by.Effort
		if spec.Model == "" && !spec.ModelSet {
			spec.Model = by.Model
		}
	}
	confined := spec.Confined || m.TesterConfined(o)
	k := spec.Kind
	if avail := m.Available(); !slices.Contains(avail, k) {
		return fmt.Sprintf("there is no agent %q here; those there are: %s", k, m.AgentNames())
	}
	// The tester reads the worktree the tab's agents write, and what they
	// send it: a sandboxed agent's work is tested in a sandbox too.
	if confined && !m.SandboxedKind(k) {
		return m.StartRefusal(k)
	}
	if spec.Model != "" && !agents.TakesModel(k) {
		return fmt.Sprintf("nerdr cannot start %s with a model of its choosing: leave the model out, and it tests with its own", k)
	}
	if spec.Model == "" && !spec.ModelSet {
		spec.Model = m.Cfg.Tester.Models[k]
	}
	if !agents.TakesModel(k) {
		spec.Model = ""
	}
	if !agents.TakesEffort(k) {
		spec.Effort = ""
	}
	return ""
}

// AskTester starts a tester in t's tab, as spec asks: once the worktree
// has been looked at, in the background, for the branch the work left and
// for where the tester starts from.
func (m *Core) AskTester(t *Tab, spec TesterSpec) Cmd {
	o := t.Owner()
	if why := m.testerRefusal(o, &spec); why != "" {
		m.testerAnswer(o, spec, hooks.Answer{Err: why})
		return nil
	}
	paths := tabPaths(o)
	return func() Event {
		ev := testerLook{O: o, Spec: spec}
		if len(paths) == 1 {
			ev.Base = git.DetectBase(paths[0])
		}
		ev.Tree, _ = lookTrees(paths)
		return ev
	}
}

// testerLook is the worktree of the tab O, looked at for the tester spec
// asks for: the branch its work left, and its tree.
type testerLook struct {
	O          *Tab
	Spec       TesterSpec
	Base, Tree string
}

// onTesterLook starts the tester asked for, now that the worktree has
// been looked at.
func (m *Core) onTesterLook(ev testerLook) Cmd {
	o, spec := ev.O, ev.Spec
	if !m.Live(o) {
		m.testerAnswer(o, spec, hooks.Answer{Err: "the tab is gone"})
		return nil
	}
	if why := m.testerRefusal(o, &spec); why != "" {
		m.testerAnswer(o, spec, hooks.Answer{Err: why})
		return nil
	}
	k := spec.Kind
	num := o.NextNum()
	var coders []string
	for _, a := range append([]*Tab{o}, o.ExtraAgents()...) {
		coders = append(coders, strconv.Itoa(a.Num)+":"+string(a.Agent))
	}
	task := tester.Task(strconv.Itoa(num)+":"+string(k), strings.Join(coders, ", "), o.Goal, ev.Base, spec.Focus)
	a, cmd := m.NewAgentWith(o, k, spec.Model, spec.Effort, task, state.ByNerdr, spec.By != nil, spec.Confined || m.TesterConfined(o), nil)
	if a == nil {
		m.testerAnswer(o, spec, hooks.Answer{Err: "the tab is gone"})
		return nil
	}
	if a.Pane == nil && a.Light == StExited {
		// It could not start at once: NewAgentWith has said why. Its pane
		// goes; the one it was picked in stays, to pick another.
		if spec.Reply != nil {
			spec.Reply(hooks.Answer{Err: fmt.Sprintf("the tester, %s, could not start: %s", a.Agent, a.Err)})
		}
		m.DropPane(o, a.PaneOf())
		m.SaveSession()
		m.Tell(LayoutMsg{})
		return cmd
	}
	a.Tester, a.TesterTree = true, ev.Tree
	a.TesterAsker, a.TesterReply, a.TesterDeadline = spec.By, spec.Reply, spec.Deadline
	m.intoPickPane(o, a, spec.Pane)
	o.TesterSeenGen = o.TesterCoderGen
	m.SaveSession()
	m.Tell(PanesMsg{})
	if a.Pane != nil {
		m.TesterSpawned(a) // started at once; otherwise when SpawnPrepared has
	}
	return cmd
}

// TesterSpawned goes on from an attempt to start tester t's program, at
// SpawnPrepared's end, or when it could not get that far: started, the
// other agents of the tab are told it runs, unless they believe so
// already, and whoever asked for it that it started; not, why, and that
// it is not there.
func (m *Core) TesterSpawned(t *Tab) {
	if !t.Tester {
		return
	}
	o := t.Owner()
	reply, asker := t.TesterReply, t.TesterAsker
	t.TesterReply, t.TesterAsker = nil, nil
	if !t.TesterDeadline.IsZero() && !time.Now().Before(t.TesterDeadline) {
		// It has stopped waiting for the answer: told as the others are.
		reply, asker = nil, nil
	}
	t.TesterDeadline = time.Time{}
	if t.Pane == nil || t.Light == StExited {
		if reply != nil {
			reply(hooks.Answer{Err: fmt.Sprintf("the tester, agent %d (%s), could not start: %s", t.Num, t.Agent, t.Err)})
		}
		m.TesterGone(o, t, "could not start", nil)
		return
	}
	if !o.TesterTold {
		m.tellCoders(o, t, true, "", asker)
		o.TesterTold = true
		m.Toast(o.Name + ": " + m.AgentLabel(o, t) + " is the tab's tester · the other agents leave the tests to it")
	}
	if reply != nil {
		with := string(t.Agent)
		if t.Model != "" {
			with += ", model " + t.Model
		}
		if t.Effort != "" {
			with += ", effort " + t.Effort
		}
		reply(hooks.Answer{Text: tester.Started(t.Num, with)})
	}
	m.SaveSession()
}

// intoPickPane puts tester a in pick, the pane it was picked in, in place
// of the new one it was started in, when pick is still there.
func (m *Core) intoPickPane(o, a *Tab, pick *PaneTab) {
	ps := o.Panes()
	i := slices.Index(ps, pick)
	np := a.PaneOf()
	if pick == nil || i < 0 || np == nil {
		return
	}
	ps = slices.DeleteFunc(ps, func(q *PaneTab) bool { return q == np })
	ps[slices.Index(ps, pick)] = np
	o.PaneList = ps
	m.Tell(PaneClosedMsg{T: m.Ref(o), P: m.PaneRef(pick)})
	m.Tell(LayoutMsg{})
}

// tellCoders tells the agents of o's tab but tester ts, and skip, that ts
// has started (start) or has stopped, how. The opposite note for the same
// tester, still waiting to be typed in to one, is taken back instead: it
// has not heard of the tester, or still believes it there, and that holds.
func (m *Core) tellCoders(o, ts *Tab, start bool, how string, skip *Tab) {
	text := tester.CoderStop(ts.Num, string(ts.Agent), how)
	if start {
		text = tester.CoderStart(ts.Num, string(ts.Agent))
	}
	for _, c := range append([]*Tab{o}, o.ExtraAgents()...) {
		if c == ts || c.Tester {
			continue
		}
		var taken bool
		c.Messages, taken = takeOpposite(c.Messages, ts.Num, string(ts.Agent), start)
		// The agent that asked is answered instead: what it has waiting of
		// the other kind is taken back all the same.
		if !taken && c != skip {
			m.AddMessage(c, state.ByNerdr, text, true)
		}
	}
	m.SaveSession()
	m.Tell(PanesMsg{})
}

// takeOpposite takes out of msgs a note waiting to be typed in that says
// the opposite of start of tester num of kind, and reports whether there
// was one.
func takeOpposite(msgs []state.Message, num int, kind string, start bool) ([]state.Message, bool) {
	n := len(msgs)
	msgs = slices.DeleteFunc(msgs, func(msg state.Message) bool {
		nm, k, wasStart, ok := tester.NoteOf(msg.Text)
		return msg.Auto && ok && nm == num && k == kind && wasStart != start
	})
	return msgs, len(msgs) != n
}

// TesterLeftBehind is msgs, the messages of a tab moving to another
// machine without its tester ts, made right: its agent is told the tester
// stopped, if it was told it runs, and none of it if it was not yet.
func TesterLeftBehind(o, ts *Tab, msgs []state.Message) []state.Message {
	if ts == nil || !o.TesterTold {
		return msgs
	}
	msgs, taken := takeOpposite(msgs, ts.Num, string(ts.Agent), false)
	if !taken {
		msgs = append(msgs, state.Message{Text: tester.CoderStop(ts.Num, string(ts.Agent), "stayed behind as the tab moved to another machine"), Auto: true, By: state.ByNerdr})
	}
	return msgs
}

// testerAbandoned answers the agent waiting to hear whether tester ts
// started, as it will not: why.
func testerAbandoned(ts *Tab, why string) {
	if reply := ts.TesterReply; reply != nil {
		reply(hooks.Answer{Err: fmt.Sprintf("the tester, agent %d (%s), %s before it started", ts.Num, ts.Agent, why)})
	}
	ts.TesterReply, ts.TesterAsker = nil, nil
}

// TesterGone tells the other agents of o's tab but by, which stopped it
// and is answered, that tester ts has stopped, how ("was closed"): they
// test again themselves. Only when they were told it runs.
func (m *Core) TesterGone(o, ts *Tab, how string, by *Tab) {
	if ts.Tester {
		testerAbandoned(ts, how)
	}
	if m.Quitting || !ts.Tester || !o.TesterTold {
		return
	}
	m.tellCoders(o, ts, false, how, by)
	o.TesterTold = false
	m.SaveSession()
	m.Toast(o.Name + ": the tester " + how + " · the other agents test again themselves")
}

// TesterConfined reports whether any agent of o's tab runs in a sandbox,
// is set to, or has (the tab's Sandboxed, kept): the tester reads and runs what they write in the
// worktree, so it runs in one too.
func (m *Core) TesterConfined(o *Tab) bool {
	if o.Sandboxed {
		return true // one has written in the worktree from a sandbox before
	}
	for _, a := range append([]*Tab{o}, o.ExtraAgents()...) {
		if !a.Tester && (a.InSandbox || m.SandboxedKind(a.Agent)) {
			return true
		}
	}
	return false
}

// TesterAfterTurn is called when agent t has ended a turn: the tester of
// its tab, if it has one, is told of the changes once the agents have
// settled (see onTesterTick).
func (m *Core) TesterAfterTurn(t *Tab) Cmd {
	if t.ReviewOf != nil {
		return nil
	}
	o := t.Owner()
	ts := m.TesterOf(o)
	if ts == nil {
		return nil
	}
	if t != ts {
		o.TesterCoderGen++
	}
	return m.testerWait(o)
}

// testerWait waits TesterWait before looking at o's worktree for its
// tester: from now, putting off a wait going on.
func (m *Core) testerWait(o *Tab) Cmd {
	o.TesterDue = time.Now().Add(TesterWait)
	if o.TesterWaiting {
		return nil // put off, as the wait going on sees
	}
	o.TesterWaiting = true
	return m.testerTick(o, TesterWait)
}

// testerTick is the end of TesterAfterTurn's wait for tab O.
type testerTick struct{ O *Tab }

func (m *Core) testerTick(o *Tab, d time.Duration) Cmd {
	return m.Tick(d, func(time.Time) Event { return testerTick{O: o} })
}

// TesterMayLook reports whether the agents of o's tab have settled for
// its tester ts to be told of their changes: none at work, asking the
// user something or about to be sent something, and the tester idle.
// Otherwise the end of a turn to come looks again.
func TesterMayLook(o, ts *Tab) bool {
	if ts.Light != StIdle && ts.Light != StDone {
		return false
	}
	for _, a := range append([]*Tab{o}, o.ExtraAgents()...) {
		switch {
		case a.Light.AtWork() || a.Light == StBlocked || a.Light == StStarting:
			return false
		case a.AwaitWork || a.NextAuto() >= 0 && !a.QueuePaused:
			return false
		}
	}
	return true
}

// onTesterTick looks at the worktree for the tester of tab ev.O, unless a
// turn has ended since the wait began, or the agents are not settled.
func (m *Core) onTesterTick(ev testerTick) Cmd {
	o := ev.O
	o.TesterWaiting = false
	if !m.Live(o) {
		return nil
	}
	if left := time.Until(o.TesterDue); left > 0 {
		o.TesterWaiting = true
		return m.testerTick(o, left)
	}
	ts := m.TesterOf(o)
	if ts == nil || !TesterMayLook(o, ts) {
		return nil
	}
	if o.TesterLooking {
		o.TesterAgain = true // looked again once the look going on is in
		return nil
	}
	o.TesterLooking = true
	paths, from, gen := tabPaths(o), ts.TesterTree, o.TesterCoderGen
	return func() Event {
		ev := testerTree{O: o, From: from, Gen: gen}
		ev.Tree, _ = lookTrees(paths)
		if ev.Tree != "" && from != "" && from != ev.Tree {
			ev.Files, ev.Err = changedFiles(paths, from, ev.Tree)
		}
		return ev
	}
}

// testerTree is the worktree of tab O as it is now, looked at for its
// tester, which last looked at From: Files are the files changed since.
type testerTree struct {
	O          *Tab
	From, Tree string
	// Gen is the count of the others' turns (Tab.TesterCoderGen) as the
	// look began.
	Gen   int
	Files []string
	Err   error
}

// TesterNext says what a look at the worktree for the tester comes to:
// whether it is told of the changes, and where it is to look from after.
// from is where it looked from, tree the worktree now ("" when it could
// not be had), and coderTurn whether another agent of the tab ended a turn
// since. A tester that has not looked yet starts from now; changes the
// tester alone made are its own, and only move it on.
func TesterNext(from, tree string, coderTurn bool) (tell bool, next string) {
	switch {
	case tree == "":
		return false, from
	case from == "" || tree == from:
		return false, tree
	case !coderTurn:
		return false, tree
	}
	return true, tree
}

// onTesterTree tells the tester of tab ev.O of the files changed, when
// another agent changed them and the agents are still settled.
func (m *Core) onTesterTree(ev testerTree) Cmd {
	o := ev.O
	o.TesterLooking = false
	again := o.TesterAgain || ev.Gen != o.TesterCoderGen
	o.TesterAgain = false
	ts := m.TesterOf(o)
	if !m.Live(o) || ts == nil || ts.TesterTree != ev.From {
		return nil
	}
	if again {
		// A turn ended while it was looked at: what it saw may be the
		// middle of that turn. Look again, after the wait.
		return m.testerWait(o)
	}
	if !TesterMayLook(o, ts) {
		return nil // one is at work again: the end of its turn looks again
	}
	tell, next := TesterNext(ev.From, ev.Tree, ev.Gen != o.TesterSeenGen)
	if ev.Tree != "" {
		o.TesterSeenGen = ev.Gen
	}
	if tell {
		if ev.Err != nil {
			// The tree looked from is not in this repository (the tab was
			// moved from another machine): the tester lists them itself.
			ev.Files = nil
		}
		// Marked by where the files come from: a tester outside a sandbox,
		// as it is or is started again, has it only once the user says.
		m.AddMessageFrom(ts, state.ByNerdr, tester.Changed(ev.Files), true, m.TesterConfined(o))
		Debugf("tester %s: told of %d changed files", m.AgentName(ts), len(ev.Files))
		m.Tell(PanesMsg{})
	}
	if next != ts.TesterTree {
		ts.TesterTree = next
		m.SaveSession()
	}
	return nil
}

// tabPaths are the worktrees of tab t, or its folder when it has none.
func tabPaths(t *Tab) []string {
	var paths []string
	for _, w := range t.Worktrees {
		paths = append(paths, w.Path)
	}
	if len(paths) == 0 {
		paths = []string{t.Dir}
	}
	return paths
}

// lookTrees is the trees of the worktrees at paths, as git.WorkTree gives
// each, together.
func lookTrees(paths []string) (string, error) {
	var trees []string
	for _, p := range paths {
		tree, err := git.WorkTree(p)
		if err != nil {
			return "", err
		}
		trees = append(trees, tree)
	}
	return strings.Join(trees, ","), nil
}

// changedFiles is the files that differ between from and to, trees of the
// worktrees at paths as lookTrees gives them: by their path in the
// worktree, after its folder's name when there are several.
func changedFiles(paths []string, from, to string) ([]string, error) {
	f, t := strings.Split(from, ","), strings.Split(to, ",")
	if len(f) != len(paths) || len(t) != len(paths) {
		return nil, fmt.Errorf("the tab's worktrees have changed")
	}
	var out []string
	for i, p := range paths {
		if f[i] == t[i] {
			continue
		}
		files, err := git.ChangedBetween(p, f[i], t[i])
		if err != nil {
			return nil, err
		}
		for _, name := range files {
			if len(paths) > 1 {
				name = filepath.Base(p) + "/" + name
			}
			out = append(out, name)
		}
	}
	return out, nil
}

// OnTester takes `nerdr tester` from an agent: a tester started in its
// tab, of the agent and model the user named, if any, or the tab's tester
// stopped. A model named as the user said it is looked up first among
// those its agent lists, as for a review (see onReady).
func (m *Core) OnTester(rep hooks.Report) Cmd { return m.onTester(rep, false) }

// testerListed is the models of the kind a request for a tester named a
// model of, listed for it.
type testerListed struct {
	rep   hooks.Report
	lists []ModelsMsg
}

func (m *Core) onTester(rep hooks.Report, listed bool) Cmd {
	reply := Answerer(rep)
	from := m.AgentByHook(rep.Pane)
	if from == nil || from.ReviewOf != nil {
		reply(hooks.Answer{Err: "this agent is not one of a nerdr tab's agents"})
		return nil
	}
	if tooLate(rep) {
		return nil
	}
	o := from.Owner()
	if rep.Stop {
		ts := m.TesterOf(o)
		if ts == nil {
			reply(hooks.Answer{Text: "The tab has no tester: its agents test themselves."})
			return nil
		}
		switch {
		case m.Confined(rep, from) && !m.InSandbox(ts):
			reply(hooks.Answer{Err: fmt.Sprintf("you run in a sandbox, and the tester, agent %d, does not: you cannot stop it", ts.Num)})
			return nil
		case ts == from:
			reply(hooks.Answer{Err: "you are the tester: the user closes your pane"})
			return nil
		}
		num, kind := ts.Num, ts.Agent
		cmd := m.ClosePane(o, ts.PaneOf(), from)
		reply(hooks.Answer{Text: fmt.Sprintf("Stopped agent %d (%s), the tab's tester: write and run tests yourself again; nerdr tells the tab's other agents so.", num, kind)})
		return cmd
	}
	by, exact, err := m.agentNamed(rep.Kind, rep.Model)
	if err != nil {
		reply(hooks.Answer{Err: err.Error()})
		return nil
	}
	k, model := by.Kind, by.Model
	if model != "" && !exact && agents.TakesModel(k) && slices.Contains(m.Available(), k) {
		if l := m.AgentModels[k]; !listed && (len(l.Models) == 0 || time.Since(l.At) >= ModelsFor) {
			return m.listModelsFor(rep, []agents.Kind{k}, func(rep hooks.Report, lists []ModelsMsg) Event {
				return testerListed{rep: rep, lists: lists}
			})
		}
		id, err := m.ResolveModel(k, model)
		if err != nil {
			reply(hooks.Answer{Err: err.Error()})
			return nil
		}
		model = id
	}
	return m.AskTester(o, TesterSpec{Kind: k, Model: model, Effort: by.Effort, Focus: rep.Focus, By: from, Confined: m.Confined(rep, from), Reply: reply,
		Deadline: rep.Deadline})
}

// onTesterListed keeps the models listed for a request for a tester, and
// takes the request up again.
func (m *Core) onTesterListed(ev testerListed) Cmd {
	return Batch(m.keepListed(ev.lists), m.onTester(ev.rep, true))
}
