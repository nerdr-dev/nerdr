package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/hooks"
	"github.com/nerdr-dev/nerdr/internal/state"
	"github.com/nerdr-dev/nerdr/internal/workspace"
)

// oneRepoTab is a core whose first tab has a worktree of repository a on
// branch feat, with a repository b beside a for it to ask for.
func oneRepoTab(t *testing.T) (m *Core, tb *Tab, b workspace.Repo) {
	t.Helper()
	m = restored(t)
	tb = m.Tabs[0]
	root := t.TempDir()
	a := gitRepo(t, root, "a")
	b = gitRepo(t, root, "b")
	plan, err := workspace.MakePlan(filepath.Join(root, "worktrees"), "feat", []workspace.Repo{a})
	if err != nil {
		t.Fatal(err)
	}
	wts, err := plan.Execute()
	if err != nil {
		t.Fatal(err)
	}
	m.Root, tb.Dir, tb.Worktrees = root, plan.Dir, wts
	return m, tb, b
}

// allowSetup gives repository b a setup that leaves a file setup-ran in
// the worktree, allowed by the user.
func allowSetup(t *testing.T, b workspace.Repo) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(b.Path, workspace.RepoConfigFile), []byte("setup = \"touch setup-ran\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	conf, err := workspace.LoadRepoConfig(b.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := workspace.Allow(SetupAllowedFile(), b.Path, conf); err != nil {
		t.Fatal(err)
	}
}

// askCore sends report r from agent a, and returns nerdr's answer and the
// command the report gave.
func askCore(m *Core, a *Tab, r hooks.Report) (hooks.Answer, Cmd) {
	reply := make(chan hooks.Answer, 1)
	r.Pane, r.Reply = a.HookKey(), reply
	cmd := m.OnReport(r)
	return <-reply, cmd
}

// planned has git asked about what an agent asked for, and core told.
func planned(t *testing.T, m *Core, cmd Cmd) Cmd {
	t.Helper()
	if cmd == nil {
		t.Fatal("git is not asked")
	}
	next, _ := m.Handle(cmd())
	return next
}

// TestAgentAsksForARepo covers nerdr repo add: the user is asked, a no is
// told the agent, and a yes adds the repository, which the agent is told
// as what it asked for.
func TestAgentAsksForARepo(t *testing.T) {
	m, tb, b := oneRepoTab(t)
	add := hooks.Report{Method: hooks.Repos, Repos: []string{"b"}}

	if a, _ := askCore(m, tb, hooks.Report{Method: hooks.Repos, Repos: []string{"nope"}}); !strings.Contains(a.Err, "those there are: b") {
		t.Fatalf("an unknown repository: %+v", a)
	}
	if a, _ := askCore(m, tb, hooks.Report{Method: hooks.Repos, Repos: []string{"a"}}); !strings.Contains(a.Err, "already") {
		t.Fatalf("one the tab has: %+v", a)
	}
	a, _ := askCore(m, tb, hooks.Report{Method: hooks.Query, What: hooks.QueryRepos})
	var list []RepoJSON
	if err := json.Unmarshal([]byte(a.Text), &list); err != nil || len(list) != 2 || !list[0].InTab || list[1].Name != "b" || list[1].InTab {
		t.Fatalf("repo list %q %v", a.Text, err)
	}

	a, cmd := askCore(m, tb, add)
	if a.Err != "" || !strings.Contains(a.Text, "asks the user") || !strings.Contains(a.Text, "started again") {
		t.Fatalf("answer %+v", a)
	}
	if again, _ := askCore(m, tb, add); !strings.Contains(again.Err, "already being asked") {
		t.Fatalf("asked twice: %+v", again)
	}
	planned(t, m, cmd)
	if len(m.Asking) != 1 || m.Asking[0].Kind != AskRepoAdd || tb.AsksRepos != "b" || tb.Light != StBlocked {
		t.Fatalf("not asked: %+v, AsksRepos %q, light %v", m.Asking, tb.AsksRepos, tb.Light)
	}
	if q := m.Asking[0]; q.Confined || !q.Change.Nest || len(q.Change.Add.Items) != 1 || q.Change.Add.Items[0].Repo.Path != b.Path {
		t.Fatalf("question %+v", q.Change)
	}
	if j := m.apiQuestion(m.Asking[0]); j.Kind != "repo_add" || len(j.Repos) != 1 || !strings.Contains(j.Text, "b added") {
		t.Fatalf("API question %+v", j)
	}
	if len(tb.Worktrees) != 1 {
		t.Fatal("added before the user answered")
	}

	m.Answer(m.Asking[0].ID, RunDeclined)
	if tb.AsksRepos != "" || len(tb.Messages) != 1 || !strings.Contains(tb.Messages[0].Text, "said no to adding b") {
		t.Fatalf("a no: %+v", tb.Messages)
	}
	if _, err := os.Stat(filepath.Join(tb.Dir, "b")); !os.IsNotExist(err) {
		t.Fatalf("a no made the worktree: %v", err)
	}

	_, cmd = askCore(m, tb, add)
	planned(t, m, cmd)
	change := m.Answer(m.Asking[0].ID, AnswerAllowed)
	if change == nil || !tb.ReposBusy {
		t.Fatal("a yes changes nothing")
	}
	msg := change().(ReposChangedMsg)
	if msg.Err != nil {
		t.Fatal(msg.Err)
	}
	m.Handle(msg)
	if len(tb.Worktrees) != 2 || tb.Worktrees[1].Path != filepath.Join(tb.Dir, "b") || tb.Worktrees[1].Branch != "feat" {
		t.Fatalf("worktrees %+v", tb.Worktrees)
	}
	last := tb.Messages[len(tb.Messages)-1].Text
	if !strings.Contains(last, "as you asked") || !strings.Contains(last, "Added b") || !strings.Contains(last, "Go on with") {
		t.Fatalf("the agent is told: %q", last)
	}
	if len(m.repoAsks) != 0 {
		t.Fatalf("still asking: %+v", m.repoAsks)
	}
}

// TestRepoAddWithoutAsking covers --no-ask: an agent outside a sandbox
// has the repository added without a question, its setup run as the user
// allowed it.
func TestRepoAddWithoutAsking(t *testing.T) {
	m, tb, b := oneRepoTab(t)
	allowSetup(t, b)
	a, cmd := askCore(m, tb, hooks.Report{Method: hooks.Repos, Repos: []string{"b"}, NoAsk: true})
	if a.Err != "" || !strings.Contains(a.Text, "is adding b") {
		t.Fatalf("answer %+v", a)
	}
	change := planned(t, m, cmd)
	if len(m.Asking) != 0 || change == nil {
		t.Fatalf("asked anyway: %+v", m.Asking)
	}
	msg := change().(ReposChangedMsg)
	if msg.Err != nil || len(msg.Added) != 1 {
		t.Fatalf("added %+v, %v", msg.Added, msg.Err)
	}
	if _, err := os.Stat(filepath.Join(tb.Dir, "b", "setup-ran")); err != nil {
		t.Fatalf("the setup allowed did not run: %v (%q)", err, msg.Warnings)
	}
}

// TestRepoAddInASandbox covers an agent in a sandbox: it is not told of
// other repositories, is never spared the question, which says it is in
// one, and what is added gets the tab's sandbox history and no setup.
func TestRepoAddInASandbox(t *testing.T) {
	m, tb, b := oneRepoTab(t)
	tb.InSandbox = true
	allowSetup(t, b)

	a, _ := askCore(m, tb, hooks.Report{Method: hooks.Query, What: hooks.QueryRepos})
	if strings.Contains(a.Text, `"b"`) || !strings.Contains(a.Text, `"a"`) {
		t.Fatalf("repo list in a sandbox: %s", a.Text)
	}
	if a, _ := askCore(m, tb, hooks.Report{Method: hooks.Repos, Repos: []string{"nope"}}); a.Err == "" || strings.Contains(a.Err, "those there are") {
		t.Fatalf("an unknown repository: %+v", a)
	}
	if a, _ := askCore(m, tb, hooks.Report{Method: hooks.Repos, Repos: []string{"b"}, NoAsk: true}); !strings.Contains(a.Err, "sandbox") {
		t.Fatalf("--no-ask in a sandbox: %+v", a)
	}
	_, cmd := askCore(m, tb, hooks.Report{Method: hooks.Repos, Repos: []string{"b"}})
	planned(t, m, cmd)
	if len(m.Asking) != 1 || !m.Asking[0].Confined || !m.Asking[0].Change.Add.Sandboxed {
		t.Fatalf("question %+v", m.Asking)
	}
	msg := m.Answer(m.Asking[0].ID, AnswerAllowed)().(ReposChangedMsg)
	if msg.Err != nil {
		t.Fatal(msg.Err)
	}
	if _, err := os.Stat(filepath.Join(tb.Dir, "b", "setup-ran")); !os.IsNotExist(err) {
		t.Fatalf("setup ran outside the sandbox: %v", err)
	}
	if !strings.Contains(strings.Join(msg.Warnings, "\n"), "setup not run") {
		t.Fatalf("warnings %q", msg.Warnings)
	}
	m.Handle(msg)
	if !m.SandboxedRepos[b.Path] {
		t.Fatalf("b has no sandbox history: %v", m.SandboxedRepos)
	}
}

// TestRepoAddTabChangedMeanwhile covers the tab's repositories changing
// while the user is asked: nothing is added, and the agent is told.
func TestRepoAddTabChangedMeanwhile(t *testing.T) {
	m, tb, _ := oneRepoTab(t)
	_, cmd := askCore(m, tb, hooks.Report{Method: hooks.Repos, Repos: []string{"b"}})
	planned(t, m, cmd)
	tb.Worktrees = append(tb.Worktrees, workspace.Worktree{Repo: "/r/lib", Path: "/w/x/lib", Branch: "feat"})
	if change := m.Answer(m.Asking[0].ID, AnswerAllowed); change != nil || tb.ReposBusy {
		t.Fatal("changed a tab git was not asked about")
	}
	if last := tb.Messages[len(tb.Messages)-1].Text; !strings.Contains(last, "changed meanwhile") {
		t.Fatalf("the agent is told: %q", last)
	}

	// Its branch alone changed: the worktree planned is on the old one.
	m, tb, _ = oneRepoTab(t)
	_, cmd = askCore(m, tb, hooks.Report{Method: hooks.Repos, Repos: []string{"b"}})
	planned(t, m, cmd)
	tb.Worktrees[0].Branch = "other"
	if change := m.Answer(m.Asking[0].ID, AnswerAllowed); change != nil || tb.ReposBusy {
		t.Fatal("added on the branch the tab was on before")
	}
	if last := tb.Messages[len(tb.Messages)-1].Text; !strings.Contains(last, "branch changed meanwhile") {
		t.Fatalf("the agent is told: %q", last)
	}
}

// TestRepoAddSandboxedAgentStarting covers an agent of a sandboxed kind
// that is still being started in the tab, not yet marked as in its
// sandbox: the tab counts as one with a sandbox, for --no-ask, for the
// question, and for the setup, which is left alone.
func TestRepoAddSandboxedAgentStarting(t *testing.T) {
	m, tb, b := oneRepoTab(t)
	allowSetup(t, b)
	starting := &Tab{AgentState: Agent{Tab: state.Tab{ID: "x", Name: tb.Name, Dir: tb.Dir, Agent: "codex", Worktrees: tb.Worktrees, Num: 2}, Light: StStarting}, PartOf: tb}
	tb.PaneList = append(tb.Panes(), &PaneTab{Kind: PaneAgent, A: starting})
	m.Cfg.Agents = map[agents.Kind]agents.Spec{"codex": {Sandboxed: true}}
	if tb.HasSandboxed() || !m.TabSandboxed(tb) {
		t.Fatal("the agent being started does not count")
	}
	if a, _ := askCore(m, tb, hooks.Report{Method: hooks.Repos, Repos: []string{"b"}, NoAsk: true}); !strings.Contains(a.Err, "sandbox") {
		t.Fatalf("--no-ask: %+v", a)
	}
	_, cmd := askCore(m, tb, hooks.Report{Method: hooks.Repos, Repos: []string{"b"}})
	planned(t, m, cmd)
	if !m.Asking[0].Confined {
		t.Fatal("the question does not warn of the sandbox")
	}
	// Its start is under way, and adding to a tab with one repository
	// starts every agent again: not while it is.
	if change := m.Answer(m.Asking[0].ID, AnswerAllowed); change != nil || tb.ReposBusy {
		t.Fatal("the worktree is moved under an agent being started")
	}
	if last := tb.Messages[len(tb.Messages)-1].Text; !strings.Contains(last, "being started") || len(m.repoAsks) != 0 {
		t.Fatalf("the agent is told: %q", last)
	}

	// Not started after all, it is still of a kind that runs in a sandbox.
	starting.Light = StExited
	_, cmd = askCore(m, tb, hooks.Report{Method: hooks.Repos, Repos: []string{"b"}})
	planned(t, m, cmd)
	msg := m.Answer(m.Asking[0].ID, AnswerAllowed)().(ReposChangedMsg)
	if msg.Err != nil {
		t.Fatal(msg.Err)
	}
	if _, err := os.Stat(filepath.Join(tb.Dir, "b", "setup-ran")); !os.IsNotExist(err) {
		t.Fatalf("setup ran outside the sandbox: %v", err)
	}
}

// TestRepoAddSandboxStartsMeanwhile covers an agent starting in a sandbox
// in the tab while git or the user is asked: an agent that was not to ask
// is refused, and a yes given without the warning is asked for again,
// with it, before anything is added.
func TestRepoAddSandboxStartsMeanwhile(t *testing.T) {
	m, tb, _ := oneRepoTab(t)
	_, cmd := askCore(m, tb, hooks.Report{Method: hooks.Repos, Repos: []string{"b"}, NoAsk: true})
	tb.Sandboxed = true
	if change := planned(t, m, cmd); change != nil || tb.ReposBusy || len(m.Asking) != 0 {
		t.Fatal("added without asking in a tab with a sandbox")
	}
	if last := tb.Messages[len(tb.Messages)-1].Text; !strings.Contains(last, "sandbox") {
		t.Fatalf("the agent is told: %q", last)
	}
	if len(m.repoAsks) != 0 {
		t.Fatal("the tab cannot ask again")
	}

	m, tb, _ = oneRepoTab(t)
	_, cmd = askCore(m, tb, hooks.Report{Method: hooks.Repos, Repos: []string{"b"}})
	planned(t, m, cmd)
	first := m.Asking[0]
	if first.Confined {
		t.Fatal("warned of a sandbox there is none of")
	}
	tb.Sandboxed = true
	m.Answer(first.ID, AnswerAllowed)
	if tb.ReposBusy || len(m.Asking) != 1 || m.Asking[0].ID == first.ID || !m.Asking[0].Confined || tb.AsksRepos != "b" {
		t.Fatalf("not asked again with the warning: busy %v, asking %+v", tb.ReposBusy, m.Asking)
	}
	if change := m.Answer(m.Asking[0].ID, AnswerAllowed); change == nil || !tb.ReposBusy {
		t.Fatal("the second yes changes nothing")
	}
}

// TestRepoAddAmbiguousName covers two repositories of one name, in
// different folders: neither is added by that name, and the list says
// where each is.
func TestRepoAddAmbiguousName(t *testing.T) {
	m, tb, _ := oneRepoTab(t)
	other := t.TempDir()
	twin := gitRepo(t, other, "b")
	m.Cfg.RepoDirs = []string{other}
	a, cmd := askCore(m, tb, hooks.Report{Method: hooks.Repos, Repos: []string{"b"}})
	if cmd != nil || !strings.Contains(a.Err, "more than one") || !strings.Contains(a.Err, twin.Path) {
		t.Fatalf("answer %+v", a)
	}
	a, _ = askCore(m, tb, hooks.Report{Method: hooks.Query, What: hooks.QueryRepos})
	if !strings.Contains(a.Text, twin.Path) || !strings.Contains(a.Text, filepath.Join(m.Root, "b")) {
		t.Fatalf("the list does not tell them apart: %s", a.Text)
	}
	tb.InSandbox = true
	if a, _ := askCore(m, tb, hooks.Report{Method: hooks.Repos, Repos: []string{"b"}}); !strings.Contains(a.Err, "more than one") || strings.Contains(a.Err, twin.Path) {
		t.Fatalf("in a sandbox: %+v", a)
	}
}
