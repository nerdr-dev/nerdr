package core

import (
	"strconv"
	"sync"
	"time"

	"github.com/nerdr-dev/nerdr/internal/hooks"
	"github.com/nerdr-dev/nerdr/internal/order"
	"github.com/nerdr-dev/nerdr/internal/term"
	"github.com/nerdr-dev/nerdr/internal/walkthrough"
)

type FocusArea int

const (
	FocusAgent FocusArea = iota
	FocusReview
)

// ResizeSettle is how long after a resize the size is asked for again.
const ResizeSettle = 300 * time.Millisecond

// PruneOrders drops the reading-order entries and walkthroughs of
// branches that are gone from the repositories of tabs, once at start, so
// the files do not grow for ever and a branch name used again does not
// find them; see order.Prune and walkthrough.Prune.
func PruneOrders(tabs []*Tab) Cmd {
	var paths []string
	for _, t := range tabs {
		for _, w := range t.Worktrees {
			paths = append(paths, w.Path)
		}
	}
	return func() Event {
		done := map[string]bool{}
		for _, p := range paths {
			if f := order.File(p); f != "" && !done[f] {
				done[f] = true
				_, _ = order.Prune(p)
			}
			if f := walkthrough.File(p); f != "" && !done[f] {
				done[f] = true
				_, _ = walkthrough.Prune(p)
			}
		}
		return nil
	}
}

type FrameMsg struct{}

type DetectMsg struct{}

// DetectEvery is how often the agents are looked at.
const DetectEvery = 300 * time.Millisecond

// Front is the tab in front of the user, as the client says; nil with none.
func (m *Core) Front() *Tab {
	if m.Client == nil {
		return nil
	}
	return m.ByRef(m.Client.Front())
}

// SeenAfter is how long a tab must be the active one before it counts as
// looked at: tabs passed on the way to another, up or down the list, keep
// their green lights.
const SeenAfter = time.Second

// ToastMsg is a toast from work done out of the screen's way.
type ToastMsg string

// StopPanes stops panes side by side. It does not touch the model.
func StopPanes(panes []*term.Pane) {
	var wg sync.WaitGroup
	for _, p := range panes {
		wg.Add(1)
		go func() { p.Close(); wg.Done() }()
	}
	wg.Wait()
}

func Plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}

// detectAgent is detect for agent a, the own of a tab or another in one
// of its panes; shown is whether its tab is on screen.
func (m *Core) DetectAgent(t *Tab, shown bool, now time.Time) Cmd {
	var cmds []Cmd
	if t.Light == StAsleep {
		return nil // see sleep.go
	}
	visible := m.Client.AgentVisible(m.Ref(t))
	was := t.Light
	t.Classify(visible, now)
	if t.Light != was && !shown {
		switch t.Light {
		case StDone:
			t.Owner().Away.Done++
		case StBlocked:
			t.Owner().Away.Blocked++
		}
	}
	if t.Light == StWorking && (t.Tasked || t.TakenUp) {
		// Not an agent drawing while it starts, as one woken by a visit.
		if t.Woken {
			t.Woken = false
			m.SaveSession()
		}
		t.active(now)
		t.Owner().active(now)
	}
	if t.Light.AtWork() && !was.AtWork() {
		cmds = append(cmds, m.LookUpGoal(t), m.PromptLater(t)) // it has been asked something
		if t.Typed != nil {
			t.Typed.Worked()
		}
	}
	if t.Typed != nil {
		if t.Typed.TakeShort() {
			t.NotePrompt("") // a word of answer, as "ja"
		}
		if s := t.Typed.Take(); s != "" {
			t.NoteSaid(s)
			m.SetGoal(t, s)
			m.SetLast(t, s)
		}
	}
	if t.Light != was {
		Debugf("agent %s: %s -> %s (visible %v; %s)", m.AgentName(t), was.Label(), t.Light.Label(), visible, t.Why)
		m.Tell(LightMsg{A: m.Ref(t), Visible: visible, Now: now})
		if was.AtWork() {
			// Whatever the agent did is worth a look in the tab bar.
			t.Owner().LookAgain(false)
		}
	}
	if t.Light == StExited && was != StExited {
		cmds = append(cmds, m.OnExit(t))
		if !m.Live(t) {
			return Batch(cmds...) // its pane closed with it
		}
	}
	m.WatchForStarter(t, was, now)
	if was.AtWork() && (t.Light == StIdle || t.Light == StDone) {
		m.TellCutOff(t)
		// The log has the turn's prompt by now, whenever it was written.
		m.FindingsDone(t)
		m.tokensSoon = true // and the model that answered
		cmds = append(cmds, m.AfterTurn(t), m.TesterAfterTurn(t), m.LookUpGoal(t), m.RecapLater(t), m.CountSkills(t), m.ClaimSession(t))
	} else if was != StBackground && t.Light == StBackground && t.ReviewAsk != nil {
		// The turn is over with a command left running, such as a dev
		// server, which may never end. The agent said its work is ready:
		// the review it asked for starts now, not when the command ends.
		// Whatever came before: a question answered can give way to it
		// with no work in between.
		cmds = append(cmds, m.AfterTurn(t))
	}
	cmds = append(cmds, m.DetectReviewer(t, now))
	m.CheckSent(t, now)
	cmds = append(cmds, m.CheckHandoff(t, now), m.DeliverQueue(t, now))
	if visible && t.Light == StDone {
		t.Seen()
	}
	return Batch(cmds...)
}

// leftAfter is how long an agent must have run for its end without an
// error to be the user leaving it (/exit), rather than a start that came
// to nothing, whose screen says why.
var leftAfter = 3 * time.Second

// onExit handles an agent that has stopped. One that was resuming an old
// conversation and died at once most likely could not find it (claude
// says so and exits when the conversation was never saved): start a new
// one in its place, once. One the user left (/exit) has its pane closed,
// as a terminal's is when its shell exits; the tab's own stays, and the
// client is told, to ask whether the tab is to close.
func (m *Core) OnExit(t *Tab) Cmd {
	if t.Pane == nil {
		return nil
	}
	_, err, ran := t.Pane.Exited()
	if t.Resumed && !t.FallbackTried && ran < 8*time.Second && err != nil {
		t.FallbackTried = true
		old := t.Pane
		go old.Close()
		t.SessionID, t.ResumeArgv = "", nil
		cmd := m.Start(t, false)
		if t.Pane != nil && t.Pane != old {
			m.Toast(t.Name + ": could not resume, started a new conversation")
			m.SaveSession()
		}
		return cmd
	}
	how := "has stopped"
	if err != nil {
		t.Err = err.Error()
		how += " (" + t.Err + ")"
	}
	m.TellStarter(t, how, nil)
	if t.Tester {
		m.TesterGone(t.Owner(), t, "has stopped", nil)
	}
	if err != nil || ran < leftAfter || m.Quitting || t.ReviewOf != nil || t.Handoff != nil {
		return nil // with a handoff waited for, CheckHandoff goes on without it
	}
	o := t.Owner()
	if t == o {
		return m.Tell(AgentLeftMsg{T: m.Ref(t)})
	}
	if p := t.PaneOf(); p != nil && t.Review == nil {
		// One under review keeps its pane: closing it would end the review.
		return m.ClosePane(o, p, nil)
	}
	return nil
}

// onReport takes a request or report from an agent.
func (m *Core) OnReport(msg hooks.Report) Cmd {
	msg = m.Vouch(msg)
	if t := m.AgentByHook(msg.Pane); t != nil {
		t.Heard = true // it reaches nerdr, whatever it asks
	}
	if why := m.SandboxRefusal(msg); why != "" {
		Answerer(msg)(hooks.Answer{Err: why})
		return nil
	}
	switch msg.Method {
	case hooks.Spinoff:
		return m.OnSpinoff(msg)
	case hooks.SpinoffPrompt:
		return m.OnSpinoffPrompt(msg)
	case hooks.Handoff:
		return m.OnHandoff(msg)
	case hooks.Review:
		return m.OnReview(msg)
	case hooks.RequestReview:
		return m.OnReady(msg)
	case hooks.Tester:
		return m.OnTester(msg)
	case hooks.Message:
		return m.OnMessage(msg)
	case hooks.NewAgent:
		return m.OnNewAgent(msg)
	case hooks.Usage:
		m.OnUsage(msg)
		return nil
	case hooks.Query:
		return m.OnQuery(msg)
	case hooks.Terminal:
		return m.OnTerminal(msg)
	case hooks.Close:
		return m.OnClose(msg)
	case hooks.NewTab:
		return m.OnNewTab(msg)
	case hooks.Schedule:
		return m.OnSchedule(msg)
	case hooks.Repos:
		return m.OnRepoAdd(msg)
	case hooks.Status:
		m.OnStatus(msg)
		return nil
	case hooks.Plugin:
		return m.OnPlugin(msg)
	}
	return m.OnHook(msg)
}
