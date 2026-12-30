package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/schedule"
	"github.com/nerdr-dev/nerdr/internal/workspace"
)

// TestScheduledTasksDialog: ctrl+q z lists the scheduled tasks; n adds
// one in the tab's repository, refusing a time it cannot read; space
// pauses it, enter changes it, and x deletes it once confirmed.
func TestScheduledTasksDialog(t *testing.T) {
	m := testModel(t)
	c := &m.home().Core
	c.Agents, c.AgentsAt = []agents.Kind{agents.Claude, agents.Codex}, time.Now()
	press := func(keys ...string) {
		for _, k := range keys {
			m.handleKey(keyMsg(k))
		}
	}
	typeIn := func(s string) {
		for _, r := range s {
			press(string(r))
		}
	}
	shows := func(want ...string) {
		t.Helper()
		view := ansi.Strip(m.View().Content)
		for _, w := range want {
			if !strings.Contains(view, w) {
				t.Fatalf("no %q on the screen:\n%s", w, view)
			}
		}
	}
	m.runCommand("z")
	shows("Scheduled tasks", "None yet")
	press("n")
	typeIn("Update dependencies")
	press("tab")
	typeIn("onsdag 10:00")
	press("enter")
	if shows("New scheduled task", `cannot read "onsdag"`); len(c.Schedules) != 0 {
		t.Fatalf("saved %+v", c.Schedules)
	}
	// Core, not the form, says a date has been, and the form stays.
	press("esc", "n")
	typeIn("Update dependencies")
	press("tab")
	typeIn("2020-01-01 10:00")
	press("enter")
	if shows("New scheduled task", "2020-01-01 10:00 has been"); len(c.Schedules) != 0 {
		t.Fatalf("saved %+v", c.Schedules)
	}
	press("esc", "n")
	typeIn("Update dependencies")
	press("tab")
	typeIn("wed 10:00")
	press("tab", "tab", "right", "right", "enter")
	if len(c.Schedules) != 1 {
		t.Fatalf("not saved:\n%s", ansi.Strip(m.View().Content))
	}
	s := c.Schedules[0]
	if s.When != "Wed 10:00" || s.Agent != "codex" || len(s.Repos) != 1 || s.Repos[0].Path != "/r/app" {
		t.Fatalf("saved %+v", s)
	}
	shows("Update dependencies", "Wed 10:00 · app", "next Wed")
	press("space")
	if shows("paused"); !c.Schedules[0].Paused {
		t.Fatal("not paused")
	}
	press("enter")
	shows("Change scheduled task")
	typeIn("!")
	press("enter")
	if got := c.Schedules[0]; got.Task != "Update dependencies!" || got.ID != s.ID || !got.Paused {
		t.Fatalf("changed to %+v", got)
	}
	press("x", "enter")
	if len(c.Schedules) != 1 {
		t.Fatal("enter deleted it")
	}
	press("x", "y")
	if shows("None yet"); len(c.Schedules) != 0 {
		t.Fatal("not deleted")
	}
}

// TestScheduledTaskAsksOfSetup: with a .nerdr.toml not allowed yet, saving
// a task asks about it, and either answer leads to the list with the task.
func TestScheduledTaskAsksOfSetup(t *testing.T) {
	for _, answer := range []string{"y", "n"} {
		m := testModel(t)
		t.Setenv("XDG_STATE_HOME", t.TempDir())
		repo := t.TempDir()
		if err := os.WriteFile(filepath.Join(repo, workspace.RepoConfigFile), []byte(`setup = "make deps"`), 0o644); err != nil {
			t.Fatal(err)
		}
		m.Cur().Worktrees[0].Repo = repo
		c := &m.home().Core
		c.Agents, c.AgentsAt = []agents.Kind{agents.Claude}, time.Now()
		m.runCommand("z")
		m.handleKey(keyMsg("n"))
		for _, r := range "tidy" {
			m.handleKey(keyMsg(string(r)))
		}
		m.handleKey(keyMsg("tab"))
		for _, r := range "wed 10:00" {
			m.handleKey(keyMsg(string(r)))
		}
		m.handleKey(keyMsg("enter"))
		if view := ansi.Strip(m.View().Content); !strings.Contains(view, "make deps") {
			t.Fatalf("the setup is not asked about:\n%s", view)
		}
		m.handleKey(keyMsg(answer))
		if view := ansi.Strip(m.View().Content); !strings.Contains(view, "Scheduled tasks") || !strings.Contains(view, "Wed 10:00") {
			t.Fatalf("after %s:\n%s", answer, view)
		}
	}
}

// TestScheduleFormPicks: several repositories are picked from the list,
// and an agent with a model of its own and an effort that model takes.
func TestScheduleFormPicks(t *testing.T) {
	m := testModel(t)
	c := &m.home().Core
	c.Agents, c.AgentsAt = []agents.Kind{agents.Claude, agents.Codex, agents.OpenCode}, time.Now()
	c.Scan.Repos = []workspace.Repo{{Name: "api", Path: "/r/api"}, {Name: "app", Path: "/r/app"}, {Name: "web", Path: "/r/web"}, {Name: "web-old", Path: "/r/web-old"}}
	c.AgentModels = map[agents.Kind]core.ModelList{
		agents.Codex:    {At: time.Now(), Own: "gpt-a", Models: []agents.AgentModel{{ID: "gpt-a"}, {ID: "gpt-b"}}},
		agents.OpenCode: {At: time.Now(), Own: "x/a", Models: []agents.AgentModel{{ID: "x/a"}, {ID: "x/b"}}},
	}
	c.AgentEfforts = map[agents.Kind]core.EffortList{
		agents.Codex:    {At: time.Now(), By: map[string][]string{"gpt-a": {"low", "high"}, "gpt-b": {"low", "high", "ultra"}}},
		agents.OpenCode: {At: time.Now(), By: map[string][]string{"x/a": {"max"}, "x/b": {}}},
	}
	press := func(keys ...string) {
		for _, k := range keys {
			m.handleKey(keyMsg(k))
		}
	}
	typeIn := func(s string) {
		for _, r := range s {
			press(string(r))
		}
	}
	shows := func(want ...string) {
		t.Helper()
		view := ansi.Strip(m.View().Content)
		for _, w := range want {
			if !strings.Contains(view, w) {
				t.Fatalf("no %q on the screen:\n%s", w, view)
			}
		}
	}
	m.runCommand("z")
	press("n")
	typeIn("Tidy")
	press("tab")
	typeIn("daily 8:00,16:00; 2027-01-15 12:00")
	press("tab")
	shows("[ ] api", "[✓] app", "[ ] web")
	press(" ") // api, the first
	typeIn("web")
	press("enter") // web, not web-old
	shows("repos:  app, api, web")
	press("tab", "tab")
	shows("pick an agent first")
	press("shift+tab", "right", "right", "tab")
	shows("agent:  codex", "its own (gpt-a)", "gpt-b")
	typeIn("b")
	press("tab")
	shows("model:  gpt-b", "low, high, ultra")
	press("left")
	shows("effort: ultra")
	// The other model has no ultra; back at the first, it is there still.
	press("shift+tab", "backspace", "up")
	shows("model:  gpt-a", "effort: its own")
	press("down")
	shows("model:  gpt-b", "effort: ultra")
	press("enter")
	if len(c.Schedules) != 1 {
		t.Fatalf("not saved:\n%s", ansi.Strip(m.View().Content))
	}
	s := c.Schedules[0]
	if s.When != "daily 08:00,16:00; 2027-01-15 12:00" || s.Agent != "codex" || s.Model != "gpt-b" || s.Effort != "ultra" ||
		len(s.Repos) != 3 || s.Repos[1].Path != "/r/api" || s.Repos[2].Path != "/r/web" {
		t.Fatalf("saved %+v", s)
	}
	shows("codex gpt-b ultra")

	// Changed: opencode takes an effort only along with a model.
	press("enter", "tab", "tab", "backspace", "tab", "right", "tab", "tab")
	shows("repos:  app, api", "agent:  opencode", "pick a model first")
	press("shift+tab", "down", "tab", "right")
	shows("model:  x/a", "effort: max")
	press("enter")
	if s = c.Schedules[0]; s.Agent != "opencode" || s.Model != "x/a" || s.Effort != "max" || len(s.Repos) != 2 {
		t.Fatalf("changed to %+v", s)
	}

	// A repository there is none of is not left out unsaid.
	press("enter", "tab", "tab")
	typeIn("nope")
	press("tab", "enter")
	shows("there is no repository nope", "Change scheduled task")
	// It fits a small screen.
	press("ctrl+u")
	if v := m.dialog.view(m, 80, 24); strings.Count(v, "\n")+1 > 24 {
		t.Fatalf("too tall:\n%s", ansi.Strip(v))
	}
}

// TestScheduleFormTyped: what is typed to find a repository is not picked
// when it was used to take one away, by key or mouse, and a model typed is
// the one that is there in the end.
func TestScheduleFormTyped(t *testing.T) {
	m := testModel(t)
	c := &m.home().Core
	c.Agents, c.AgentsAt = []agents.Kind{agents.Gemini}, time.Now()
	c.Scan.Repos = []workspace.Repo{{Name: "app", Path: "/r/app"}, {Name: "web", Path: "/r/web"}, {Name: "web-old", Path: "/r/web-old"}}
	press := func(keys ...string) {
		for _, k := range keys {
			m.handleKey(keyMsg(k))
		}
	}
	names := func() string { return scheduleRepos(c.Schedules[len(c.Schedules)-1].Repos) }
	open := func() *scheduleForm {
		m.runCommand("z")
		press("n", "g", "o", "tab")
		for _, r := range "daily 10:00" {
			press(string(r))
		}
		press("tab")
		return m.dialog.(*scheduleForm)
	}
	open()
	press("w", "e", "b", "enter", "w", "e", "b", " ", "down", "tab", "enter") // web picked, and taken away
	if len(c.Schedules) != 1 || names() != "app" {
		t.Fatalf("saved %+v\n%s", c.Schedules, ansi.Strip(m.View().Content))
	}
	f := open()
	press("w", "e", "b")
	view := strings.Split(ansi.Strip(m.View().Content), "\n")
	y := slices.IndexFunc(view, func(l string) bool { return strings.Contains(l, "[ ] web-old") })
	if y < 0 {
		t.Fatalf("no web-old:\n%s", strings.Join(view, "\n"))
	}
	x := ansi.StringWidth(view[y][:strings.Index(view[y], "web-old")])
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	if scheduleRepos(f.repos) != "app, web-old" {
		t.Fatalf("a click picked %q", scheduleRepos(f.repos))
	}
	press("up", "enter")
	if len(c.Schedules) != 2 || names() != "app, web-old" {
		t.Fatalf("saved %+v", c.Schedules)
	}

	// gemini lists no models: one is typed, and corrected.
	f = open()
	press("tab", "right", "tab", "a", "b", "c", "backspace")
	if got := pickedModel(f); got != "ab" {
		t.Fatalf("corrected to %q", got)
	}
	press("backspace", "backspace")
	if got := pickedModel(f); got != "" {
		t.Fatalf("deleted, and %q is left", got)
	}
	press("a", "b", "enter")
	if len(c.Schedules) != 3 || c.Schedules[2].Model != "ab" {
		t.Fatalf("saved %+v", c.Schedules)
	}
}

func pickedModel(f *scheduleForm) string {
	model, _ := f.picked()
	return model
}

// TestScheduleFormListsLate: what is typed finds its model among those
// listed after it was typed, whether the field is left first or not.
func TestScheduleFormListsLate(t *testing.T) {
	for _, leave := range []string{"", "tab", "shift+tab|right|left"} {
		m := testModel(t)
		c := &m.home().Core
		c.Agents, c.AgentsAt = []agents.Kind{agents.Claude}, time.Now()
		c.AgentModels = map[agents.Kind]core.ModelList{agents.Claude: {Asking: true}}
		c.AgentEfforts = map[agents.Kind]core.EffortList{agents.Claude: {Asking: true}}
		press := func(s string) {
			for _, k := range strings.Split(s, "|") {
				m.handleKey(keyMsg(k))
			}
		}
		m.runCommand("z")
		press("n|g|o|tab|d|a|i|l|y| |9|:|0|0|tab|tab|right|tab|s|o|n|n|e|t| |5")
		if leave != "" {
			press(leave)
		}
		c.OnModels(core.ModelsMsg{Kind: agents.Claude, Models: []agents.AgentModel{{ID: "claude-opus-5"}, {ID: "claude-sonnet-5"}}})
		press("enter")
		if len(c.Schedules) != 1 || c.Schedules[0].Model != "claude-sonnet-5" {
			t.Fatalf("left by %q: saved %+v\n%s", leave, c.Schedules, ansi.Strip(m.View().Content))
		}
	}
}

// TestScheduleFormKeeps: changing a task's name alone keeps the rest: an
// effort of a model codex has not said of, and every one of many times.
func TestScheduleFormKeeps(t *testing.T) {
	m := testModel(t)
	c := &m.home().Core
	c.Agents, c.AgentsAt = []agents.Kind{agents.Codex}, time.Now()
	c.AgentModels = map[agents.Kind]core.ModelList{agents.Codex: {At: time.Now(), Models: []agents.AgentModel{{ID: "gpt-a"}}}}
	c.AgentEfforts = map[agents.Kind]core.EffortList{agents.Codex: {At: time.Now(), By: map[string][]string{"gpt-a": {"low"}}}}
	var when []string
	for d := range 10 {
		when = append(when, fmt.Sprintf("2099-01-%02d", d+1))
	}
	for h := range 20 {
		when = append(when, fmt.Sprintf("%02d:00", h))
	}
	spec, err := schedule.Parse(strings.Join(when, " "))
	if err != nil || len(spec.String()) <= 1000 {
		t.Fatalf("%q, %v", spec, err)
	}
	c.Schedules = []schedule.Schedule{{ID: "a", Name: "Tidy", Task: "go", When: spec.String(), Agent: "codex", Model: "mine", Effort: "high",
		Repos: []workspace.Repo{{Name: "app", Path: "/r/app"}}}}
	m.runCommand("z")
	for _, k := range []string{"enter", "tab", "tab", "tab", "tab", "tab", "tab", "!", "enter"} {
		m.handleKey(keyMsg(k))
	}
	if s := c.Schedules[0]; s.Name != "Tidy!" || s.Model != "mine" || s.Effort != "high" || s.When != spec.String() {
		t.Fatalf("changed to %+v\n%s", s, ansi.Strip(m.View().Content))
	}
}

// TestScheduleFormReposFoundLate: what is typed and not picked is, as the
// task is saved, the repository the cursor was on, though others are found
// and listed before it since; one the user has not seen is not picked.
func TestScheduleFormReposFoundLate(t *testing.T) {
	for _, c := range []struct {
		typed       string
		first, late []workspace.Repo
		want        string // "" for not saved
	}{
		{"api", []workspace.Repo{{Name: "api", Path: "/r/api"}}, []workspace.Repo{{Name: "a-api", Path: "/r/a-api"}, {Name: "api", Path: "/r/api"}}, "app, api"},
		{"we", []workspace.Repo{{Name: "web", Path: "/r/web"}}, []workspace.Repo{{Name: "a-web", Path: "/r/a-web"}, {Name: "web", Path: "/r/web"}}, "app, web"},
		{"api", nil, []workspace.Repo{{Name: "a-api", Path: "/r/a-api"}, {Name: "api", Path: "/r/api"}}, "app, api"},
		{"api", nil, []workspace.Repo{{Name: "a-api", Path: "/r/a-api"}}, ""},
		{"xy", []workspace.Repo{{Name: "xyz", Path: "/r/xyz"}}, []workspace.Repo{{Name: "axy", Path: "/r/axy"}}, ""},
	} {
		m := testModel(t)
		co := &m.home().Core
		co.Agents, co.AgentsAt = []agents.Kind{agents.Claude}, time.Now()
		co.Scan.Repos = c.first
		m.runCommand("z")
		keys := []string{"n", "g", "o", "tab"}
		for _, r := range "daily 9:00" {
			keys = append(keys, string(r))
		}
		keys = append(keys, "tab")
		for _, r := range c.typed {
			keys = append(keys, string(r))
		}
		for _, k := range append(keys, "tab") {
			m.handleKey(keyMsg(k))
		}
		co.Scan.Repos = c.late
		m.handleKey(keyMsg("enter"))
		got := ""
		if len(co.Schedules) > 0 {
			got = scheduleRepos(co.Schedules[0].Repos)
		} else if v := ansi.Strip(m.View().Content); !strings.Contains(v, "pick the repository meant by "+c.typed) {
			t.Errorf("%q: not said why:\n%s", c.typed, v)
		}
		if got != c.want {
			t.Errorf("%q: saved in %q, want %q", c.typed, got, c.want)
		}
	}
}

// TestScheduleFormRepoGone: with the repository the cursor was on gone from
// the list, another of the same name is not picked in its place unasked.
func TestScheduleFormRepoGone(t *testing.T) {
	m := testModel(t)
	c := &m.home().Core
	c.Agents, c.AgentsAt = []agents.Kind{agents.Claude}, time.Now()
	c.Scan.Repos = []workspace.Repo{{Name: "api", Path: "/a/api"}, {Name: "api", Path: "/b/api"}}
	press := func(s string) {
		for _, k := range strings.Split(s, "|") {
			m.handleKey(keyMsg(k))
		}
	}
	m.runCommand("z")
	press("n|g|o|tab|d|a|i|l|y| |9|:|0|0|tab|a|p|i|down|tab")
	c.Scan.Repos = c.Scan.Repos[:1]
	press("enter")
	if v := ansi.Strip(m.View().Content); len(c.Schedules) != 0 || !strings.Contains(v, "pick the repository meant by api") {
		t.Fatalf("saved %+v\n%s", c.Schedules, v)
	}
	press("enter|enter") // the one shown now
	if len(c.Schedules) != 1 || len(c.Schedules[0].Repos) != 2 || c.Schedules[0].Repos[1].Path != "/a/api" {
		t.Fatalf("saved %+v", c.Schedules)
	}
}
