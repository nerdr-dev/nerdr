package core

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nerdr-dev/nerdr/internal/clean"
	"github.com/nerdr-dev/nerdr/internal/hooks"
	"github.com/nerdr-dev/nerdr/internal/state"
	"github.com/nerdr-dev/nerdr/internal/workspace"
)

// An agent can ask to have repositories added to its tab (`nerdr repo
// add`), as the user does with the tab's Repositories dialog: each gets a
// worktree on the tab's branch, in the tab's folder. It names them as
// nerdr found them, never by a path, and can only add: letting go of one
// deletes a worktree, which is the user's to do.
//
// The user is asked first, in the agent's tab, which is red until they
// answer. It widens what the agent works in, and for an agent in a
// sandbox what it reaches, so such an agent is never spared the question.
// One outside a sandbox may say the user asked not to be asked (NoAsk), as
// nerdr tab new makes a tab without asking. nerdr answers the command at
// once, and tells the agent how it went with a message: adding to a tab
// with one repository moves its worktree and starts its agents again, the
// one that asked too.

// RepoJSON is a repository as `nerdr repo list` prints it: one of the
// tab's, with its worktree and branch, or one that can be added, with
// where it is.
type RepoJSON struct {
	Name     string `json:"name"`
	InTab    bool   `json:"in_tab"`
	Path     string `json:"path,omitempty"`
	Worktree string `json:"worktree,omitempty"`
	Branch   string `json:"branch,omitempty"`
}

// ReposJSON are tab t's repositories, then those that can be added to it.
// An agent in a sandbox is told its own tab's alone, as with nerdr tabs.
func (m *Core) ReposJSON(t *Tab, confined bool) []RepoJSON {
	out := []RepoJSON{}
	have := map[string]bool{}
	for _, w := range t.Worktrees {
		have[filepath.Clean(w.Repo)] = true
		out = append(out, RepoJSON{Name: filepath.Base(w.Repo), InTab: true, Worktree: w.Path, Branch: w.Branch})
	}
	if confined {
		return out
	}
	all, _ := workspace.ScanAll(m.Root, m.Cfg.WorktreesDir, m.Cfg.RepoDirs)
	for _, r := range all {
		if !have[filepath.Clean(r.Path)] {
			out = append(out, RepoJSON{Name: r.Name, Path: r.Path})
		}
	}
	return out
}

// repoAsk is the repositories an agent asked to have added to its tab.
type repoAsk struct {
	from     *Tab
	repos    []workspace.Repo
	confined bool
	noAsk    bool
	// wts is the tab's worktrees as they were when it asked: the change
	// git was asked about is of them.
	wts []string
	// warned is whether the user said yes knowing an agent runs in a
	// sandbox in the tab.
	warned bool
}

// names are the repositories asked for, as words.
func (a *repoAsk) names() string {
	var names []string
	for _, r := range a.repos {
		names = append(names, clean.Line(r.Name))
	}
	return strings.Join(names, ", ")
}

// repoAddPlanned is what git said of a repoAsk: the change, or why it
// cannot be made.
type repoAddPlanned struct {
	ask    *repoAsk
	change RepoChange
	err    error
}

// worktreePaths are t's worktrees, by path.
func worktreePaths(t *Tab) []string {
	var out []string
	for _, w := range t.Worktrees {
		out = append(out, filepath.Clean(w.Path))
	}
	return out
}

// reposToAdd are the repositories named, among those nerdr finds and t
// does not have. A name two of them have is refused: the user would say
// yes to a name, not knowing which. An agent in a sandbox is not told
// which others there are.
func (m *Core) reposToAdd(t *Tab, names []string, confined bool) ([]workspace.Repo, error) {
	have := map[string]bool{}
	for _, w := range t.Worktrees {
		if slices.Contains(names, filepath.Base(w.Repo)) {
			return nil, fmt.Errorf("%s is one of this tab's repositories already: its worktree is %s", filepath.Base(w.Repo), w.Path)
		}
		have[filepath.Clean(w.Repo)] = true
	}
	all, _ := workspace.ScanAll(m.Root, m.Cfg.WorktreesDir, m.Cfg.RepoDirs)
	var out []workspace.Repo
	for _, name := range names {
		var found []workspace.Repo
		for _, r := range all {
			if r.Name == name && !have[filepath.Clean(r.Path)] {
				found = append(found, r)
			}
		}
		if len(found) == 1 {
			out = append(out, found[0])
			continue
		}
		if len(found) > 1 {
			if confined {
				return nil, fmt.Errorf("more than one repository is named %q: ask the user to add the one you need", name)
			}
			var paths []string
			for _, r := range found {
				paths = append(paths, r.Path)
			}
			return nil, fmt.Errorf("more than one repository is named %q (%s): nerdr adds one by its name alone, so ask the user to add the one you need",
				name, strings.Join(paths, ", "))
		}
		if confined {
			return nil, fmt.Errorf("there is no repository %q to add", name)
		}
		var there []string
		for _, r := range all {
			if !have[filepath.Clean(r.Path)] {
				there = append(there, r.Name)
			}
		}
		return nil, fmt.Errorf("there is no repository %q to add; those there are: %s", name, strings.Join(there, ", "))
	}
	return out, nil
}

// OnRepoAdd takes an agent's asking for repositories in its tab (`nerdr
// repo add`): git is asked what adding them would do, then the user
// whether to, unless the agent is outside a sandbox and says they asked
// not to be.
func (m *Core) OnRepoAdd(r hooks.Report) Cmd {
	reply := Answerer(r)
	from := m.AgentByHook(r.Pane)
	if from == nil {
		reply(hooks.Answer{Err: "this agent is not in a nerdr tab nerdr knows"})
		return nil
	}
	if from.ReviewOf != nil {
		reply(hooks.Answer{Err: "a reviewer does not change the tab's repositories"})
		return nil
	}
	o := from.Owner()
	confined := m.Confined(r, from)
	if why := m.ReposOff(o); why != "" {
		reply(hooks.Answer{Err: "the tab's repositories cannot be changed now: " + why})
		return nil
	}
	if r.NoAsk && (confined || m.TabSandboxed(o)) {
		reply(hooks.Answer{Err: "an agent runs in a sandbox in this tab: the user is asked about every repository added to it. Ask again without --no-ask"})
		return nil
	}
	if slices.ContainsFunc(m.repoAsks, func(a *repoAsk) bool { return a.from.Owner() == o }) {
		reply(hooks.Answer{Err: "repositories are already being asked for in this tab: wait for the message saying how that went"})
		return nil
	}
	repos, err := m.reposToAdd(o, r.Repos, confined)
	if err != nil {
		reply(hooks.Answer{Err: err.Error()})
		return nil
	}
	a := &repoAsk{from: from, repos: repos, confined: confined, noAsk: r.NoAsk, wts: worktreePaths(o)}
	m.repoAsks = append(m.repoAsks, a)
	nest := len(o.Worktrees) == 1 && SamePath(o.Worktrees[0].Path, o.Dir)
	text := fmt.Sprintf("nerdr asks the user whether to add %s to this tab. You get a message when it is there, or when they say no: "+
		"wait for it, and do not ask again meanwhile.", a.names())
	if a.noAsk {
		text = fmt.Sprintf("nerdr is adding %s to this tab; you get a message when it is there, or why it is not.", a.names())
	}
	if nest {
		text += " This tab has one repository, so its worktree first moves into a folder of its own under " + o.Dir +
			", and you are started again on your conversation: end your turn once you have what you are in the middle of saved."
	}
	reply(hooks.Answer{Text: text})
	dir, branch := o.Dir, o.Worktrees[0].Branch
	return func() Event {
		plan, err := workspace.PlanAdd(dir, branch, repos)
		// An unpinned base is one the asking agent could have moved.
		plan.Sandboxed = confined
		return repoAddPlanned{ask: a, change: RepoChange{Add: plan, Nest: nest}, err: err}
	}
}

// startsBeside reports whether an agent of from's tab other than from is
// being started: it has no program yet, and one may be on its way (see
// Spawn).
func (m *Core) startsBeside(from *Tab) bool {
	for _, a := range from.Owner().AgentsIn() {
		if a != from && a.Pane == nil && a.Light == StStarting {
			return true
		}
	}
	return false
}

// repoAskGone reports whether the agent that asked for a is no longer
// there to add repositories for.
func (m *Core) repoAskGone(a *repoAsk) bool {
	return !slices.Contains(m.AllAgents(), a.from) || m.TabIndex(a.from.Owner()) < 0 || a.from.Light == StExited
}

// dropRepoAsk takes a out of those waiting: its tab can ask again.
func (m *Core) dropRepoAsk(a *repoAsk) {
	m.repoAsks = slices.DeleteFunc(m.repoAsks, func(x *repoAsk) bool { return x == a })
}

// tellRepoAsk tells the agent that asked for a how it went.
func (m *Core) tellRepoAsk(a *repoAsk, text string) {
	m.AddMessageFrom(a.from, state.ByNerdr, text, true, a.confined)
}

// onRepoAddPlanned asks the user about a change git has been asked about,
// or makes it without, for an agent that said they asked not to be.
func (m *Core) onRepoAddPlanned(ev repoAddPlanned) Cmd {
	a := ev.ask
	if m.repoAskGone(a) {
		m.dropRepoAsk(a)
		return nil
	}
	o := a.from.Owner()
	if ev.err != nil {
		m.dropRepoAsk(a)
		m.tellRepoAsk(a, fmt.Sprintf("nerdr could not add %s to this tab: %s. The tab's repositories are as they were.", a.names(), ev.err))
		return nil
	}
	if a.noAsk {
		if !m.sandboxedAdd(a) {
			m.Toast(fmt.Sprintf("%s: %s adds %s, without asking you, as it says you asked", o.Name, m.AgentLabel(o, a.from), a.names()))
		}
		return m.addAsked(a, ev.change)
	}
	return m.askRepoAdd(a, ev.change)
}

// sandboxedAdd reports whether what a asks for would be reached by an
// agent in a sandbox: its own, or another that runs, ran or is being
// started in its tab.
func (m *Core) sandboxedAdd(a *repoAsk) bool {
	return a.confined || m.TabSandboxed(a.from.Owner())
}

// askRepoAdd asks the user whether to make change c for a, saying so when
// an agent in a sandbox would reach what is added.
func (m *Core) askRepoAdd(a *repoAsk, c RepoChange) Cmd {
	a.warned = m.sandboxedAdd(a)
	q := &Question{Kind: AskRepoAdd, A: m.Ref(a.from), Change: &c, Confined: a.warned, add: a}
	a.from.AsksRepos = a.names()
	a.from.SetStatus(StBlocked)
	return m.Ask(q, func(answer string) Cmd {
		a.from.AsksRepos = ""
		if m.repoAskGone(a) {
			m.dropRepoAsk(a)
			return nil
		}
		if answer != AnswerAllowed {
			m.dropRepoAsk(a)
			m.tellRepoAsk(a, fmt.Sprintf("The user said no to adding %s to this tab. Do not ask for it again unless they ask you to.", a.names()))
			return nil
		}
		return m.addAsked(a, c)
	})
}

// addAsked makes change c for a, the user having said yes or not being
// asked, once they have allowed the new repositories' setup. A tab whose
// repositories changed while they were asked is left as it is: git was
// asked about the ones it had.
//
// An agent may have started in a sandbox in the tab while git or the user
// was asked. What is added is then one more place it reaches, which the
// user has not said yes to: an agent that was not to ask is refused, and
// a yes given without that warning is asked for again, with it.
func (m *Core) addAsked(a *repoAsk, c RepoChange) Cmd {
	var paths []string
	for _, it := range c.Add.Items {
		paths = append(paths, it.Repo.Path)
	}
	return m.AskSetup(paths, func() Cmd {
		if m.repoAskGone(a) {
			m.dropRepoAsk(a)
			return nil
		}
		o := a.from.Owner()
		why := m.ReposOff(o)
		if why == "" && (!slices.Equal(a.wts, worktreePaths(o)) || o.Worktrees[0].Branch != c.Add.Branch) {
			// Its branch too: the new worktrees were planned on the one
			// it was on.
			why = "the tab's repositories or branch changed meanwhile"
		}
		if why == "" && c.Nest && m.startsBeside(a.from) {
			// Moving the worktree starts every agent of the tab again,
			// and one whose start is under way would then start twice.
			why = "another agent of the tab is being started, and adding moves the worktree they start in"
		}
		if why == "" && a.noAsk && m.sandboxedAdd(a) {
			why = "an agent runs in a sandbox in this tab now, and the user is asked about every repository added to such a tab"
		}
		if why != "" {
			m.dropRepoAsk(a)
			m.tellRepoAsk(a, fmt.Sprintf("nerdr could not add %s to this tab: %s. Ask again if you still need it.", a.names(), why))
			return nil
		}
		if m.sandboxedAdd(a) && !a.warned {
			return m.askRepoAdd(a, c)
		}
		m.dropRepoAsk(a)
		return m.changeRepos(o, c, a.from)
	})
}
