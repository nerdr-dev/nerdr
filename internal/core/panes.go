package core

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/hooks"
	"github.com/nerdr-dev/nerdr/internal/spawn"
	"github.com/nerdr-dev/nerdr/internal/state"
	"github.com/nerdr-dev/nerdr/internal/term"
	"github.com/nerdr-dev/nerdr/internal/tester"
)

// FrontAgent is the agent the keyboard is with, or the one it is nearest
// to, as the client says; nil with no tab in front.
func (m *Core) FrontAgent() *Tab {
	if m.Client == nil {
		return nil
	}
	return m.ByRef(m.Client.Sight().Keyboard)
}

// AllAgents are every agent nerdr runs: the tabs' own, the others beside
// them and the reviewers.
func (l TabList) AllAgents() []*Tab {
	var out []*Tab
	for _, t := range l {
		out = append(out, t.AgentsIn()...)
	}
	return out
}

// AgentByHook is the agent that reports as id, of any tab, or nil.
func (m *Core) AgentByHook(id string) *Tab {
	for _, a := range m.AllAgents() {
		if a.HookID != "" && a.HookID == id {
			return a
		}
	}
	return nil
}

// PaneMinW is the narrowest a pane is shown, its frame included.
func (m *Core) PaneMinW() int { return max(m.Cfg.PaneMinWidth, 20) }

// PaneMinH is the lowest a pane is shown when two share a column, its
// frame included.
func (m *Core) PaneMinH() int { return max(m.Cfg.PaneMinHeight, PaneMinShareH) }

// PaneStack is whether two panes may share a column, one over the other
// (pane_stack).
func (m *Core) PaneStack() bool { return m.Cfg.PaneStack == nil || *m.Cfg.PaneStack }

// PaneMinShareH is the lowest a divider can make a pane: its frame, the
// three rows a review pane has above its reviewer, and one for the program.
const PaneMinShareH = 6

// PaneMinShare is the narrowest a divider can make a pane, its frame
// included.
const PaneMinShare = 12

// ShellMargin is the columns a terminal pane leaves empty at its right.
const ShellMargin = 1

// ShellCommand is the shell to run: the config's, else $SHELL, else sh.
func (m *Core) ShellCommand() []string {
	for _, s := range []string{m.Cfg.Shell, os.Getenv("SHELL")} {
		if f := strings.Fields(s); len(f) > 0 {
			return f
		}
	}
	return []string{"/bin/sh"}
}

// RestoreAgents puts back the agents t had beside its own when nerdr was
// last running, to be resumed.
func (m *Core) RestoreAgents(t *Tab) {
	for _, st := range t.Agents {
		a := &Tab{AgentState: Agent{Tab: st, Light: StStarting}, PartOf: t}
		if !t.Holds(a.Dir) {
			// Kept from before an agent could run in a folder of the tab
			// other than its own: one carrying on a conversation had in
			// one of its repositories, from the search.
			a.Dir = t.Dir
		}
		a.Name, a.Worktrees = t.Name, t.Worktrees
		a.TakeQueue()
		t.PaneList = append(t.Panes(), &PaneTab{Kind: PaneAgent, A: a, Opened: time.Now()})
		if a.Num == 0 || t.AgentNumbered(a.Num) != a {
			a.Num = 0
			a.Num = t.NextNum()
		}
	}
	t.Agents = nil
}

// ShellTitle is what is worth showing of the title a terminal's program
// set, in a worktree at dir: of a shell's "user@host: ~/dir/sub", the
// directory, "sub" as from the worktree, or none in the worktree itself,
// which the tab is named for; another program's title (vim's, say) as it
// is.
func ShellTitle(title, dir string) string {
	title = strings.TrimSpace(title)
	at, path, ok := strings.Cut(title, ":")
	if !ok || !strings.Contains(at, "@") || strings.ContainsAny(at, " \t") {
		return title
	}
	path = strings.TrimSpace(path)
	if rest, ok := strings.CutPrefix(path, "~"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			path = home + rest
		}
	}
	if rel, err := filepath.Rel(dir, filepath.Clean(path)); err == nil && !strings.HasPrefix(rel, "..") {
		if rel == "." {
			return ""
		}
		return rel
	}
	return filepath.Base(path)
}

// AgentLabel names agent a among t's: its number and kind, "2:codex";
// the kind alone while it is the tab's only agent.
func (m *Core) AgentLabel(t *Tab, a *Tab) string {
	if a == nil {
		return "agent"
	}
	if len(t.ExtraAgents()) == 0 && a.ReviewOf == nil {
		return string(a.Agent)
	}
	return strconv.Itoa(a.Num) + ":" + string(a.Agent)
}

// MaxAgents is the most agents a tab has beside its own that another
// agent can start: each is a program running, and spends from its
// account.
const MaxAgents = 8

// AgentList is t's agents as words, "1:claude (you), 2:codex", you
// being from.
func (m *Core) AgentList(t, from *Tab) string {
	var out []string
	for _, a := range append([]*Tab{t}, t.ExtraAgents()...) {
		s := strconv.Itoa(a.Num) + ":" + string(a.Agent)
		switch {
		case a == from && a.Tester:
			s += " (you, the tester)"
		case a == from:
			s += " (you)"
		case a.Tester:
			s += " (the tester)"
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

// ClaimMsg is the conversation found to be agent t's, while pane was its
// process; sure, that the one nerdr gave it is.
type ClaimMsg struct {
	T    *Tab
	Id   string
	Pid  *term.Pane
	Sure bool
}

// ClaimSession looks, once agent t has finished a turn, for the
// conversation it is in, when nerdr could not give it an id and it has
// not reported one (codex, agy), or gave one it may not have taken
// (opencode): the one in the worktree since it started that is no other
// agent's and has in it what nerdr typed in to it. Known by its id, it is
// the one carried on, never another agent's beside it. While that is not
// certain, it is looked for again after the next turn.
func (m *Core) ClaimSession(t *Tab) Cmd {
	if t.ReviewOf != nil || t.Pane == nil || t.SessionID != "" && !t.SessionUnsure {
		return nil
	}
	specs, kind, dir, pane := m.Cfg.Agents, t.Agent, t.Dir, t.Pane
	skip, since, said, given := m.OthersSessions(t), t.StartedAt.Add(-time.Second), slices.Clone(t.Said), t.SessionID
	return func() Event {
		if given != "" && agents.HasSession(specs, kind, given, dir) {
			return ClaimMsg{T: t, Id: given, Pid: pane, Sure: true}
		}
		return ClaimMsg{T: t, Id: agents.Claim(specs, kind, dir, skip, since, said), Pid: pane}
	}
}

// addPane puts p last in t's panes, and gives it the keyboard unless
// quiet: a review that starts by itself does not take it, and is the
// first to be folded away.
func (m *Core) AddPane(t *Tab, p *PaneTab, quiet bool) Cmd {
	t.PaneList = append(t.Panes(), p)
	if quiet {
		m.Tell(PanesMsg{})
		return nil
	}
	return m.Tell(PaneOpenedMsg{T: m.Ref(t), P: m.PaneRef(p)})
}

// NewView opens screen, ViewChanges or ViewPlugins, in a pane of its own
// in t, last; quiet leaves the keyboard where it is. Each of a screen's
// panes is numbered, as terminals are.
func (m *Core) NewView(t *Tab, screen int, quiet bool) (*PaneTab, Cmd) {
	n := 1
	for _, p := range t.Panes() {
		if p.Kind == PaneView && p.Screen == screen {
			n = max(n, p.N+1)
		}
	}
	p := &PaneTab{Kind: PaneView, Screen: screen, N: n, Opened: time.Now()}
	return p, m.AddPane(t, p, quiet)
}

// newShellIn opens a terminal in t's worktree, in a pane of its own,
// last; quiet leaves the keyboard where it is, and env is added to its
// environment. It returns the pane, nil when the terminal did not start.
func (m *Core) NewShellIn(t *Tab, quiet bool, env ...string) (*PaneTab, Cmd) {
	return m.newTermIn(t, quiet, m.ShellCommand(), env...)
}

// newTermIn is NewShellIn running argv in place of the shell.
func (m *Core) newTermIn(t *Tab, quiet bool, argv []string, env ...string) (*PaneTab, Cmd) {
	if m.ReposHold(t) {
		return nil, nil
	}
	n := 1
	for _, p := range t.Panes() {
		if p.Kind == PaneShell {
			n = max(n, p.N+1)
		}
	}
	p := &PaneTab{Kind: PaneShell, N: n}
	cmd := m.AddPane(t, p, quiet)
	w, h := m.Client.ShellSize(m.Ref(t), m.PaneRef(p))
	w, h = m.startSize(m.PaneRef(p), w, h)
	env = append(append(m.TabEnv(t), "NERDR_SHELL=1"), env...)
	spec := spawn.Spec{Argv: argv, Dir: t.Dir, Env: env, W: w, H: h}
	m.Hold(&spec, Label{Kind: HeldShell, Tab: t.ID, N: n}, false, "")
	sh, err := term.StartWith(m.Programs(), spec, m.Notify)
	if err != nil {
		m.DropPane(t, p)
		m.Toast("terminal: " + err.Error())
		return nil, m.Tell(LayoutMsg{})
	}
	p.Shell = sh
	m.Tell(TermsMsg{T: m.Ref(t)})
	return p, cmd
}

// checkShells closes the pane of a terminal that has exited, as a
// terminal window closes when its shell does.
func (m *Core) CheckShells() {
	for _, t := range m.Tabs {
		// A copy: dropPane takes the pane out of the list ranged over.
		for _, p := range slices.Clone(t.Panes()) {
			if p.Kind != PaneShell || p.Shell == nil {
				continue
			}
			if exited, _, _ := p.Shell.Exited(); exited {
				go p.Shell.Close()
				m.DropPane(t, p)
			}
		}
	}
}

// newAgent starts kind k in a new conversation in t's worktree, in a pane
// of its own, last.
func (m *Core) NewAgent(t *Tab, k agents.Kind) Cmd {
	_, cmd := m.NewAgentWith(t, k, "", "", "", "", false, false, nil)
	return cmd
}

// newAgentWith is newAgent, the agent started with model and effort in place
// of the config's, if any, and given task, by sender, as its first message, if any; quiet
// leaves the keyboard where it is, and sandboxed marks task as from an
// agent in a sandbox, and by is the agent starting it, nil for the user.
// It returns the agent, nil when t is gone.
func (m *Core) NewAgentWith(t *Tab, k agents.Kind, model, effort, task, sender string, quiet, sandboxed bool, by *Tab) (*Tab, Cmd) {
	if m.TabIndex(t) < 0 || m.ReposHold(t) {
		return nil, nil
	}
	a := &Tab{AgentState: Agent{Tab: state.Tab{ID: NewTabID(), Name: t.Name, Dir: t.Dir, Agent: k, Model: model, Effort: effort, Worktrees: t.Worktrees, Num: t.NextNum()}, Light: StStarting}, PartOf: t}
	if by != nil {
		a.StartedBy = by.ID
		a.OwesStarter = task != ""
	}
	if ts := m.TesterOf(t); ts != nil && t.TesterTold {
		// Told as the others were when the tester started.
		note := tester.CoderStart(ts.Num, string(ts.Agent))
		if task != "" {
			task += "\n\n" + note
		} else {
			m.AddMessage(a, state.ByNerdr, note, true)
		}
	}
	p := &PaneTab{Kind: PaneAgent, A: a}
	cmd := m.AddPane(t, p, quiet)
	if task != "" {
		m.AddMessageFrom(a, sender, task, true, sandboxed) // before the start, which may take it
	}
	start := m.Start(a, false)
	if a.Pane == nil && a.Err != "" {
		m.Toast(t.Name + ": " + a.Err)
	}
	m.SaveSession()
	m.Tell(TermsMsg{T: m.Ref(t)})
	return a, Batch(cmd, start)
}

// onMessage takes a message one agent sends another of its tab with
// `nerdr send`: it goes to the other as a task, typed in when it is idle,
// saying whom it is from and how to answer. The sender is told whether it
// went; with no number, which agents there are.
func (m *Core) OnMessage(r hooks.Report) Cmd {
	reply := func(a hooks.Answer) {
		if r.Reply != nil {
			select {
			case r.Reply <- a:
			default:
			}
		}
	}
	from := m.AgentByHook(r.Pane)
	if from == nil {
		reply(hooks.Answer{Err: "this agent is not in a nerdr tab nerdr knows"})
		return nil
	}
	o := from.Owner()
	if from.ReviewOf != nil {
		reply(hooks.Answer{Err: "a reviewer sends its review with nerdr post-review, to the agent it reviews"})
		return nil
	}
	// dest is the tab the message is for: the sender's own, or one linked
	// to it (nerdr send --tab).
	dest, there, back := o, "", ""
	if r.Tab != "" {
		lt, why := m.FindLinked(o, r.Tab)
		if lt == nil {
			reply(hooks.Answer{Err: why})
			return nil
		}
		dest, there = lt, " in the tab "+lt.Name
		if from.SentTo == nil {
			from.SentTo = map[string]string{}
		}
		from.SentTo[r.Tab] = lt.ID
	}
	to := dest.AgentNumbered(r.To)
	switch {
	case r.To == 0 && r.Tab != "":
		reply(hooks.Answer{Text: "The agents of the tab " + dest.Name + ": " + m.AgentList(dest, nil) +
			". nerdr send --tab " + dest.ID + " N MESSAGE sends one a message."})
		return nil
	case r.To == 0:
		text := "The agents of this tab: " + m.AgentList(o, from) + ". nerdr send N MESSAGE sends one a message."
		if l := m.LinkedList(o); l != "" {
			text += "\nLinked tabs, which your tab made or was made by: " + l +
				". nerdr send --tab TAB N MESSAGE sends an agent there a message."
		}
		reply(hooks.Answer{Text: text})
		return nil
	case to == nil && dest != o:
		reply(hooks.Answer{Err: fmt.Sprintf("there is no agent %d in the tab %s; its agents are %s", r.To, dest.Name, m.AgentList(dest, nil))})
		return nil
	case to == nil:
		reply(hooks.Answer{Err: fmt.Sprintf("there is no agent %d in this tab; its agents are %s", r.To, m.AgentList(o, from))})
		return nil
	case to == from:
		reply(hooks.Answer{Err: fmt.Sprintf("agent %d is you; the others are %s", r.To, m.AgentList(o, from))})
		return nil
	case m.Confined(r, from) && !m.InSandbox(to):
		reply(hooks.Answer{Err: fmt.Sprintf("you run in a sandbox, and agent %d (%s)%s does not: "+
			"nerdr does not pass it what you write. Ask the user instead", to.Num, to.Agent, there)})
		return nil
	}
	var text string
	if dest == o {
		text = fmt.Sprintf("Message from agent %d (%s) in this nerdr tab:\n\n%s\n\n"+
			"It has none of your conversation. To answer it, or to send it your work, use the nerdr-send skill: nerdr send %d \"…\"",
			from.Num, from.Agent, r.Text, from.Num)
	} else {
		// The ID, not the name: a name may hold spaces, and change.
		back = "--tab " + o.ID + " "
		text = fmt.Sprintf("Message from agent %d (%s) in the nerdr tab %s, in %s, which is linked to yours:\n\n%s\n\n"+
			"It has none of your conversation, and works in its own worktree. To answer it, or to send it your work, "+
			"use the nerdr-send skill: nerdr send %s%d \"…\"",
			from.Num, from.Agent, o.Name, o.Dir, r.Text, back, from.Num)
	}
	m.AddMessageFrom(to, senderOf(from, to), text, true, m.Confined(r, from))
	last := &to.Messages[len(to.Messages)-1]
	last.From = from.Num // for nerdr send --wait
	if dest != o {
		last.FromTab = o.ID
	}
	if to.StartedBy == from.ID {
		to.OwesStarter = true
	}
	if from.StartedBy == to.ID {
		from.OwesStarter = false
	}
	m.SaveSession()
	m.Tell(PanesMsg{})
	if dest == o {
		m.Toast(o.Name + ": " + m.AgentLabel(o, from) + " → " + m.AgentLabel(o, to) + ": a message, sent when it is idle")
	} else {
		m.Toast(o.Name + " " + m.AgentLabel(o, from) + " → " + dest.Name + " " + m.AgentLabel(dest, to) + ": a message, sent when it is idle")
	}
	when := "now"
	if to.Light != StIdle && to.Light != StDone {
		when = "when it is idle"
	}
	reply(hooks.Answer{Text: fmt.Sprintf("Sent to agent %d (%s)%s: it gets it %s, and answers with nerdr send %s%d if it has anything to say.",
		to.Num, to.Agent, there, when, back, from.Num)})
	return nil
}

// onNewAgent starts another agent in the tab of the one asking (`nerdr
// agent`), in a pane beside it, with the task it wrote. It does not take
// the keyboard: the user may be typing to another agent.
func (m *Core) OnNewAgent(r hooks.Report) Cmd {
	reply := func(a hooks.Answer) {
		if r.Reply != nil {
			select {
			case r.Reply <- a:
			default:
			}
		}
	}
	from := m.AgentByHook(r.Pane)
	if from == nil {
		reply(hooks.Answer{Err: "this agent is not in a nerdr tab nerdr knows"})
		return nil
	}
	if from.ReviewOf != nil {
		reply(hooks.Answer{Err: "a reviewer does not start agents; it sends its review with nerdr post-review"})
		return nil
	}
	o := from.Owner()
	if n := len(o.ExtraAgents()); n >= MaxAgents {
		reply(hooks.Answer{Err: fmt.Sprintf("the tab has %d agents beside its first, the most nerdr starts for an agent: "+
			"give one of them the task with nerdr send, or ask the user to close one; its agents are %s", n, m.AgentList(o, from))})
		return nil
	}
	k := from.Agent
	by := Reviewer{Kind: k, Model: r.Model}
	if r.Kind != "" {
		var err error
		if by, err = m.AgentNamed(r.Kind, r.Model); err != nil {
			reply(hooks.Answer{Err: err.Error()})
			return nil
		}
		k = by.Kind
	}
	avail := m.Available()
	if !slices.Contains(avail, k) {
		reply(hooks.Answer{Err: fmt.Sprintf("there is no agent %q here; those there are: %s", k, m.AgentNames())})
		return nil
	}
	if why := m.StartRefusal(k); why != "" && m.Confined(r, from) {
		reply(hooks.Answer{Err: why})
		return nil
	}
	if by.Model != "" && !agents.TakesModel(k) {
		reply(hooks.Answer{Err: fmt.Sprintf("nerdr does not know how to give %s a model: leave --model out, and it runs the one the config gives it", k)})
		return nil
	}
	if o.ReposBusy {
		reply(hooks.Answer{Err: "the tab's repositories are being changed; try again in a moment"})
		return nil
	}
	num := o.NextNum()
	task := fmt.Sprintf("Task from agent %d (%s) in this nerdr tab, which started you in a pane beside it, as agent %d, "+
		"in the same worktree:\n\n%s\n\n"+
		"You have none of its conversation. When you are done, or need something from it, tell it with the nerdr-send skill: "+
		"nerdr send %d \"…\". It waits for your answer.",
		from.Num, from.Agent, num, r.Text, from.Num)
	a, cmd := m.NewAgentWith(o, k, by.Model, by.Effort, task, senderOf(from, o), true, m.Confined(r, from), from)
	if a == nil {
		reply(hooks.Answer{Err: "the tab is gone"})
		return nil
	}
	m.Toast(o.Name + ": " + m.AgentLabel(o, from) + " started " + m.AgentLabel(o, a))
	if a.Pane == nil && a.Err != "" {
		reply(hooks.Answer{Err: fmt.Sprintf("agent %d (%s) could not start: %s", a.Num, a.Agent, a.Err)})
		return cmd
	}
	model := ""
	if a.Model != "" {
		model = ", model " + a.Model
	}
	if a.Effort != "" {
		model += ", effort " + a.Effort
	}
	reply(hooks.Answer{Text: fmt.Sprintf("Started agent %d (%s%s) beside you, with your task as its first message. "+
		"It answers with nerdr send %d when it is done; reach it with nerdr send %d. The tab's agents: %s.",
		a.Num, a.Agent, model, from.Num, a.Num, m.AgentList(o, from))})
	return cmd
}

// onClaim keeps the conversation found for an agent, unless it has been
// restarted meanwhile, or another agent has it.
func (m *Core) OnClaim(msg ClaimMsg) {
	t := msg.T
	if !m.Live(t) || t.Pane != msg.Pid || t.SessionID != "" && !t.SessionUnsure {
		return
	}
	switch {
	case msg.Sure && msg.Id == t.SessionID:
		t.SessionUnsure = false
	case msg.Id != "" && !msg.Sure && !m.OthersSessions(t)[msg.Id]:
		t.SessionUnsure = false
		m.SetSession(t, msg.Id)
	}
}

// PaneKind is what runs in a pane.
type PaneKind int

const (
	// PaneAgent is an agent: the tab's own, or another beside it.
	PaneAgent PaneKind = iota
	// PaneShell is a terminal in the worktree.
	PaneShell
	// PaneReview is a code review of one of the tab's agents.
	PaneReview
	// PaneView is one of the review panel's screens in a pane of its own:
	// the code changes or the plugins (Screen), drawn by the client, as
	// many of each as you like.
	PaneView
)

// The review panel's screens a view pane can show.
const (
	ViewChanges = 0 // F1
	ViewPlugins = 4 // no F-key: the prefix and t p
)

// PaneTab is one of a tab's panes.
type PaneTab struct {
	// ID names the pane to a client, given the first time it is asked for;
	// see PaneRef.
	ID   string
	Kind PaneKind
	// A is the agent in the pane: the tab itself in its first pane,
	// another agent, or the reviewer; nil in a review pane while the
	// reviewer is being picked.
	A *Tab
	// Of is, in a review pane, the agent whose work it reviews.
	Of *Tab
	// Tester is set on a review pane that picks the tab's tester rather
	// than a reviewer, until the tester takes the pane; see tester.go.
	Tester bool `json:",omitempty"`
	// Unchanged is set on a review pane whose reviewer is being picked
	// when the last look at the worktree found nothing to review.
	Unchanged bool `json:",omitempty"`
	// Shell is the terminal's program; n numbers the tab's terminals;
	// command is the last command an agent ran in it (nerdr terminal), to
	// run again.
	Shell   *term.Pane `json:"-"`
	N       int
	Command string
	// Screen is, in a view pane, the review panel's screen it shows:
	// ViewChanges or ViewPlugins.
	Screen int `json:",omitempty"`
	// Opened is when the pane came with its tab, made or taken up from the
	// session: where a client starts its last use from. Zero for one opened
	// later, which a client hears of as it opens.
	Opened time.Time
}

// Panes are t's panes, its own agent first.
func (t *Tab) Panes() []*PaneTab {
	if len(t.PaneList) == 0 || t.PaneList[0].A != t {
		t.PaneList = append([]*PaneTab{{Kind: PaneAgent, A: t, Opened: time.Now()}}, t.PaneList...)
	}
	if t.Num == 0 {
		t.Num = t.NextNum()
	}
	return t.PaneList
}

// OwnPane is the pane of t's own agent, which stays as long as the tab.
func (t *Tab) OwnPane() *PaneTab { return t.Panes()[0] }

// NextNum is the lowest number none of t's agents has. Numbers are kept
// for good: an agent that goes leaves a gap rather than renumber the
// others, which other agents may have been told.
func (t *Tab) NextNum() int {
	used := map[int]bool{t.Num: true}
	for _, p := range t.PaneList {
		if p.Kind == PaneAgent && p.A != nil {
			used[p.A.Num] = true
		}
	}
	n := 1
	for used[n] {
		n++
	}
	return n
}

// AgentNumbered is the agent of t's with number n, or nil.
func (t *Tab) AgentNumbered(n int) *Tab {
	for _, a := range append([]*Tab{t}, t.ExtraAgents()...) {
		if a.Num == n {
			return a
		}
	}
	return nil
}

// Term is the program the pane shows: its agent's or its terminal's; nil
// while there is none.
func (p *PaneTab) Term() *term.Pane {
	if p.Kind == PaneShell {
		return p.Shell
	}
	if p.A != nil {
		return p.A.Pane
	}
	return nil
}

// Agent is the agent the keys about an agent are for in pane p: its own,
// or in a review pane the one reviewed.
func (p *PaneTab) Agent() *Tab {
	switch p.Kind {
	case PaneAgent:
		return p.A
	case PaneReview:
		return p.Of
	}
	return nil
}

// AgentsIn are the agents working in t: its own, the others in its panes,
// and the reviewers of each.
func (t *Tab) AgentsIn() []*Tab {
	var out []*Tab
	for _, a := range append([]*Tab{t}, t.ExtraAgents()...) {
		out = append(out, a)
		if a.Review != nil {
			for _, s := range a.Review.Seats {
				out = append(out, s.R)
			}
		}
	}
	return out
}

// ExtraAgents are the agents t has beside its own, not counting reviewers.
func (t *Tab) ExtraAgents() []*Tab {
	var out []*Tab
	for _, p := range t.Panes()[1:] {
		if p.Kind == PaneAgent && p.A != nil {
			out = append(out, p.A)
		}
	}
	return out
}

// Owner is the tab agent t works in: itself, or the tab its pane is in.
func (t *Tab) Owner() *Tab {
	switch {
	case t.PartOf != nil:
		return t.PartOf
	case t.ReviewOf != nil:
		return t.ReviewOf.Owner()
	}
	return t
}

// PaneOf is the pane agent t is in, or nil.
func (t *Tab) PaneOf() *PaneTab {
	for _, p := range t.Owner().Panes() {
		if p.A == t {
			return p
		}
	}
	return nil
}

// Holds reports whether dir is t's folder, or in it or one of its
// worktrees.
func (t *Tab) Holds(dir string) bool {
	if dir == "" {
		return false
	}
	dir = filepath.Clean(dir)
	paths := []string{t.Dir}
	for _, w := range t.Worktrees {
		paths = append(paths, w.Path)
	}
	for _, p := range paths {
		p = filepath.Clean(p)
		if dir == p || strings.HasPrefix(dir, p+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// paneStatus is the light p shows: its agent's; a terminal has none.
func (p *PaneTab) Status() (Status, bool) {
	if p.A == nil || p.Kind == PaneShell {
		return 0, false
	}
	return p.A.Light, true
}

// SavedAgents are t's agents beside its own, as the session keeps them.
func (m *Core) SavedAgents(t *Tab) []state.Tab {
	var out []state.Tab
	for _, a := range t.ExtraAgents() {
		st := a.Tab
		st.Agents = nil
		st.Review = m.savedReview(a)
		out = append(out, st)
	}
	return out
}

// NoteSaid keeps what nerdr typed in to agent t, the first few things
// since it started, to know its conversation by; see claimSession.
func (t *Tab) NoteSaid(s string) {
	if strings.TrimSpace(s) != "" && len(t.Said) < 8 {
		t.Said = append(t.Said, s)
	}
}

// closePane stops what runs in p and takes it out of the row: its
// terminal, its agent or its reviewer. The tab's first agent goes only
// with the tab: it is always there to carry on the tab's conversation.
// by is the agent closing it (nerdr close), nil for the user: an agent
// another started is closed with that one told, unless it closed it.
func (m *Core) ClosePane(t *Tab, p *PaneTab, by *Tab) Cmd {
	switch {
	case p == t.OwnPane():
		m.Toast(m.AgentLabel(t, t) + " is the tab's first agent: it stays as long as the tab · " + KeyRef("x") + " closes the tab")
		return nil
	case p.Kind == PaneShell:
		if p.Shell != nil {
			go p.Shell.Close()
		}
	case p.Kind == PaneReview && p.A != nil:
		if p.Of.SeatOf(p.A) != nil {
			return Batch(m.DropReviewer(p.Of, p.A, string(p.A.Agent)+" stopped", false), m.Tell(LayoutMsg{}))
		}
	case p.Kind == PaneAgent && p.A != nil:
		a := p.A
		m.TellStarter(a, "was closed by the user", by)
		if a.Tester {
			m.TesterGone(t, a, "was closed", by)
		}
		if a.Review != nil {
			m.EndReview(a, "stopped", false)
		}
		for _, q := range append([]*PaneTab{}, t.Panes()...) {
			if q.Kind == PaneReview && q.Of == a {
				m.DropPane(t, q)
			}
		}
		stopAgent(a)
		name := m.PaneName(t, p)
		kept := t.KeepTasks(a)
		m.DropPane(t, p)
		m.SaveSession()
		note := t.Name + ": stopped " + name + "; its conversation is kept by " + string(a.Agent)
		if kept > 0 {
			note += " · " + Plural(kept, "task") + " for it wait in " + ScreenRef(3) + ", inactive"
		}
		m.Toast(note)
		return m.Tell(LayoutMsg{})
	}
	m.DropPane(t, p)
	return m.Tell(LayoutMsg{})
}

// forgetAgent is hooks.ForgetAgent; a test puts its own.
var forgetAgent = hooks.ForgetAgent

// stopAgent stops a's program, out of the loop's way, and then removes
// what its hooks kept in the temporary folder. A program of a's stopped a
// moment before (put to sleep, switched) may still be ending, with a.Pane
// already nil: its hooks go on beside the removal, which is made for that
// (hooks.ForgetAgent), and at worst leave their file there again.
func stopAgent(a *Tab) {
	pane, key := a.Pane, a.HookID
	go func() {
		if pane != nil {
			pane.Close()
		}
		forgetAgent(key)
	}()
}

// TellStarter tells the agent that started a (nerdr agent) that a is no
// longer there to answer it, how saying what happened to it: once, and
// not when by, the agent that did it, is the one that started it.
func (m *Core) TellStarter(a *Tab, how string, by *Tab) {
	if a.StarterTold {
		return
	}
	s := m.Starter(a)
	if s == nil || s == by {
		return
	}
	a.StarterTold = true
	m.AddMessage(s, state.ByNerdr, fmt.Sprintf("Agent %d (%s), which you started in this nerdr tab, %s: it does not answer you any more. "+
		"If it had not sent you its work, see what it left in the worktree (git status, git diff), "+
		"and do the rest of its task yourself, or ask the user.", a.Num, a.Agent, how), true)
	m.Tell(PanesMsg{})
}

// Starter is the agent that started a (nerdr agent), while it is there to
// be told of it; nil for one the user started.
func (m *Core) Starter(a *Tab) *Tab {
	if a.StartedBy == "" || m.Quitting {
		return nil
	}
	s := m.AgentByID(a.StartedBy)
	if s == nil || s == a || !m.Live(s) {
		return nil
	}
	return s
}

// StarterBlockedAfter is how long an agent another started must wait for
// the user before that one is told: a question the user answers at once
// is not worth a turn of the starter's.
const StarterBlockedAfter = 20 * time.Second

// WatchForStarter tells the agent that started a (nerdr agent) what it
// would otherwise wait for in vain: that a waits for the user, or that a
// ended its turn without answering the task or message it sent it. was is
// a's light before this look at it.
func (m *Core) WatchForStarter(a *Tab, was Status, now time.Time) {
	if a.Light != StBlocked {
		a.BlockedTold = false
	}
	s := m.Starter(a)
	if s == nil {
		return
	}
	switch {
	case a.Light == StBlocked && !a.BlockedTold && now.Sub(a.Changed) >= StarterBlockedAfter:
		a.BlockedTold = true
		m.AddMessage(s, state.ByNerdr, fmt.Sprintf("Agent %d (%s), which you started in this nerdr tab, waits for the user: "+
			"it asks something in its pane (nerdr read %d shows what). It takes no message until the user answers it: "+
			"tell the user if your work waits for it.", a.Num, a.Agent, a.Num), true)
	case was.AtWork() && (a.Light == StIdle || a.Light == StDone) && a.OwesStarter && a.NextAuto() < 0:
		// A message still to come is another turn: it may answer in that.
		a.OwesStarter = false
		m.AddMessage(s, state.ByNerdr, fmt.Sprintf("Agent %d (%s), which you started in this nerdr tab, ended its turn without answering you "+
			"with nerdr send. nerdr read %d shows where it stopped, and git status and git diff what it changed: "+
			"send it what it needs with nerdr send %d, or go on without it.", a.Num, a.Agent, a.Num, a.Num), true)
	default:
		return
	}
	m.Tell(PanesMsg{})
}

// PaneName is what p is called in its frame and in the row.
func (m *Core) PaneName(t *Tab, p *PaneTab) string {
	switch p.Kind {
	case PaneShell:
		name := "terminal"
		if p.N > 1 {
			name += " " + strconv.Itoa(p.N)
		}
		if p.Shell != nil {
			if title := ShellTitle(p.Shell.Title(), t.Dir); title != "" {
				name += ": " + ansi.Truncate(title, 24, "…")
			}
		}
		return name
	case PaneReview:
		if p.A == nil && p.Tester {
			return "tester…"
		}
		if p.A == nil {
			return "review of " + m.AgentLabel(t, p.Of) + "…"
		}
		name := string(p.A.Agent)
		if p.Of.Review != nil {
			name = p.Of.Review.Name(p.A) // two of a kind, told apart
		}
		return name + " reviews " + m.AgentLabel(t, p.Of)
	case PaneView:
		name := "changes"
		if p.Screen == ViewPlugins {
			name = "plugins"
		}
		if p.N > 1 {
			name += " " + strconv.Itoa(p.N)
		}
		return name
	}
	if p.A != nil && p.A.Tester {
		return m.AgentLabel(t, p.A) + " · tester"
	}
	return m.AgentLabel(t, p.A)
}

// AgentName is how a notification names agent a: its tab's name, and
// which of its agents it is when not the tab's own.
func (m *Core) AgentName(a *Tab) string {
	o := a.Owner()
	if o == a {
		return a.Name
	}
	if p := a.PaneOf(); p != nil {
		return o.Name + " · " + m.PaneName(o, p)
	}
	return o.Name + " · " + string(a.Agent)
}

// DropPane takes p out of t's panes, but for t's own, and tells the client.
func (m *Core) DropPane(t *Tab, p *PaneTab) {
	ps := t.Panes()
	i := slices.Index(ps, p)
	if i < 0 || p == t.OwnPane() {
		return
	}
	t.PaneList = slices.Delete(ps, i, i+1)
	if p.A != nil {
		// What it used stays the tab's.
		n := len(t.Past)
		m.endSessions(p.A)
		if len(t.Past) != n {
			m.SaveSession()
		}
	}
	m.Tell(PaneClosedMsg{T: m.Ref(t), P: m.PaneRef(p)})
}

// DropReviewPane takes reviewer r's pane out of its tab.
func (m *Core) DropReviewPane(r *Tab) {
	if p := r.PaneOf(); p != nil {
		m.DropPane(r.Owner(), p)
	}
}
