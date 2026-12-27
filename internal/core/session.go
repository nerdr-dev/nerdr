package core

import (
	"github.com/nerdr-dev/nerdr/internal/forge"
	"time"

	"github.com/nerdr-dev/nerdr/internal/move"
	"github.com/nerdr-dev/nerdr/internal/state"
	"github.com/nerdr-dev/nerdr/internal/workspace"
)

// Layout is what the session keeps of the client's: how it shows the tabs.
type Layout struct {
	Active    int
	Split     string
	SplitLeft bool
	SideWidth int
}

// LayoutOf is the layout sess keeps.
func LayoutOf(sess state.Session) Layout {
	return Layout{Active: sess.Active, Split: sess.Split, SplitLeft: sess.SplitLeft, SideWidth: sess.SideWidth}
}

func init() { registerRequests(SavedLayout{}) }

// SavedLayout asks core how the tabs were laid out by the client last
// connected, or as the session was saved when none has been since core
// started: told as a SavedLayoutMsg. A client in another process lays
// them out so as it connects, as it reads no session of its own: the
// session is core's, where core runs.
type SavedLayout struct{}

// SavedLayoutMsg is the layout SavedLayout asked for.
type SavedLayoutMsg struct{ Layout Layout }

func (SavedLayout) Do(m *Core) Cmd {
	var l Layout
	if m.Client != nil {
		l = m.Client.Layout()
	}
	return m.Tell(SavedLayoutMsg{Layout: l})
}

// SaveSession saves the tabs, with how the client lays them out.
func (m *Core) SaveSession() {
	if err := m.saveSession(); err != nil {
		m.Toast("could not save session: " + err.Error())
	}
}

// saveSession is SaveSession for what must not go on unless it is saved.
func (m *Core) saveSession() error {
	var l Layout
	if m.Client != nil {
		l = m.Client.Layout()
	}
	s := state.Session{Root: m.Root, Active: l.Active, Split: l.Split, SplitLeft: l.SplitLeft, SideWidth: l.SideWidth, PRs: m.SavedPRWatch()}
	for _, t := range m.Tabs {
		st := t.Tab
		st.Agents = m.SavedAgents(t)
		st.Review = m.savedReview(t)
		if w := t.Handoff; w != nil {
			// The switch it is for does not outlive nerdr.
			if i := t.FindMessage(w.Asked); i >= 0 {
				st.Messages = append(append([]state.Message{}, st.Messages[:i]...), st.Messages[i+1:]...)
			}
		}
		s.Tabs = append(s.Tabs, st)
	}
	s.Issues = m.SavedIssueWatch()
	s.Schedules, s.ScheduleRuns = m.Schedules, m.ScheduleRuns
	s.GroupNames = m.GroupNames
	s.SandboxHistoryVersion = 1
	s.SandboxedDirs = m.SandboxedDirs
	s.SandboxedRepos = m.SandboxedRepos
	s.SandboxSources = m.SandboxSources
	return state.Save(s)
}

// Restore takes up session sess, as read when nerdr starts: its tabs,
// their agents not started yet, and what was known of the pull requests,
// the issues, the groups and where agents ran in a sandbox. now is when
// it starts.
func (m *Core) Restore(sess state.Session, now time.Time) {
	if m.WtRoot == "" {
		m.WtRoot = workspace.WorktreesRoot(m.Root, m.Cfg.WorktreesDir)
	}
	m.Scan.NewRepoDir = workspace.NewRepoDir(m.Root, m.Cfg.RepoDirs)
	// Which service a host is: before any repository is asked about, in a
	// core that never watches its config file too (one in the TUI's own
	// process).
	forge.SetHosts(m.Cfg.Forges)
	// Restore repository provenance before TrustWorktrees reads origins
	// or any other host Git operation can inspect these repositories.
	m.restoreSandboxed(sess)
	// What a move left when its core ended in the middle of it.
	go move.Sweep(6 * time.Hour)
	for _, st := range sess.Tabs {
		t := &Tab{AgentState: Agent{Tab: st, Light: StStarting}}
		m.MarkSandboxed(t)
		TrustWorktrees(t)
		t.TakeQueue()
		m.RestoreAgents(t)
		if t.Spinoff != nil {
			// What was being made as nerdr ended is asked about again.
			t.Spinoff.Making = nil
			for i := range t.Spinoff.Next {
				// From before parts had ids: each is told from the others
				// by it.
				if pt := &t.Spinoff.Next[i]; pt.ID == "" {
					pt.ID = NewTabID()
				}
			}
		}
		if t.LastActive.IsZero() {
			t.LastActive = now // from before it was kept: not cold on that account
		}
		m.Tabs = append(m.Tabs, t)
	}
	for _, t := range m.Tabs {
		m.givePorts(t) // a tab from before tabs had ports; after all, to keep clear of theirs
	}
	m.LoadPRWatch(sess.PRs)
	m.LoadIssueWatch(sess.Issues)
	m.loadSchedules(sess.Schedules, sess.ScheduleRuns, now)
	m.GroupNames = sess.GroupNames
	if m.GroupNames == nil {
		m.GroupNames = map[string]string{}
	}
	for _, t := range m.Tabs {
		m.MarkSandboxed(t)
	}
}
