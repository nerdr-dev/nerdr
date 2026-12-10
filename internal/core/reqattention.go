package core

import (
	"path/filepath"
	"strings"
	"time"
)

// The requests about where the user is looking: the tab they come to and
// the one they leave, the agent they see; and the note they leave on a
// tab.

func init() { registerRequests(SwitchTab{}, NoteTab{}) }

// SwitchTab is the user leaving tab Left for tab To, with tab Beside
// shown beside it: the one left is recorded as it is, for its summary
// when they come back; the one come to is summed up, and its agents, and
// those of the one beside, woken.
type SwitchTab struct{ Left, To, Beside TabRef }

func (q SwitchTab) Do(m *Core) Cmd {
	now := time.Now()
	m.switchedAt = now
	var cmds []Cmd
	if old := m.ByRef(q.Left); old != nil && m.TabIndex(old) >= 0 {
		if q.Left != q.Beside {
			// A look ends, though you may be back before the next look at
			// the agents. Not one still beside: its look goes on, as does
			// that of the tab come to when it was beside.
			old.LookedSince = time.Time{}
		}
		cmds = append(cmds, m.Leave(old, now))
		old.FocusVisit = &FocusVisit{}
		cmds = append(cmds, CaptureFocus(old, old.FocusVisit, false))
	}
	t := m.ByRef(q.To)
	if t == nil {
		return Batch(cmds...)
	}
	cmds = append(cmds, m.Enter(t, now), m.LookUpGoal(t), m.WakeTab(t))
	if s := m.ByRef(q.Beside); s != nil && s != t {
		cmds = append(cmds, m.WakeTab(s))
	}
	t.Unseen = nil
	if t.FocusVisit != nil {
		cmds = append(cmds, CaptureFocus(t, t.FocusVisit, true))
	}
	return Batch(cmds...)
}

// NoteTab leaves Note on tab T, for the user to see when they come back.
type NoteTab struct {
	T    TabRef
	Note string
}

func (q NoteTab) Do(m *Core) Cmd {
	if t := m.ByRef(q.T); t != nil && m.TabIndex(t) >= 0 {
		t.Note = strings.TrimSpace(q.Note)
		m.SaveSession()
		return m.Tell(PanesMsg{}) // the panel above the agent may have changed height
	}
	return nil
}

// UnseenMsg is a change in what tab T changed while the user was away,
// for the review panel to mark.
type UnseenMsg struct{ T TabRef }

// OnFocusFiles takes what a tab's worktrees held when the user left it,
// or came back to it: once both are known, the files changed between are
// those changed while they were away.
func (m *Core) OnFocusFiles(msg FocusFilesMsg) Cmd {
	t := msg.T
	if m.TabIndex(t) < 0 || t.FocusVisit != msg.Visit {
		return nil
	}
	v := msg.Visit
	if msg.Returning {
		v.After = msg.Files
	} else {
		v.Before = msg.Files
	}
	if v.Before == nil || v.After == nil {
		return nil
	}
	t.Unseen = map[string]map[string]bool{}
	for p, before := range v.Before {
		after, ok := v.After[p]
		if !ok {
			continue
		}
		t.Unseen[p] = map[string]bool{}
		for f, stamp := range after {
			if before[f] != stamp {
				t.Unseen[p][f] = true
			}
		}
		for f := range before {
			if _, ok := after[f]; !ok {
				t.Unseen[p][f] = true
			}
		}
	}
	return m.Tell(UnseenMsg{T: m.Ref(t)})
}

func init() { registerRequests(StartRestored{}, Restart{}, MarkSandboxed{}, ForgetSandboxed{}) }

// StartRestored starts the agents of the tabs restored at start, spaced
// StartSpacing apart, tab Front first; those of tabs gone cold, but for
// Front and Beside, sleep until visited.
type StartRestored struct{ Front, Beside TabRef }

func (q StartRestored) Do(m *Core) Cmd {
	now := time.Now()
	front, beside := m.ByRef(q.Front), m.ByRef(q.Beside)
	order := make([]*Tab, 0, len(m.Tabs))
	if front != nil {
		order = append(order, front)
	}
	for _, t := range m.Tabs {
		if t != front {
			order = append(order, t)
		}
	}
	var cmds []Cmd
	n := 0
	for _, t := range order {
		if t != front && t != beside && m.Cold(t, now) && !TabHasAuto(t) && !m.HeldAgent(t) {
			for _, a := range append([]*Tab{t}, t.ExtraAgents()...) {
				a.Light = StAsleep
			}
			cmds = append(cmds, m.LookUpGoal(t), m.CountSkills(t))
			continue
		}
		cmds = append(cmds, StartLater(time.Duration(n)*StartSpacing, m.Start(t, true)), m.LookUpGoal(t), m.CountSkills(t))
		n++
		for _, a := range t.ExtraAgents() {
			cmds = append(cmds, StartLater(time.Duration(n)*StartSpacing, m.Start(a, true)), m.LookUpGoal(a))
			n++
		}
	}
	return Batch(cmds...)
}

// Restart starts agent A again, carrying on its conversation.
type Restart struct{ A TabRef }

func (q Restart) Do(m *Core) Cmd {
	t := m.ByRef(q.A)
	if t == nil || m.ReposHold(t) {
		return nil
	}
	if t.Moving != nil {
		m.Toast(m.AgentName(t) + ": being moved to another machine; it starts again if the move does not go")
		return nil
	}
	if t.Pane != nil {
		old := t.Pane
		go old.Close()
	}
	t.FallbackTried = false
	return m.Start(t, true)
}

// MarkSandboxed brings up to date whether tab T has had an agent in a
// sandbox; see Core.MarkSandboxed.
type MarkSandboxed struct{ T TabRef }

func (q MarkSandboxed) Do(m *Core) Cmd {
	m.MarkSandboxed(m.ByRef(q.T))
	return nil
}

// ForgetSandboxed drops the sandbox history of the repositories whose main
// checkouts are Repos, as the user asked; see Core.ForgetSandboxed.
type ForgetSandboxed struct{ Repos []string }

func (q ForgetSandboxed) Do(m *Core) Cmd {
	for _, repo := range q.Repos {
		if why := m.ForgetSandboxed(repo); why != "" {
			m.Toast(filepath.Base(repo) + " keeps its sandbox history: " + why)
			continue
		}
		m.Toast(filepath.Base(repo) + ": sandbox history forgotten; nerdr fetches, pushes and runs hooks there again")
	}
	return nil
}
