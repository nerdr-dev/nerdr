package core

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/hooks"
	"github.com/nerdr-dev/nerdr/internal/schedule"
	"github.com/nerdr-dev/nerdr/internal/state"
	"github.com/nerdr-dev/nerdr/internal/workspace"
)

// scheduleCore is a core whose tab is in repository api, which has an
// origin, and that repository.
func scheduleCore(t *testing.T) (*Core, workspace.Repo) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	dir := t.TempDir()
	origin, repo := filepath.Join(dir, "origin.git"), filepath.Join(dir, "api")
	for _, args := range [][]string{
		{"init", "-q", "--bare", "-b", "main", origin},
		{"init", "-q", "-b", "main", repo},
		{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "first"},
		{"-C", repo, "remote", "add", "origin", origin},
		{"-C", repo, "push", "-q", "-u", "origin", "main"},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	m := paneCore(t)
	m.WtRoot = filepath.Join(dir, "worktrees")
	m.Tabs[0].Worktrees = []workspace.Worktree{{Repo: repo, Path: repo, Branch: "main"}}
	return m, workspace.Repo{Name: "api", Path: repo}
}

// tabMade runs cmd until it gives a tab made, or not.
func tabMade(cmd Cmd) *TabMadeMsg {
	if cmd == nil {
		return nil
	}
	switch ev := cmd().(type) {
	case TabMadeMsg:
		return &ev
	case BatchEvent:
		for _, c := range ev {
			if msg := tabMade(c); msg != nil {
				return msg
			}
		}
	}
	return nil
}

// TestScheduleRunsWhenDue: a task due makes a tab on a branch of its own,
// its agent given the task, once each time, and not before.
func TestScheduleRunsWhenDue(t *testing.T) {
	m, repo := scheduleCore(t)
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.Local) // a Friday
	s, err := m.putSchedule(schedule.Schedule{When: "every wednesday 10:00", Repos: []workspace.Repo{repo}, Task: "Update dependencies", Agent: "Codex"}, now)
	if err != nil {
		t.Fatal(err)
	}
	due := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	if !s.Next.Equal(due) || s.Name != "Update dependencies" || s.When != "Wed 10:00" {
		t.Fatalf("kept as %+v", s)
	}
	if cmd := m.TickSchedules(due.Add(-time.Second)); cmd != nil {
		t.Fatal("ran before it was due")
	}
	cmd := m.TickSchedules(due.Add(time.Second))
	if again := m.TickSchedules(due.Add(3 * time.Second)); again != nil {
		t.Fatal("ran twice")
	}
	msg := tabMade(cmd)
	if msg == nil || msg.Err != nil {
		t.Fatalf("made %+v", msg)
	}
	m.TabMade(*msg)
	tb := m.Tabs[len(m.Tabs)-1]
	if len(m.Tabs) != 2 || tb.Agent != agents.Codex || !strings.HasPrefix(tb.Worktrees[0].Branch, "update-dependencies-20261230-1000-") {
		t.Fatalf("tab %+v", tb.Tab)
	}
	if tb.Goal != "Update dependencies" && (len(tb.Messages) != 1 || tb.Messages[0].Text != "Update dependencies") {
		t.Fatalf("the task did not go to the agent: goal %q, messages %+v", tb.Goal, tb.Messages)
	}
	for _, q := range tb.Messages {
		if !q.Mine() {
			t.Fatalf("the user's scheduled task is kept as from %q", q.Sender())
		}
	}
	// Kept for a core started again, with its next time.
	sess, err := state.Load(m.Root)
	if err != nil || len(sess.Schedules) != 1 || !sess.Schedules[0].Next.Equal(due.AddDate(0, 0, 7)) || sess.Schedules[0].LastRun.IsZero() {
		t.Fatalf("saved %+v, %v", sess.Schedules, err)
	}
}

// TestScheduleLate: a task due while nerdr did not run runs when it does
// again, but not long after, when it says it was missed.
func TestScheduleLate(t *testing.T) {
	m, repo := scheduleCore(t)
	due := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	saved := schedule.Schedule{ID: "a", Name: "deps", When: "Wed 10:00", Repos: []workspace.Repo{repo}, Task: "go", Next: due}
	m.loadSchedules([]schedule.Schedule{saved}, nil, due.Add(2*time.Hour))
	if cmd := m.TickSchedules(due.Add(2 * time.Hour)); cmd == nil {
		t.Fatal("two hours late, it did not run")
	}
	m.loadSchedules([]schedule.Schedule{saved}, nil, due.Add(24*time.Hour))
	if cmd := m.TickSchedules(due.Add(24 * time.Hour)); cmd != nil {
		t.Fatal("a day late, it ran")
	}
	if s := m.Schedules[0]; !strings.Contains(s.LastErr, "missed Wed 30 Dec 10:00") || !s.Next.Equal(due.AddDate(0, 0, 7)) {
		t.Fatalf("after missing it: %+v", s)
	}
}

// TestScheduleOnce: a task with a date goes once it has run, and stays,
// saying why, when its tab was not made.
func TestScheduleOnce(t *testing.T) {
	m, repo := scheduleCore(t)
	due := time.Date(2027, 1, 15, 14, 0, 0, 0, time.Local)
	put := func(r workspace.Repo) {
		t.Helper()
		if _, err := m.putSchedule(schedule.Schedule{When: "2027-01-15 14:00", Repos: []workspace.Repo{r}, Task: "go"}, due.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	put(workspace.Repo{Name: "gone", Path: filepath.Join(t.TempDir(), "gone")})
	msg := tabMade(m.TickSchedules(due))
	if msg == nil || msg.Err == nil {
		t.Fatalf("made in no repository: %+v", msg)
	}
	m.TabMade(*msg)
	if len(m.Schedules) != 1 || m.Schedules[0].LastErr == "" || len(m.Tabs) != 1 {
		t.Fatalf("after failing: %+v", m.Schedules)
	}
	m.Schedules = nil
	put(repo)
	msg = tabMade(m.TickSchedules(due))
	if msg == nil || msg.Err != nil {
		t.Fatalf("made %+v", msg)
	}
	m.TabMade(*msg)
	if len(m.Schedules) != 0 || len(m.Tabs) != 2 {
		t.Fatalf("after running: %+v, %d tabs", m.Schedules, len(m.Tabs))
	}
}

// TestAgentSchedules: nerdr schedule adds, lists, pauses, resumes and
// removes, and refuses an agent in a sandbox.
func TestAgentSchedules(t *testing.T) {
	m, _ := scheduleCore(t)
	tb := m.Tabs[0]
	ask := func(r hooks.Report) hooks.Answer {
		reply := make(chan hooks.Answer, 1)
		r.Method, r.Pane, r.Reply = hooks.Schedule, tb.HookKey(), reply
		m.OnSchedule(r)
		return <-reply
	}
	add := hooks.Report{What: hooks.ScheduleAdd, When: "wed 10:00", Text: "Update dependencies"}
	for _, c := range []struct {
		change func(r *hooks.Report)
		want   string
	}{
		{func(r *hooks.Report) { r.When = "sometimes" }, "cannot read"},
		{func(r *hooks.Report) { r.When = "2020-01-01 10:00" }, "has been"},
		{func(r *hooks.Report) { r.Kind = "nope" }, `no agent "nope"`},
		{func(r *hooks.Report) { r.Repos = []string{"nope"} }, `no repository "nope"`},
	} {
		r := add
		c.change(&r)
		if a := ask(r); !strings.Contains(a.Err, c.want) {
			t.Errorf("%+v, want %q", a, c.want)
		}
	}
	if a := ask(add); a.Err != "" || len(m.Schedules) != 1 {
		t.Fatalf("add: %+v", a)
	}
	id := m.Schedules[0].ID
	if a := ask(hooks.Report{What: hooks.ScheduleList}); !strings.Contains(a.Text, id) || !strings.Contains(a.Text, `"api"`) {
		t.Fatalf("list: %+v", a)
	}
	if ask(hooks.Report{What: hooks.SchedulePause, Name: id}); !m.Schedules[0].Paused || m.Schedules[0].Due(time.Now().AddDate(1, 0, 0)) {
		t.Fatal("not paused")
	}
	if ask(hooks.Report{What: hooks.ScheduleResume, Name: id}); m.Schedules[0].Paused {
		t.Fatal("not resumed")
	}
	if a := ask(hooks.Report{What: hooks.ScheduleRemove, Name: "nope"}); a.Err == "" {
		t.Fatal("removed one there is not")
	}
	tb.InSandbox = true
	if a := ask(hooks.Report{What: hooks.ScheduleRemove, Name: id}); !strings.Contains(a.Err, "sandbox") || len(m.Schedules) != 1 {
		t.Fatalf("in a sandbox: %+v", a)
	}
	tb.InSandbox = false
	if a := ask(hooks.Report{What: hooks.ScheduleRemove, Name: id}); a.Err != "" || len(m.Schedules) != 0 {
		t.Fatalf("remove: %+v", a)
	}
}

// TestScheduleLateOfSeveral: of the times gone by while nerdr did not run,
// it runs for the latest, however old the first is.
func TestScheduleLateOfSeveral(t *testing.T) {
	m, repo := scheduleCore(t)
	mon := time.Date(2026, 12, 28, 10, 0, 0, 0, time.Local)
	now := mon.AddDate(0, 0, 1).Add(time.Hour)
	m.loadSchedules([]schedule.Schedule{{ID: "a", Name: "deps", When: "daily 10:00", Repos: []workspace.Repo{repo}, Task: "go", Next: mon}}, nil, now)
	if cmd := m.TickSchedules(now); cmd == nil || len(m.ScheduleRuns) != 1 {
		t.Fatalf("Tuesday's did not run: %+v", m.Schedules[0])
	}
	if want := mon.AddDate(0, 0, 2); !m.Schedules[0].Next.Equal(want) {
		t.Fatalf("next %v, want %v", m.Schedules[0].Next, want)
	}
}

// TestSchedulesOfOneName: two tasks of one name, due in the same minute,
// have a branch each, and each its own result, whichever comes first.
func TestSchedulesOfOneName(t *testing.T) {
	m, repo := scheduleCore(t)
	due := time.Date(2027, 1, 15, 14, 0, 0, 0, time.Local)
	for _, r := range []workspace.Repo{{Name: "gone", Path: filepath.Join(t.TempDir(), "gone")}, repo} {
		if _, err := m.putSchedule(schedule.Schedule{Name: "deps", When: "2027-01-15 14:00", Repos: []workspace.Repo{r}, Task: "go"}, due.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	first := m.Schedules[0].ID
	batch, ok := m.TickSchedules(due)().(BatchEvent)
	if !ok || len(batch) != 2 {
		t.Fatalf("ran %v", batch)
	}
	failed, made := tabMade(batch[0]), tabMade(batch[1])
	if failed.Err == nil || made.Err != nil || failed.Branch == made.Branch {
		t.Fatalf("results %+v and %+v", failed, made)
	}
	m.TabMade(*made)
	if len(m.Schedules) != 1 || m.Schedules[0].ID != first {
		t.Fatalf("after the second was made: %+v", m.Schedules)
	}
	m.TabMade(*failed)
	if len(m.Schedules) != 1 || m.Schedules[0].LastErr == "" || len(m.ScheduleRuns) != 0 {
		t.Fatalf("after the first failed: %+v, runs %+v", m.Schedules, m.ScheduleRuns)
	}
}

// TestScheduleCutShort: a core that ends while the tab of a run is being
// made says so when it starts again; one that ends after has the tab, and
// the task done is gone.
func TestScheduleCutShort(t *testing.T) {
	m, repo := scheduleCore(t)
	due := time.Date(2027, 1, 15, 14, 0, 0, 0, time.Local)
	if _, err := m.putSchedule(schedule.Schedule{When: "2027-01-15 14:00", Repos: []workspace.Repo{repo}, Task: "go"}, due.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	cmd := m.TickSchedules(due)
	again := func() *Core {
		t.Helper()
		sess, err := state.Load(m.Root)
		if err != nil {
			t.Fatal(err)
		}
		c := &Core{Client: NoClient{}, Root: m.Root, WtRoot: m.WtRoot}
		c.Restore(sess, due.Add(time.Minute))
		return c
	}
	c := again()
	if len(c.Schedules) != 1 || !strings.Contains(c.Schedules[0].LastErr, "nerdr stopped before") || len(c.ScheduleRuns) != 0 {
		t.Fatalf("cut short: %+v, runs %+v", c.Schedules, c.ScheduleRuns)
	}
	if c.TickSchedules(due.Add(time.Minute)) != nil {
		t.Fatal("ran again by itself")
	}
	run := m.ScheduleRuns[0]
	saved := m.Schedules[0]
	msg := tabMade(cmd)
	if msg == nil || msg.Err != nil {
		t.Fatalf("made %+v", msg)
	}
	m.TabMade(*msg)
	if c = again(); len(c.Schedules) != 0 || len(c.ScheduleRuns) != 0 || len(c.Tabs) != 2 {
		t.Fatalf("after it was made: %+v, runs %+v, %d tabs", c.Schedules, c.ScheduleRuns, len(c.Tabs))
	}
	// The tab there but the run still kept: it was made.
	if c.loadSchedules([]schedule.Schedule{saved}, []schedule.Run{run}, due); len(c.Schedules) != 0 {
		t.Fatalf("with its tab there: %+v", c.Schedules)
	}
}

// TestSchedulesKeepToTheTabLimit: a tab being made has its place under
// max_tabs, and gives it back when it is not made.
func TestSchedulesKeepToTheTabLimit(t *testing.T) {
	m, repo := scheduleCore(t)
	limit := 2
	m.Cfg.MaxTabs = &limit
	due := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	for range 2 {
		if _, err := m.putSchedule(schedule.Schedule{When: "wed 10:00", Repos: []workspace.Repo{repo}, Task: "go"}, due.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	m.TickSchedules(due)
	if len(m.ScheduleRuns) != 1 || !strings.Contains(m.Schedules[1].LastErr, "max_tabs") || !m.TabLimitReached() {
		t.Fatalf("runs %+v, schedules %+v", m.ScheduleRuns, m.Schedules)
	}
	m.TabMade(TabMadeMsg{Run: m.ScheduleRuns[0].ID, Err: errors.New("no")})
	if m.TabLimitReached() || m.Schedules[0].LastErr != "no" {
		t.Fatalf("the place is not given back: %+v", m.Schedules[0])
	}
}

// TestScheduleByCoresClock: whether a date has been is by the clock of
// core's machine.
func TestScheduleByCoresClock(t *testing.T) {
	m, repo := scheduleCore(t)
	s := schedule.Schedule{When: "2027-01-15 11:30", Repos: []workspace.Repo{repo}, Task: "go"}
	now := time.Date(2027, 1, 15, 11, 0, 0, 0, time.UTC)
	if _, err := m.putSchedule(s, now); err != nil {
		t.Errorf("at 11:00 in UTC: %v", err)
	}
	if _, err := m.putSchedule(s, now.In(time.FixedZone("CET", 3600))); err == nil {
		t.Error("at 12:00 in CET it was taken")
	}
}

// TestSchedulesNotSaved: with the session file not written, nothing is said
// to be kept, and nothing runs that would run again after a restart; it
// runs once the file can be written.
func TestSchedulesNotSaved(t *testing.T) {
	m, repo := scheduleCore(t)
	due := time.Date(2027, 1, 15, 14, 0, 0, 0, time.Local)
	s := schedule.Schedule{When: "2027-01-15 14:00", Repos: []workspace.Repo{repo}, Task: "go"}
	kept, err := m.putSchedule(s, due.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	good, file := os.Getenv("XDG_STATE_HOME"), filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", file)
	if _, err := m.putSchedule(s, due.Add(-time.Hour)); err == nil || len(m.Schedules) != 1 {
		t.Fatalf("one not saved was kept: %v, %+v", err, m.Schedules)
	}
	if _, err := m.pauseSchedule(kept.ID, true, due.Add(-time.Hour)); err == nil || m.Schedules[0].Paused {
		t.Fatalf("a pause not saved was kept: %v", err)
	}
	if err := m.deleteSchedule(kept.ID); err == nil || len(m.Schedules) != 1 {
		t.Fatalf("a delete not saved was kept: %v", err)
	}
	if cmd, err := m.runSchedule(kept.ID, due.Add(-time.Hour)); cmd != nil || err == nil || len(m.ScheduleRuns) != 0 {
		t.Fatalf("ran with nothing saved: %v", err)
	}
	for range 2 {
		cmd := m.TickSchedules(due)
		if cmd != nil || len(m.ScheduleRuns) != 0 || !m.Schedules[0].Next.Equal(due) || !strings.Contains(m.Schedules[0].LastErr, "could not save") {
			t.Fatalf("ran with nothing saved: %+v", m.Schedules[0])
		}
	}
	t.Setenv("XDG_STATE_HOME", good)
	if msg := tabMade(m.TickSchedules(due.Add(time.Minute))); msg == nil || msg.Err != nil || m.Schedules[0].LastErr != "" {
		t.Fatalf("did not run once it could be saved: %+v", msg)
	}
}

// TestScheduleRunsOutOfOrder: what comes of an older run changes neither
// how the newest went nor, asked for before its time, a task to run once.
func TestScheduleRunsOutOfOrder(t *testing.T) {
	m, repo := scheduleCore(t)
	limit := 2
	m.Cfg.MaxTabs = &limit
	due := time.Date(2027, 1, 15, 14, 0, 0, 0, time.Local)
	s, err := m.putSchedule(schedule.Schedule{When: "2027-01-15 14:00", Repos: []workspace.Repo{repo}, Task: "go"}, due.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	early, err := m.runSchedule(s.ID, due.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	m.TickSchedules(due)
	full := func(when string, m *Core) {
		t.Helper()
		if len(m.Schedules) != 1 || !strings.Contains(m.Schedules[0].LastErr, "max_tabs") {
			t.Fatalf("%s: %+v", when, m.Schedules)
		}
	}
	full("at its time", m)
	runs, all := m.ScheduleRuns, m.Schedules
	msg := tabMade(early)
	if msg == nil || msg.Err != nil {
		t.Fatalf("made %+v", msg)
	}
	c := &Core{Client: NoClient{}, Root: m.Root}
	c.loadSchedules(all, runs, due)
	full("started again, the early one cut short", c)
	m.TabMade(*msg)
	full("the early one made", m)
	c.Tabs = m.Tabs
	c.loadSchedules(all, []schedule.Run{{ID: msg.Run, Schedule: s.ID, Branch: msg.Branch}}, due)
	full("started again, the early one made", c)

	// Two tries after its time: the older failing leaves the newer's say,
	// and either with its tab is the task done.
	limit = 10
	for range 2 {
		if _, err := m.runSchedule(s.ID, due.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	older, newer := m.ScheduleRuns[0], m.ScheduleRuns[1]
	m.TabMade(TabMadeMsg{Run: older.ID, Err: errors.New("no")})
	if len(m.Schedules) != 1 || m.Schedules[0].LastErr != "" {
		t.Fatalf("the older's failure is told as the newer's: %+v", m.Schedules)
	}
	m.scheduleMade(TabMadeMsg{Run: newer.ID})
	if len(m.Schedules) != 0 {
		t.Fatalf("still there with its tab made: %+v", m.Schedules)
	}
}

// TestScheduleChangedWhileItRuns: a task given a new time while its last
// run is under way stays for it.
func TestScheduleChangedWhileItRuns(t *testing.T) {
	m, repo := scheduleCore(t)
	due := time.Date(2027, 1, 15, 14, 0, 0, 0, time.Local)
	s, err := m.putSchedule(schedule.Schedule{When: "2027-01-15 14:00", Repos: []workspace.Repo{repo}, Task: "go"}, due.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	m.TickSchedules(due)
	s.When = "2027-01-16 14:00"
	if _, err := m.putSchedule(s, due); err != nil {
		t.Fatal(err)
	}
	m.scheduleMade(TabMadeMsg{Run: m.ScheduleRuns[0].ID})
	if len(m.Schedules) != 1 || !m.Schedules[0].Next.Equal(due.AddDate(0, 0, 1)) {
		t.Fatalf("after its first run: %+v", m.Schedules)
	}
}

// TestScheduleInAnotherZone: a task saved in one time zone is due when the
// clock shows its time in the next, late by the same rule, and not twice
// in a day.
func TestScheduleInAnotherZone(t *testing.T) {
	m, repo := scheduleCore(t)
	cet := time.FixedZone("CET", 3600)
	at := time.Date(2027, 1, 15, 10, 0, 0, 0, time.UTC)
	load := func(when string, next, now time.Time) schedule.Schedule {
		m.loadSchedules([]schedule.Schedule{{ID: "a", Name: "deps", When: when, Repos: []workspace.Repo{repo}, Task: "go", Next: next}}, nil, now)
		return m.Schedules[0]
	}
	now := time.Date(2027, 1, 15, 10, 30, 0, 0, cet) // 09:30 UTC
	load("2027-01-15 10:00", at, now)
	if m.TickSchedules(now); len(m.ScheduleRuns) != 1 {
		t.Fatalf("half an hour late, it did not run: %+v", m.Schedules[0])
	}
	far := time.FixedZone("far", 14*3600)
	now = time.Date(2027, 1, 15, 22, 30, 0, 0, far) // 08:30 UTC
	load("2027-01-15 10:00", at, now)
	if m.TickSchedules(now); len(m.ScheduleRuns) != 0 || !strings.Contains(m.Schedules[0].LastErr, "missed") {
		t.Fatalf("over 12 hours late: %+v", m.Schedules[0])
	}
	// Ran today in CET, it is not due at today's 10:00 further west.
	now = time.Date(2027, 1, 15, 5, 0, 0, 0, time.FixedZone("EST", -5*3600))
	next := time.Date(2027, 1, 16, 10, 0, 0, 0, cet)
	if got := load("daily 10:00", next, now).Next; !got.Equal(time.Date(2027, 1, 16, 10, 0, 0, 0, now.Location())) {
		t.Fatalf("next %v", got)
	}
}

// TestScheduleDefaultAgentGone: with the agent named for new tabs no longer
// found, no other is started in its place, and the task says why.
func TestScheduleDefaultAgentGone(t *testing.T) {
	m, repo := scheduleCore(t)
	m.Agents, m.AgentsAt, m.Cfg.NewTabAgent = []agents.Kind{agents.Claude, agents.Codex}, time.Now(), "codex"
	due := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	s := schedule.Schedule{When: "wed 10:00", Repos: []workspace.Repo{repo}, Task: "go"}
	if _, err := m.putSchedule(s, due.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	m.Agents = []agents.Kind{agents.Claude}
	if cmd := m.TickSchedules(due); tabMade(cmd) != nil || len(m.ScheduleRuns) != 0 || !strings.Contains(m.Schedules[0].LastErr, "codex") {
		t.Fatalf("ran with another agent: %+v, runs %+v", m.Schedules[0], m.ScheduleRuns)
	}
	if _, err := m.putSchedule(s, due); err == nil {
		t.Fatal("one that cannot run was kept")
	}
}

// TestScheduleEffort: a task's agent is started with its effort, kept in
// the tab for when it is resumed, and one it does not take is refused.
func TestScheduleEffort(t *testing.T) {
	m, repo := scheduleCore(t)
	m.Agents, m.AgentsAt = []agents.Kind{agents.Claude, agents.Cursor, agents.OpenCode}, time.Now()
	m.AgentEfforts = map[agents.Kind]EffortList{agents.Claude: {By: map[string][]string{"": {"low", "high"}}}}
	now := time.Now()
	s := schedule.Schedule{When: "daily 08:00,16:00", Repos: []workspace.Repo{repo}, Task: "go"}
	for _, c := range []struct{ agent, effort, want string }{
		{"claude", "huge", "it takes: low, high"},
		{"claude", "--x", "not a reasoning effort"},
		{"cursor", "high", "does not know how"},
		{"opencode", "high", "only with a model"},
	} {
		s.Agent, s.Effort = c.agent, c.effort
		if _, err := m.putSchedule(s, now); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s with %s: %v, want %q", c.agent, c.effort, err, c.want)
		}
	}
	s.Agent, s.Model, s.Effort = "claude", "opus", "High"
	kept, err := m.putSchedule(s, now)
	if err != nil || kept.Effort != "high" {
		t.Fatalf("%+v, %v", kept, err)
	}
	ask, ok := m.beginRun(m.scheduleByID(kept.ID), now)
	if !ok || ask.Effort != "high" {
		t.Fatalf("%+v, %v", ask, ok)
	}
	tab := &Tab{AgentState: Agent{Tab: state.Tab{Agent: agents.Claude, Model: ask.Model, Effort: ask.Effort}}}
	if got := strings.Join(m.SpecsFor(tab)[agents.Claude].Args, " "); !strings.HasSuffix(got, "--model opus --effort high") {
		t.Fatalf("started with %q", got)
	}
}

// TestScheduleReposOfOneName: two repositories of one name, whose worktrees
// would be in one place, are refused as the task is saved.
func TestScheduleReposOfOneName(t *testing.T) {
	m, repo := scheduleCore(t)
	other := workspace.Repo{Name: repo.Name, Path: "/elsewhere/" + repo.Name}
	_, err := m.putSchedule(schedule.Schedule{When: "daily 08:00", Repos: []workspace.Repo{repo, other}, Task: "go"}, time.Now())
	if err == nil || !strings.Contains(err.Error(), repo.Path) || !strings.Contains(err.Error(), other.Path) || len(m.Schedules) != 0 {
		t.Fatalf("%v, with %d kept", err, len(m.Schedules))
	}
}
