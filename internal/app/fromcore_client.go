package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/fleet"
)

// What core tells and asks the TUI; see core.Client. What changes the TUI's
// own state counts in Gen, as core's changes do: see reviewReuse.

// Tell takes an event of core's, there and then, with Mu held.
func (m *Model) Tell(ev core.Event) core.Cmd {
	switch ev := ev.(type) {
	case core.MessagesQueuedMsg:
		return toCore(m.onQueued(ev))
	case core.ToastMsg:
		m.toast(m.expandKeys(string(ev)))
	case core.NoticeMsg:
		m.Notice(m.expandKeys(string(ev)))
	case core.HistoryMsg:
		m.addHistory(ev.Cat, m.expandKeys(ev.Text))
	case core.LightMsg:
		if a := m.fleet.ByRef(ev.A); a != nil {
			m.notifyChange(a, ev.Visible, ev.Now)
		}
	case core.ReviewNewsMsg:
		m.fleet.Bump()
		if t := m.fleet.ByRef(ev.T); t != nil {
			m.notifyReview(t, ev.Text)
		}
	case core.ReviewMsg:
		m.fleet.Bump()
		return toCore(m.pinReview())
	case core.PaneOpenedMsg:
		m.fleet.Bump()
		if t, p := m.fleet.PaneByRef(ev.P); t != nil {
			return toCore(m.focusPane(t, p))
		}
	case core.PaneClosedMsg:
		m.fleet.Bump()
		if t := m.fleet.ByRef(ev.T); t != nil {
			m.paneClosed(t, ev.P)
		}
	case core.PanesMsg:
		m.fleet.Bump()
		m.resizePanes()
	case core.LayoutMsg:
		m.fleet.Bump()
		return toCore(m.resize())
	case core.SetupAnsweredMsg:
		return toCore(m.setupAnswered(ev.Token))
	case core.PluginFactsMsg:
		return toCore(m.onPluginJob(ev.Job, ev))
	case core.PluginAllowedMsg:
		return toCore(m.onPluginJob(ev.Job, ev))
	case core.UsageMsg:
		m.onUsage(ev)
	case core.CallsMsg:
		return toCore(m.onCalls(ev))
	case core.PromptsMsg:
		m.onSent(ev)
	case core.ConversationsReadMsg, core.SearchHitsMsg:
		return toCore(m.onSearchAnswer(ev))
	case core.ConfigSavedMsg:
		return toCore(m.onConfigSaved(ev))
	case core.ConfigTextMsg:
		m.onConfigText(ev)
	case core.ContextMsg:
		m.onContext(ev)
	case core.ContextFileMsg:
		m.onContextFile(ev)
	case core.WatchingMsg:
		// The machine's one watch: the panels on it showing another
		// worktree have lost theirs to it, and read theirs as they come.
		m.eachPanelOn(m.tellingOn(), func() tea.Cmd {
			m.review = m.review.Watching(ev.Wt, ev.OK)
			return nil
		})
	case core.WorktreeChangedMsg:
		return toCore(m.eachPanelOn(m.tellingOn(), func() tea.Cmd {
			var c tea.Cmd
			m.review, c = m.review.Changed(ev.Wt)
			return c
		}))
	case core.UnseenMsg:
		if t := m.fleet.ByRef(ev.T); t != nil && t == m.Cur() {
			m.review = m.review.SetUnseen(t.Unseen)
		}
		if t := m.fleet.ByRef(ev.T); t != nil {
			m.eachView(func(vt *core.Tab, _ *core.PaneTab) tea.Cmd {
				if vt == t {
					m.review = m.review.SetUnseen(t.Unseen)
				}
				return nil
			})
		}
	case core.MoveChunkMsg, core.MovePutMsg:
		// A move's, or a part's commits carried to another machine.
		return toCore(tea.Batch(m.onMove(ev), m.onSpinoffRun(ev)))
	case core.MoveCheckMsg, core.MoveLookMsg, core.MovePackedMsg, core.MoveLandedMsg:
		return toCore(m.onMove(ev))
	case core.SpinoffHeldMsg, core.SpinoffPackedMsg, core.SpinoffLandedMsg:
		return toCore(m.onSpinoffRun(ev))
	case core.SpinoffFoundMsg:
		return toCore(m.spinoffFound(ev))
	case core.ChangesMsg:
		m.onCommitFiles(ev)
	case core.ReposScannedMsg:
		return toCore(m.rescanned())
	case core.ScheduleSavedMsg:
		m.onScheduleSaved(ev)
	case core.RepoMadeMsg:
		return toCore(m.repoMade(ev))
	case core.RepoCheckedMsg:
		m.onRepoChecked(ev)
	case core.ReviewReadMsg:
		for _, k := range m.askers() {
			k.Answer(ev.Job, ev.A) // the one whose job it is
		}
	case core.PlanMsg, core.IssueMsg, core.SetupProgressMsg, core.WorktreesMadeMsg:
		return toCore(m.wizardAnswer(ev))
	case core.CheckoutMsg, core.ForkFetchedMsg:
		return toCore(m.prAnswer(ev))
	case core.RepoPRsMsg:
		m.onWizardPRs(ev)
	case core.PRFetchedMsg:
		m.onPRFetched(ev)
	case core.CloseInfoMsg:
		m.onCloseInfo(ev)
	case core.BranchDoneMsg:
		return toCore(m.prDone(ev))
	case core.SpinoffFailedMsg:
		if t := m.fleet.ByRef(ev.T); t != nil {
			return toCore(m.spinoffFailed(t, ev.Part, ev.Branch, ev.Err))
		}
	case core.SpinoffNextMsg:
		if t := m.fleet.ByRef(ev.T); t != nil {
			return toCore(m.spinoffMoved(t, ev.Left))
		}
	case core.ReposDoneMsg:
		if t := m.fleet.ByRef(ev.T); t != nil {
			return toCore(m.reposDone(t, ev.Text))
		}
	case core.TypedInMsg:
		if a := m.fleet.ByRef(ev.A); a != nil {
			if ev.Token == "" {
				m.typedInto = a
			} else if try, ok := m.briefTries[ev.Token]; ok {
				delete(m.briefTries, ev.Token)
				return toCore(m.briefTyped(a, try, ev))
			} else if !strings.HasPrefix(ev.Token, savedToken) {
				// Given up on (briefTryFor): the user is at something else.
				m.toast("the prompt you sent before has reached " + a.Owner().Name)
				if !ev.Enter {
					return nil
				}
				return toCore(enterAfter(a, ev.Token))
			}
			return toCore(m.typedIn(a, ev.Enter, ev.Token))
		}
	case core.StartedMsg:
		// Back at the top of a fresh program, which has the keyboard if its
		// pane does.
		a := m.fleet.ByRef(ev.A)
		if a == nil {
			break
		}
		m.tl(a).scroll = 0
		if o := a.Owner(); o == m.Cur() && m.focused(o) == a.PaneOf() {
			if pr := m.program(a.PaneOf()); pr != nil {
				pr.Focus(true)
			}
		}
	case core.AgentLeftMsg:
		m.fleet.Bump()
		if t := m.fleet.ByRef(ev.T); t != nil {
			return toCore(m.agentLeft(t))
		}
	case core.TermsMsg:
		m.fleet.Bump()
		if t := m.fleet.ByRef(ev.T); t != nil {
			m.focusTerms(t)
		}
	case core.SwitchedMsg:
		m.fleet.Bump()
		m.stopScrolling()
		m.setFocus(core.FocusAgent)
	case core.IssuesMsg:
		m.fleet.Bump()
		m.applyIssues()
	case core.IssueNewsMsg:
		m.fleet.Bump()
		m.tellIssueNews(ev.News)
	case core.IssuesDueMsg:
		return toCore(m.refreshAllIssues(false))
	case core.PRsMsg:
		m.fleet.Bump()
		m.applyPRs()
	case core.PRNewsMsg:
		m.fleet.Bump()
		m.tellPRNews(ev.News)
	case core.AutoMsg:
		m.fleet.Bump()
		m.tellAuto(ev)
	case core.PRMarkMsg:
		m.fleet.Bump()
		m.review.SetPRNews(len(m.tabOn().Core.PRWatch.News) > 0)
	case core.OverlapsMsg:
		m.fleet.Bump()
		m.shareOverlaps()
	case core.DetectStartMsg:
		m.look()
	case core.DetectDoneMsg:
		return toCore(m.detected(ev.Now))
	case core.AskMsg:
		m.fleet.Bump()
		switch ev.Q.Kind {
		case core.AskRepoSetup:
			m.askRepoSetup(ev.Q)
		case core.AskPluginRun, core.AskRepoAdd:
			// Shown in its agent's tab, once that is the active one: see
			// askPluginRuns.
		}
	case core.AnsweredMsg:
		m.fleet.Bump()
		m.askAnswered(m.tellingOn(), ev.ID)
	case core.SpinoffAskMsg:
		m.fleet.Bump()
		if t := m.fleet.ByRef(ev.T); t != nil {
			return toCore(m.openSpinoff(t))
		}
	case core.SpinoffPromptMsg:
		m.fleet.Bump()
		if t := m.fleet.ByRef(ev.T); t != nil {
			return toCore(m.spinoffPrompted(t))
		}
	case core.SwitchAskMsg:
		m.fleet.Bump()
		return toCore(m.openSwitchAgent())
	case core.PluginUIStartedMsg:
		m.fleet.Bump()
		// The key is the same for a global plugin in one folder on each
		// machine: only the panels of the machine that told it are its.
		from := m.tellingOn()
		started := func(on *fleet.Machine) {
			if on == from && m.plugins.uiFocus == ev.Key {
				m.pluginUIFocus(m.panelTab()) // started again in place of the one it had
			}
		}
		started(m.pluginsOn())
		m.eachView(func(t *core.Tab, _ *core.PaneTab) tea.Cmd { started(m.machineOf(t)); return nil })
	case core.PluginUIGoneMsg:
		m.fleet.Bump()
		from := m.tellingOn()
		gone := func(on *fleet.Machine) {
			if on == from && m.plugins.uiFocus == ev.Key {
				m.plugins.uiFocus = ""
			}
		}
		gone(m.pluginsOn())
		m.eachView(func(t *core.Tab, _ *core.PaneTab) tea.Cmd { gone(m.machineOf(t)); return nil })
	case core.PluginRunMsg:
		m.fleet.Bump()
		if t, run := m.fleet.ByRef(ev.T), m.tellingOn().Core.PluginRuns.ByID[ev.Run]; t != nil && run != nil {
			return toCore(m.showPluginRun(t, ev.P, run))
		}
	}
	return nil
}

// expandKeys puts the keys in a text of core's, as this TUI has them.
func (m *Model) expandKeys(s string) string { return core.ExpandKeys(s, m.pk, m.screenKey) }

func (m *Model) Front() core.TabRef { return m.fleet.Ref(m.Cur()) }

func (m *Model) TabShown(r core.TabRef) bool {
	t := m.fleet.ByRef(r)
	return t != nil && m.tabShown(t)
}

func (m *Model) AgentVisible(r core.TabRef) bool {
	a := m.fleet.ByRef(r)
	return a != nil && m.agentVisible(a)
}

func (m *Model) Layout() core.Layout { return m.layout() }

func (m *Model) Sight() core.Sight {
	return core.Sight{Keyboard: m.fleet.Ref(m.CurAgent()), Beside: m.fleet.Ref(m.splitTab()), IssuesShown: m.issuesShown(), PRsShown: m.prsShown()}
}

func (m *Model) ShellSize(tr core.TabRef, pr core.PaneRef) (int, int) {
	t := m.fleet.ByRef(tr)
	if o, p := m.fleet.PaneByRef(pr); t != nil && o != nil {
		return m.shellSize(t, p)
	}
	return 0, 0
}

func (m *Model) TabSize(r core.TabRef) (int, int) {
	if a := m.fleet.ByRef(r); a != nil {
		return m.tabSize(a)
	}
	return 0, 0
}

func (m *Model) DialogClosed() bool { return m.dialogClosed() }
