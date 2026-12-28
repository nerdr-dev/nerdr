package review

// context.go holds what belongs to the selected worktree beyond its files —
// its PR, the watch core keeps on it — much of it loaded in the
// background.

import (
	"github.com/nerdr-dev/nerdr/internal/forge"
	"github.com/nerdr-dev/nerdr/internal/order"
	"github.com/nerdr-dev/nerdr/internal/walkthrough"
	"github.com/nerdr-dev/nerdr/internal/why"

	tea "charm.land/bubbletea/v2"
)

// switchWorktree moves the panel to the worktree selected, if it is
// another, and reports whether it was. The base, the notes and the reading
// order are left empty, for the caller to read in the background.
func (m *Model) switchWorktree() bool {
	wt := ""
	if m.wtIdx >= 0 && m.wtIdx < len(m.worktrees) {
		wt = m.worktrees[m.wtIdx].Path
	}
	if wt == m.curWT {
		return false
	}
	m.curWT = wt
	// A read of the file list of the worktree left behind is let go when
	// it comes (onFiles): the next is not to wait for it.
	m.filesBusy, m.filesAgain = false, false
	m.walkWanted = "" // a walkthrough asked for elsewhere does not open here
	m.watching = false
	m.ctxLoad = ""
	m.err = nil
	m.stamps = nil
	m.fileStats = nil
	m.recent = map[string]int{}
	m.prConvCursor, m.prConvViewTop = 0, 0
	m.resetFilesPane()
	m.expanded = map[string]bool{}
	m.diffMode = diffModeHunk
	m.peek = nil
	m.jumpHistory = nil
	if wt == "" {
		m.baseRef = ""
		m.pr, m.prOK, m.prMsg = forge.PR{}, false, ""
		m.whyIndex = why.Index{}
		m.orderIndex = order.Index{}
		m.setWalk(walkthrough.Walkthrough{}, false, false)
		return true
	}
	// The PR lookup (a network round trip) runs in the background — see
	// loadContextCmd — so moving between worktrees doesn't freeze the
	// screen while it finishes.
	m.pr, m.prOK, m.prMsg = forge.PR{}, false, "looking up the PR…"
	m.ctxLoad = wt
	m.baseRef = ""
	m.whyIndex = why.Index{}
	m.orderIndex = order.Index{}
	m.setWalk(walkthrough.Walkthrough{}, false, false)
	return true
}

// worktreeContextMsg carries what loadContextCmd found for worktree wt.
type worktreeContextMsg struct {
	wt    string
	pr    forge.PR
	prOK  bool
	prMsg string
	noGh  bool // gh is not installed
}

// loadContextCmd asks GitHub for the worktree's PR: the part of a
// worktree's context too slow to do while the key is held.
func loadContextCmd(src Source, wt string) tea.Cmd {
	return func() tea.Msg {
		msg := worktreeContextMsg{wt: wt}
		msg.pr, msg.prOK, msg.prMsg = src.CurrentPR(wt)
		msg.noGh = !src.GhAvailable()
		return msg
	}
}

// watchedPollTicks is how many ticks pass between polls of the files while
// a watch is in place: a safety net, not how changes are found.
const watchedPollTicks = 20

// WatchMsg asks nerdr to watch worktree Wt for changes, the one the panel
// shows, in place of the one before; "" for none. nerdr tells the panel
// whether the watch is in place (Watching), and each change (Changed).
type WatchMsg struct{ Wt string }

// Watching tells the panel whether the watch on worktree wt is in place:
// with it, the files are refreshed when it reports a change, and polled
// only now and then.
// A watch put on another worktree of the machine, which watches one at a
// time, ends the panel's own: it reads its worktree as it comes again.
func (m Model) Watching(wt string, ok bool) Model {
	switch {
	case wt == m.curWT:
		m.watching = ok
	case ok:
		m.watching = false
	}
	return m
}

// Changed is the watch on worktree wt reporting a change.
func (m Model) Changed(wt string) (Model, tea.Cmd) {
	if wt != m.curWT {
		return m, nil // a worktree left behind
	}
	return m, tea.Batch(m.refreshIfShown(), m.lookForWalk())
}
