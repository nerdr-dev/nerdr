package core

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/hooks"
	"github.com/nerdr-dev/nerdr/internal/schedule"
	"github.com/nerdr-dev/nerdr/internal/workspace"
)

// The tasks nerdr starts by itself at set times (Core.Schedules): each time
// one is due, a new tab is made on a branch of its own from main, as
// `nerdr tab new` makes one, its agent given the task. They are looked at
// every InfoTick, with a client there or none, and kept in the session.
// The user makes them in a dialog, or has an agent make them with
// `nerdr schedule`.

func init() {
	registerRequests(SaveSchedule{}, DeleteSchedule{}, PauseSchedule{}, RunSchedule{})
}

const (
	// ScheduleLate is how long after it was due a task still runs, nerdr
	// not running or the machine asleep when it was: one due at 10 runs
	// when the laptop is opened at noon, but not the day after.
	ScheduleLate = 12 * time.Hour
	// MaxSchedules is the most schedules there can be.
	MaxSchedules = 100
)

// loadSchedules takes up the schedules of a session, and the runs whose
// tabs were being made as it was saved: one whose tab is not there was cut
// short, and its schedule says so. Each stays due at the time the clock
// showed, as the machine may have come to another time zone; one that has
// come due by that, TickSchedules sees to. The tabs are there already.
func (m *Core) loadSchedules(all []schedule.Schedule, runs []schedule.Run, now time.Time) {
	m.Schedules, m.ScheduleRuns = slices.Clone(all), nil
	for i := range m.Schedules {
		s := &m.Schedules[i]
		if spec, err := schedule.Parse(s.When); err == nil {
			s.MoveClock(spec, now)
		}
	}
	for _, r := range runs {
		made := slices.ContainsFunc(m.Tabs, func(t *Tab) bool {
			return slices.ContainsFunc(t.Worktrees, func(w workspace.Worktree) bool { return w.Branch == r.Branch })
		})
		if made {
			m.scheduleDone(r)
		} else if s := m.scheduleByID(r.Schedule); s != nil && s.LastTry == r.ID {
			s.LastErr = "nerdr stopped before the tab " + r.Branch + " was made"
		}
	}
}

// changeSchedules has change change the schedules and their runs, and saves
// the session. When it cannot be saved they are as they were, for what is
// said to be kept to be so, and no task to run again after a restart.
// Pointers to schedules are not to be kept across it.
func (m *Core) changeSchedules(change func()) error {
	all, runs := slices.Clone(m.Schedules), slices.Clone(m.ScheduleRuns)
	change()
	if err := m.saveSession(); err != nil {
		m.Schedules, m.ScheduleRuns = all, runs
		return fmt.Errorf("could not save the session: %w", err)
	}
	return nil
}

// scheduleByID is the schedule id, nil when there is none.
func (m *Core) scheduleByID(id string) *schedule.Schedule {
	i := slices.IndexFunc(m.Schedules, func(s schedule.Schedule) bool { return s.ID == id })
	if i < 0 {
		return nil
	}
	return &m.Schedules[i]
}

// TickSchedules runs the tasks due at now. When the session cannot be
// saved none runs, and they are tried again the next time. Mu is held.
func (m *Core) TickSchedules(now time.Time) Cmd {
	var due []string
	for _, s := range m.Schedules {
		if s.Due(now) {
			due = append(due, s.ID)
		}
	}
	if len(due) == 0 {
		return nil
	}
	var begun []TabMadeMsg
	var failed []string
	// Saved before any runs: with the next times, and the runs begun, a
	// core that ends now neither runs one again nor forgets it.
	err := m.changeSchedules(func() {
		for _, id := range due {
			s := m.scheduleByID(id)
			was := s.Next
			s.Next, s.NextClock = time.Time{}, ""
			if spec, err := schedule.Parse(s.When); err == nil {
				// Of several gone by, it runs for the latest.
				if last := spec.Last(now); last.After(was) {
					was = last
				}
				s.SetNext(spec, now)
			}
			if now.Sub(was) > ScheduleLate {
				s.LastTry, s.LastErr = "", "missed "+was.Format("Mon 2 Jan 15:04")+", nerdr not running then"
			} else if ask, ok := m.beginRun(s, now); ok {
				begun = append(begun, ask)
				continue
			}
			failed = append(failed, id)
		}
	})
	if err != nil {
		for _, id := range due {
			// Told of once, not at every try.
			if s := m.scheduleByID(id); s.LastErr != err.Error() {
				s.LastTry, s.LastErr = "", err.Error()
				m.tellNotRun(s.Name, s.LastErr)
			}
		}
		return nil
	}
	for _, id := range failed {
		s := m.scheduleByID(id)
		m.tellNotRun(s.Name, s.LastErr)
	}
	return m.makeRuns(begun)
}

// tellNotRun tells the user, who may not be there to see it now, why the
// schedule name did not run: the list of schedules shows it too.
func (m *Core) tellNotRun(name, why string) {
	m.Tell(NoticeMsg("scheduled task " + name + " did not run: " + why))
}

// runSchedule runs schedule id now, asked to; the error, which the user is
// told of too, is why it does not.
func (m *Core) runSchedule(id string, now time.Time) (Cmd, error) {
	if m.scheduleByID(id) == nil {
		return nil, errors.New("the schedule is no longer there")
	}
	var ask TabMadeMsg
	var ok bool
	err := m.changeSchedules(func() { ask, ok = m.beginRun(m.scheduleByID(id), now) })
	s := m.scheduleByID(id)
	if err != nil {
		s.LastTry, s.LastErr = "", err.Error()
	}
	if err != nil || !ok {
		m.tellNotRun(s.Name, s.LastErr)
		return nil, errors.New(s.LastErr)
	}
	return m.makeRuns([]TabMadeMsg{ask}), nil
}

// beginRun notes a run of s at now in ScheduleRuns, where it is until
// scheduleMade has what came of it, and gives the tab to make for it; not
// ok when it cannot run, which LastErr then says why. Nothing is made yet:
// makeRuns does, once the session is saved.
func (m *Core) beginRun(s *schedule.Schedule, now time.Time) (ask TabMadeMsg, ok bool) {
	k, err := m.scheduleAgent(*s)
	if err == nil && m.TabLimitReached() {
		err = errors.New("the tab limit (max_tabs) is reached")
	}
	if err != nil {
		s.LastTry, s.LastErr = "", err.Error()
		return TabMadeMsg{}, false
	}
	run := schedule.Run{ID: NewTabID(), Schedule: s.ID, Final: s.Next.IsZero()}
	run.Branch = s.Branch(now, run.ID)
	m.ScheduleRuns = append(m.ScheduleRuns, run)
	s.LastRun, s.LastBranch, s.LastTry, s.LastErr = now, run.Branch, run.ID, ""
	return TabMadeMsg{Run: run.ID, Branch: run.Branch, Kind: k, Model: s.Model, Effort: s.Effort, Task: s.Task}, true
}

// makeRuns makes the tabs of the runs begun.
func (m *Core) makeRuns(begun []TabMadeMsg) Cmd {
	var cmds []Cmd
	for _, ask := range begun {
		i := slices.IndexFunc(m.ScheduleRuns, func(r schedule.Run) bool { return r.ID == ask.Run })
		if s := m.scheduleByID(m.ScheduleRuns[i].Schedule); s != nil {
			cmds = append(cmds, m.makeTab(ask, slices.Clone(s.Repos)))
		}
	}
	return Batch(cmds...)
}

// scheduleAgent is the agent a run of s starts, or why it cannot.
func (m *Core) scheduleAgent(s schedule.Schedule) (agents.Kind, error) {
	k := agents.Kind(s.Agent)
	if k == "" {
		var missing agents.Kind
		if k, missing = m.NewTabAgent(); missing != "" {
			// Another in its place, perhaps in no sandbox, is the user's to
			// pick, who may not be there (see ConfirmNewTabAgent).
			return "", fmt.Errorf("%s, the agent new tabs start with (new_tab_agent), is not found here; pick another for the task, or for new tabs", missing)
		}
		if k == "" {
			return "", errors.New("no agent is found on this machine")
		}
	}
	if !slices.Contains(m.Available(), k) {
		return "", fmt.Errorf("there is no agent %q here; those there are: %s", k, m.AgentNames())
	}
	if s.Model != "" && !agents.TakesModel(k) {
		return "", fmt.Errorf("nerdr does not know how to give %s a model", k)
	}
	if s.Effort != "" {
		switch {
		case !agents.ValidEffort(s.Effort):
			return "", fmt.Errorf("%q is not a reasoning effort", s.Effort)
		case !agents.TakesEffort(k):
			return "", fmt.Errorf("nerdr does not know how to give %s a reasoning effort", k)
		case agents.EffortNeedsModel(k) && s.Model == "":
			return "", fmt.Errorf("%s takes a reasoning effort only with a model: name one too", k)
		}
	}
	return k, nil
}

// scheduleMade takes what came of making the tab for a schedule's run, and
// reports whether that is all there is to do: it was not made. When it
// was, the session is saved as the tab is added, not here: the run, and a
// schedule done with, go from it as the tab comes.
func (m *Core) scheduleMade(msg TabMadeMsg) (done bool) {
	i := slices.IndexFunc(m.ScheduleRuns, func(r schedule.Run) bool { return r.ID == msg.Run })
	if i < 0 {
		return false
	}
	run := m.ScheduleRuns[i]
	m.ScheduleRuns = slices.Delete(m.ScheduleRuns, i, i+1)
	if msg.Err == nil {
		m.scheduleDone(run)
		return false
	}
	s := m.scheduleByID(run.Schedule)
	if s != nil {
		if s.LastTry == run.ID {
			s.LastErr = msg.Err.Error()
		}
		m.tellNotRun(s.Name, msg.Err.Error())
	}
	m.SaveSession()
	return s != nil
}

// scheduleDone takes away the schedule of run r, which has its tab, if r
// was to be its last: not when r was one asked for before its time, or the
// schedule has been given a new time since (see putSchedule).
func (m *Core) scheduleDone(r schedule.Run) {
	if r.Final {
		m.Schedules = slices.DeleteFunc(m.Schedules, func(s schedule.Schedule) bool { return s.ID == r.Schedule })
	}
}

// checkSchedule is s as it is kept, its name and next time filled in, or
// what is wrong with it. now is by the clock of the machine core runs on.
func (m *Core) checkSchedule(s schedule.Schedule, now time.Time) (schedule.Schedule, error) {
	spec, err := schedule.Parse(s.When)
	if err != nil {
		return s, err
	}
	s.When = spec.String()
	s.SetNext(spec, now)
	if s.Next.IsZero() {
		return s, fmt.Errorf("%s has been", s.When)
	}
	if len(s.Repos) == 0 {
		return s, errors.New("name at least one repository")
	}
	// Each has its worktree in the tab's folder under its name.
	at := map[string]string{}
	for _, r := range s.Repos {
		if other, ok := at[r.Name]; ok {
			return s, fmt.Errorf("two repositories are named %s, and a tab has room for one of a name: %s and %s", r.Name, other, r.Path)
		}
		at[r.Name] = r.Path
	}
	s.Task = strings.TrimSpace(s.Task)
	if s.Task == "" {
		return s, errors.New("the task is empty")
	}
	if len(s.Task) > hooks.MaxText {
		return s, fmt.Errorf("the task is %d bytes; keep it under %d", len(s.Task), hooks.MaxText)
	}
	if s.Name = strings.Join(strings.Fields(s.Name), " "); s.Name == "" {
		s.Name = schedule.NameOf(s.Task)
	}
	s.Agent, s.Effort = strings.ToLower(s.Agent), strings.ToLower(strings.TrimSpace(s.Effort))
	k, err := m.scheduleAgent(s)
	if err != nil {
		return s, err
	}
	// Known only once the agent has been asked for them.
	if es, known := m.EffortsOf(k, s.Model); s.Effort != "" && known && !slices.Contains(es, s.Effort) {
		if len(es) == 0 {
			return s, fmt.Errorf("%s has no reasoning effort to choose with that model", k)
		}
		return s, fmt.Errorf("%s does not take the reasoning effort %q; it takes: %s", k, s.Effort, strings.Join(es, ", "))
	}
	return s, nil
}

// putSchedule adds s, or with the ID of one there is, changes that one,
// keeping how its last run went; an error when it is not kept. What comes
// after is askScheduleSetup.
func (m *Core) putSchedule(s schedule.Schedule, now time.Time) (schedule.Schedule, error) {
	s, err := m.checkSchedule(s, now)
	if err != nil {
		return s, err
	}
	if s.ID == "" {
		if len(m.Schedules) >= MaxSchedules {
			return s, fmt.Errorf("there are %d schedules already: delete one first", MaxSchedules)
		}
		s.ID = NewTabID()
		s.LastRun, s.LastBranch, s.LastTry, s.LastErr = time.Time{}, "", "", ""
		return s, m.changeSchedules(func() { m.Schedules = append(m.Schedules, s) })
	}
	old := m.scheduleByID(s.ID)
	if old == nil {
		return s, errors.New("the schedule is no longer there")
	}
	s.Paused = old.Paused
	s.LastRun, s.LastBranch, s.LastTry, s.LastErr = old.LastRun, old.LastBranch, old.LastTry, old.LastErr
	return s, m.changeSchedules(func() {
		*old = s
		// It has a time ahead again: a run still under way is not its last.
		for i := range m.ScheduleRuns {
			if r := &m.ScheduleRuns[i]; r.Schedule == s.ID {
				r.Final = false
			}
		}
	})
}

// askScheduleSetup asks about the setup of the repositories of s, just
// kept: now, while the user is there, rather than when it first runs. The
// question goes on top of what the client shows, so whoever asked for s to
// be kept is told that it is first.
func (m *Core) askScheduleSetup(s schedule.Schedule) Cmd {
	var paths []string
	for _, r := range s.Repos {
		paths = append(paths, r.Path)
	}
	return m.AskSetup(paths, func() Cmd { return nil })
}

// pauseSchedule pauses schedule id, or has it go on, from its next time,
// and gives it as it then is.
func (m *Core) pauseSchedule(id string, paused bool, now time.Time) (schedule.Schedule, error) {
	s := m.scheduleByID(id)
	if s == nil {
		return schedule.Schedule{}, errors.New("the schedule is no longer there")
	}
	next := *s
	next.Paused = paused
	if !paused {
		spec, err := schedule.Parse(s.When)
		if err != nil {
			return *s, err
		}
		if next.SetNext(spec, now); next.Next.IsZero() {
			return *s, fmt.Errorf("%s has been", s.When)
		}
	}
	err := m.changeSchedules(func() { *s = next })
	return *m.scheduleByID(id), err
}

func (m *Core) deleteSchedule(id string) error {
	return m.changeSchedules(func() {
		m.Schedules = slices.DeleteFunc(m.Schedules, func(s schedule.Schedule) bool { return s.ID == id })
	})
}

// SaveSchedule adds S, with no ID, or changes the schedule of its ID: told
// as a ScheduleSavedMsg of Job. Whether it can be is core's to say, not the
// client's, whose clock may be in another time zone.
type SaveSchedule struct {
	Job string
	S   schedule.Schedule
}

// ScheduleSavedMsg is what became of SaveSchedule of Job: Err is why it
// was not saved.
type ScheduleSavedMsg struct{ Job, Err string }

func (q SaveSchedule) Do(m *Core) Cmd {
	s, err := m.putSchedule(q.S, time.Now())
	if err != nil {
		return m.Tell(ScheduleSavedMsg{Job: q.Job, Err: err.Error()})
	}
	m.Toast("scheduled " + s.Name + ": next " + s.Next.Format("Mon 2 Jan 15:04"))
	saved := m.Tell(ScheduleSavedMsg{Job: q.Job})
	return Batch(saved, m.askScheduleSetup(s))
}

// DeleteSchedule takes schedule ID away; the tabs it made stay.
type DeleteSchedule struct{ ID string }

func (q DeleteSchedule) Do(m *Core) Cmd {
	if err := m.deleteSchedule(q.ID); err != nil {
		m.Toast("not deleted: " + err.Error())
	}
	return nil
}

// PauseSchedule keeps schedule ID from running, or lets it again.
type PauseSchedule struct {
	ID     string
	Paused bool
}

func (q PauseSchedule) Do(m *Core) Cmd {
	if s, err := m.pauseSchedule(q.ID, q.Paused, time.Now()); err != nil {
		m.Toast(strings.TrimPrefix(s.Name+": "+err.Error(), ": "))
	}
	return nil
}

// RunSchedule runs schedule ID now, and at its times still.
type RunSchedule struct{ ID string }

func (q RunSchedule) Do(m *Core) Cmd {
	cmd, _ := m.runSchedule(q.ID, time.Now()) // the user is told why not
	return cmd
}

// ScheduleJSON is a schedule as `nerdr schedule` lists it.
type ScheduleJSON struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	When    string    `json:"when"`
	Next    time.Time `json:"next,omitzero"`
	Paused  bool      `json:"paused,omitempty"`
	Repos   []string  `json:"repos"`
	Agent   string    `json:"agent,omitempty"`
	Model   string    `json:"model,omitempty"`
	Effort  string    `json:"effort,omitempty"`
	Task    string    `json:"task"`
	LastRun time.Time `json:"last_run,omitzero"`
	LastErr string    `json:"last_error,omitempty"`
}

// OnSchedule does what an agent asks of the schedules (`nerdr schedule`).
// Not one in a sandbox: a task runs in a tab of its own later, with an
// agent that may be in none. Mu is held.
func (m *Core) OnSchedule(r hooks.Report) Cmd {
	reply := Answerer(r)
	from := m.AgentByHook(r.Pane)
	switch {
	case from == nil:
		reply(hooks.Answer{Err: "this agent is not in a nerdr tab nerdr knows"})
		return nil
	case from.ReviewOf != nil:
		reply(hooks.Answer{Err: "a reviewer does not schedule tasks"})
		return nil
	case m.Confined(r, from):
		reply(hooks.Answer{Err: "you run in a sandbox, and a scheduled task runs outside it: ask the user to schedule it in nerdr"})
		return nil
	}
	who := from.Owner().Name + ": " + m.AgentLabel(from.Owner(), from)
	switch r.What {
	case hooks.ScheduleList:
		out := []ScheduleJSON{}
		for _, s := range m.Schedules {
			j := ScheduleJSON{ID: s.ID, Name: s.Name, When: s.When, Next: s.Next, Paused: s.Paused, Agent: s.Agent,
				Model: s.Model, Effort: s.Effort, Task: s.Task, LastRun: s.LastRun, LastErr: s.LastErr}
			for _, rp := range s.Repos {
				j.Repos = append(j.Repos, rp.Name)
			}
			out = append(out, j)
		}
		reply(JsonAnswer(out))
		return nil
	case hooks.ScheduleAdd:
		repos, err := m.scheduleRepos(from.Owner(), r.Repos)
		if err != nil {
			reply(hooks.Answer{Err: err.Error()})
			return nil
		}
		kind := r.Kind
		if kind == "" {
			kind = string(from.Owner().Agent)
		}
		by, err := m.AgentNamed(kind, r.Model)
		if err != nil {
			reply(hooks.Answer{Err: err.Error()})
			return nil
		}
		switch r.Effort {
		case "": // the alias's, if it is one
		case agents.OwnEffort:
			by.Effort = ""
		default:
			by.Effort = r.Effort
		}
		s, err := m.putSchedule(schedule.Schedule{Name: r.Name, When: r.When, Repos: repos, Task: r.Text,
			Agent: string(by.Kind), Model: by.Model, Effort: by.Effort}, time.Now())
		if err != nil {
			reply(hooks.Answer{Err: err.Error()})
			return nil
		}
		m.Toast(who + " scheduled " + s.Name + ", " + s.When)
		reply(hooks.Answer{Text: fmt.Sprintf("Scheduled %s (%s), %s, in %s with %s. It runs next %s, each time in a new tab on a branch of its own. "+
			"The user sees it in nerdr's list of scheduled tasks.", s.Name, s.ID, s.When, repoNames(s.Repos), s.Agent, s.Next.Format("Mon 2 Jan 2006 15:04"))})
		return m.askScheduleSetup(s)
	}
	s := m.scheduleByID(r.Name)
	if s == nil {
		reply(hooks.Answer{Err: fmt.Sprintf("there is no schedule %q; nerdr schedule list prints them with their ids", r.Name)})
		return nil
	}
	id, name := s.ID, s.Name
	switch r.What {
	case hooks.ScheduleRemove:
		if err := m.deleteSchedule(id); err != nil {
			reply(hooks.Answer{Err: err.Error()})
			return nil
		}
		m.Toast(who + " removed the scheduled task " + name)
		reply(hooks.Answer{Text: "Removed " + name + "."})
	case hooks.SchedulePause, hooks.ScheduleResume:
		s, err := m.pauseSchedule(id, r.What == hooks.SchedulePause, time.Now())
		if err != nil {
			reply(hooks.Answer{Err: err.Error()})
			return nil
		}
		if s.Paused {
			m.Toast(who + " paused the scheduled task " + name)
			reply(hooks.Answer{Text: "Paused " + name + "."})
			return nil
		}
		m.Toast(who + " resumed the scheduled task " + name)
		reply(hooks.Answer{Text: "Resumed " + name + "; it runs next " + s.Next.Format("Mon 2 Jan 2006 15:04") + "."})
	case hooks.ScheduleRun:
		cmd, err := m.runSchedule(id, time.Now())
		if err != nil {
			reply(hooks.Answer{Err: name + " did not run: " + err.Error()})
			return nil
		}
		reply(hooks.Answer{Text: fmt.Sprintf("nerdr is making the tab %s for %s; follow it with nerdr tabs.", m.scheduleByID(id).LastBranch, name)})
		return cmd
	default:
		reply(hooks.Answer{Err: "nerdr cannot " + r.What + " a schedule"})
	}
	return nil
}

// scheduleRepos are the repositories named names, t's own for none.
func (m *Core) scheduleRepos(t *Tab, names []string) ([]workspace.Repo, error) {
	if len(names) == 0 {
		return m.TabRepos(t, "", false)
	}
	var out []workspace.Repo
	for _, name := range names {
		repos, err := m.TabRepos(t, name, false)
		if err != nil {
			return nil, err
		}
		out = append(out, repos...)
	}
	return out, nil
}

// repoNames are repos' names, as words.
func repoNames(repos []workspace.Repo) string {
	var names []string
	for _, r := range repos {
		name := r.Name
		if name == "" {
			name = filepath.Base(r.Path)
		}
		names = append(names, name)
	}
	return strings.Join(names, ", ")
}
