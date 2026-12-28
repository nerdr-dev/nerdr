package review

import (
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/nerdr-dev/nerdr/internal/browser"
	"github.com/nerdr-dev/nerdr/internal/forge"
	"github.com/nerdr-dev/nerdr/internal/git"
	"github.com/nerdr-dev/nerdr/internal/linecomments"
	"github.com/nerdr-dev/nerdr/internal/order"
	"github.com/nerdr-dev/nerdr/internal/why"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

type focus int

const (
	focusFiles focus = iota
	focusDiff
)

// diffMode selects how the diff pane renders the currently selected file.
type diffMode int

const (
	diffModeHunk    diffMode = iota // default: unified diff with limited context
	diffModeOld                     // full pre-change content, unmarked
	diffModeNewFull                 // full current content, changes still marked
)

// refreshInterval is how often the file list is polled. A var only so
// tests can shorten it.
var refreshInterval = 1500 * time.Millisecond

type tickMsg struct{}

type editorDoneMsg struct{}

// toastMsg carries a line of feedback from a background command.
type toastMsg struct{ text string }

type Model struct {
	// src is what the panel reads the repositories through.
	src Source
	// name is the panel's own, before its file list's title: nerdr's
	// name for its pane, when a tab has more than one.
	name string
	// fixed keeps the panel on its screen: m and the menu do not move
	// it, as in a pane of nerdr's for one screen.
	fixed bool

	cwd string

	repos      []git.Repo
	repoIdx    int
	worktrees  []git.Worktree
	wtIdx      int
	pinCounts  []int    // files each pinned worktree changes; see SetPinCounts
	onRepoBar  bool     // the file list's cursor is on the repositories' bar
	side       paneSide // where F1's file list is beside an agent
	alone      bool     // no agent beside the panel (SetAlone)
	diffColors string   // the scheme changes are drawn in; see colors.go
	// hidden is set by nerdr while the panel is not on screen; see
	// SetShown. Off F1, or hidden, the file list is not refreshed, only
	// marked stale, and refreshed on coming back.
	hidden     bool
	filesStale bool
	// A refresh of the file list, and a load of the diff, run in the
	// background (see files.go); the tokens tell an answer still wanted
	// from one overtaken.
	filesToken, diffToken int
	// diffLatest is diffToken, for the loads in the background to see
	// they have been overtaken and give up; shared by the model's copies.
	diffLatest            *atomic.Int64
	filesBusy, filesAgain bool
	// diffPending is set while a diff is being loaded; diffAim is where
	// the cursor goes when it comes, nil to keep it; diffSlow is set once
	// it takes a while.
	diffPending bool
	diffAim     *diffAim
	diffSlow    bool
	files       []git.FileStatus
	tree        []*treeNode
	cursor      int
	// filesViewTop is the file list's first visible row, as diffViewTop is
	// the diff's; see syncLists.
	filesViewTop int
	expanded     map[string]bool
	unseen       map[string]map[string]bool
	recent       map[string]int
	// stamps are the changed files' write stamps at the last refresh; see
	// Source.Stamps.
	stamps      map[string]string
	diff        string
	diffLines   []diffLine
	rows        *rowCache // how diffLines wrap, kept between frames; see rowCache
	diffCursor  int
	diffViewTop int // first visible row; persists so the cursor can move within the current view before it scrolls
	diffMode    diffMode
	curWT       string

	baseRef  string
	showBase bool

	// fileStats is the lines each changed file adds and removes, as the
	// file list shows them; shared is the other tabs changing the same
	// files, by repository and path (see SetShared).
	fileStats map[string]git.LineCount
	shared    map[string][]string

	toast      string
	toastTicks int

	overview  bool
	ovItems   []ovItem
	ovCursor  int
	ovViewTop int  // the first worktree visible
	ovToken   int  // which buildOverview a list or count belongs to
	ovListed  bool // the worktrees have been listed; see ovListMsg

	filter      string
	filtering   bool
	filterInput textinput.Model
	hideIgnored bool

	focus      focus
	width      int
	height     int
	err        error
	refreshing bool

	// projectVer is the version of the worktree's code as nerdr last read
	// it, 0 before (see Source.LoadProject); imports is the import graph
	// among the changed files read from it, which groups the tree.
	projectVer int
	imports    map[string][]string
	// ctxLoad is a worktree whose project and PR are still to be loaded;
	// see Update.
	ctxLoad string
	// projectLoad is set while the selected worktree's project is being
	// read again in the background; see refreshFiles.
	projectLoad bool
	// watching is set while nerdr's watch on the selected worktree is in
	// place, so its files are refreshed when something happens rather
	// than polled for; without it the tick polls. watchAsked is the
	// worktree last asked to be watched; see WatchMsg.
	watching   bool
	watchAsked string
	// pollTicks counts ticks since the files were last polled with a
	// watch in place; see tickMsg.
	pollTicks int
	// pinPending is set while the worktree pinned last is still to be
	// shown, as the panel was not on screen; pinToken tells the reads of
	// one pinned apart from those of the one before. See loadPinned.
	pinPending bool
	pinToken   int

	pr    forge.PR
	prOK  bool
	prMsg string
	noGh  bool // gh is not installed, as the PR's last reading found

	// mode is the top-level menu selection. The PR screen (F2) shows pr,
	// the worktree's own; these are its cursor and what it is waiting on.
	mode       uiMode
	prToken    int // identifies the in-flight reload, so stale replies are dropped
	lastPRLoad time.Time
	// prEvery is how often the shown pull request is read again from
	// GitHub; prRefreshInterval when not set.
	prEvery       time.Duration
	prConvViewTop int
	prConvCursor  int  // which conversation block is selected
	prBusy        bool // reading a failed build's log for f
	// prShown is which of F2's views is on; nerdr draws all your pull
	// requests and the issues. prNews and issueNews are
	// whether nerdr has news of them not seen yet, marked on F2.
	prShown   PRView
	prNews    bool
	issueNews bool
	// branch is what nerdr says about the tab's branches, shown above the
	// worktree's PR: where they stand, and the keys that push them and
	// open the pull request, which nerdr handles (see SetBranch).
	branch []string

	// orderIndex is the reading order an agent recorded for this branch's
	// change, and showOrder whether the file list follows it. Off leaves
	// the list exactly as it is without one.
	orderIndex order.Index
	showOrder  bool
	// walk is whether an agent wrote a walkthrough of this branch's
	// change, which g opens. walkWanted is the worktree g asked its agent
	// for one in, for nerdr to open it when it is written: g once, not
	// once to ask and again to look. walkNudged is g pressed again while
	// the agent writes it: once more asks anew, for an agent that never
	// will. walkKey tells one walkthrough from the next, and walkBefore
	// is the one there was when G asked for a new one, which does not
	// open as the new one. walkOld is the change moved on since it was
	// written.
	walk       bool
	walkKey    string
	walkBefore string
	walkOld    bool
	walkWanted string
	walkNudged bool
	// guideWanted is g x pressed before the tab's worktree was read, as
	// it is not while the panel is off screen: it is done once it is.
	guideWanted bool
	// folderTree lists the files in their folders, as GitHub does,
	// instead of by reading order or imports (t). showFolder puts the
	// folder behind a file's name where the reading order has a line on
	// it, instead of that line (d).
	folderTree bool
	showFolder bool

	// whyIndex holds the rationale notes agents wrote for this worktree.
	whyIndex why.Index

	// comments is where the user's comments on lines are kept, shared
	// with nerdr's other panels, and commentsVer the version of it the
	// diff's rows were drawn from; see comments.go. commenting is set
	// while one is written in commentInput, commentDraft.
	comments    *linecomments.Store
	commentsVer int
	// pinGen counts the pins the panel has had (see Pin): what was read
	// under one is not taken under the next.
	pinGen       int
	commenting   bool
	commentInput textinput.Model
	commentDraft *commentDraft

	// zoomed expands the focused pane to fill the window, for reading a
	// long diff or a long answer without the other panes taking the space.
	zoomed bool

	// dragging is the pane whose scrollbar is being dragged, in dragRect,
	// its column header dragHeader rows; see scrollbar.go.
	dragging   scrollPane
	dragRect   rect
	dragHeader int

	// diffSel is the diff's lines chosen with the mouse, from the line
	// pressed on to the one dragged to, in selRect with selHeader rows
	// above its content while the button is held (selecting); see
	// select.go.
	diffSel   lineSpan
	selecting bool
	selRect   rect
	selHeader int

	// diffOf is the file the lines in the diff are of, which is not yet
	// the one shown while that is read.
	diffOf diffSide

	// markedName is the name marked in the diff, findToken the last search for
	// one, and pressedMarked whether the button went down on what was
	// marked already, to be followed when it is let go; see names.go.
	markedName    nameMark
	findToken     int
	pressedMarked bool

	// peek, when set, shows an arbitrary file's current content in the diff
	// pane instead of the tree-selected file — used when jumping to a
	// reference in a file that isn't part of the changed-file tree.
	peek        *peekTarget
	jumpHistory []jumpState

	spinner spinner.Model
	// spinning is whether the spinner's tick is running. It runs only while
	// refreshing, when the spinner is shown: each tick redraws the screen.
	spinning bool

	// wideKey is the keys that make the panel as wide as the window, for
	// its hints: nerdr's, after its prefix.
	wideKey string
	// screenKeys name the screens in the menu in place of F1 to F5, and
	// screensHint says how they are pressed; see SetScreenKeys.
	screenKeys  []string
	screensHint string
	// menuOn is set while the panel is kept open, when it has its own
	// menu row in place of nerdr's column; see SetMenu.
	menuOn    bool
	pins      []Pin
	unfocused bool
	// prOnRepos is set while the cursor is on the list of repositories
	// above the PR in F2, in a tab on several: ↑ ↓ pick one there.
	prOnRepos bool
}

func (m Model) Init() tea.Cmd {
	return tickCmd()
}

// tickCmd schedules the next refresh tick. Re-issued on every tick — see
// the tickMsg branch of Update.
func tickCmd() tea.Cmd {
	return tea.Every(refreshInterval, func(time.Time) tea.Msg { return tickMsg{} })
}

// Update hands msg to update, then starts loading a worktree's context if
// handling it moved to a new one. The move can happen almost anywhere, deep
// in code that has no command to return, so it is picked up here instead.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	nm, cmd := m.update(msg)
	mm, ok := nm.(Model)
	if !ok {
		return nm, cmd
	}
	mm.syncComments()
	mm.syncLists()
	if (mm.refreshing || mm.diffSlow) && !mm.spinning {
		mm.spinning = true
		cmd = tea.Batch(cmd, mm.spinner.Tick)
	}
	if mm.curWT != mm.watchAsked {
		wt := mm.curWT
		mm.watchAsked = wt
		cmd = tea.Batch(cmd, func() tea.Msg { return WatchMsg{Wt: wt} })
	}
	if mm.ctxLoad == "" {
		return mm, cmd
	}
	wt := mm.ctxLoad
	mm.ctxLoad = ""
	return mm, tea.Batch(cmd, loadContextCmd(m.src, wt))
}

func (m Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case ovListMsg:
		return m, m.onOverviewList(msg)

	case ovStatsMsg:
		if msg.token != m.ovToken || len(msg.stats) != len(m.ovItems) {
			return m, nil // counts for an overview that has been rebuilt
		}
		for i, st := range msg.stats {
			it := &m.ovItems[i]
			it.files, it.add, it.del, it.counted = st.files, st.add, st.del, true
		}
		return m, nil

	case worktreeContextMsg:
		if msg.wt != m.curWT {
			return m, nil // the cursor has moved on to another worktree
		}
		m.projectVer = msg.projectVer
		m.pr, m.prOK, m.prMsg, m.noGh = msg.pr, msg.prOK, msg.prMsg, msg.noGh
		m.lastPRLoad = time.Now()
		// The tree groups files by the project's imports.
		return m, m.readImports()

	case projectMsg:
		if msg.wt != m.curWT {
			return m, nil // a worktree left behind; its load was forgotten
		}
		m.projectLoad = false
		if m.projectVer == 0 || msg.version == m.projectVer {
			return m, nil
		}
		m.projectVer = msg.version
		return m, m.readImports()

	case importsMsg:
		if msg.wt != m.curWT || msg.version != m.projectVer {
			return m, nil
		}
		m.imports = msg.imports
		if m.peek == nil {
			path, _ := m.currentFile()
			m.rebuildTree(path)
		}
		return m, nil

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height

	case diffSettledMsg:
		if msg.token == m.diffToken {
			return m, m.loadDiff()
		}
		return m, nil

	case diffSlowMsg:
		if msg.token == m.diffToken && m.diffPending {
			m.diffSlow = true
		}

	case spinner.TickMsg:
		if !m.refreshing && !m.diffSlow {
			m.spinning = false
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case tickMsg:
		m.decay()
		m.comments.Refresh() // another nerdr may have written some
		// tea.Every is a one-shot timer, so the next tick has to be asked
		// for here. Without it the whole poll stops after its first firing:
		// no live refresh, and the ● markers never decay.
		// With a watch the files are refreshed when it reports a change;
		// the tick still polls now and then, in case it missed one.
		var refresh tea.Cmd
		m.pollTicks++
		if !m.watching || m.pollTicks >= watchedPollTicks {
			m.pollTicks = 0
			refresh = m.refreshIfShown()
		}
		// A walkthrough asked for while the panel is off screen is looked
		// for on every tick too: the watch may not be on its worktree, or
		// may not see where it is kept.
		refresh = tea.Batch(refresh, m.lookForWalk())
		return m, tea.Batch(refresh, m.autoRefresh(), tickCmd())

	case walkMsg:
		return m, m.onWalk(msg)

	case filesMsg:
		return m, m.onFiles(msg)

	case pinnedMsg:
		return m, m.onPinned(msg)

	case diffMsg:
		m.onDiff(msg)
		return m, nil

	case foundMsg:
		return m, m.onFound(msg)

	case commentsReadyMsg:
		return m, m.onCommentsReady(msg)

	case CommentsSentMsg:
		m.onCommentsSent(msg)
		return m, nil

	case editorDoneMsg:
		return m, m.refreshFiles()

	case toastMsg:
		m.setToast(msg.text)
		return m, nil

	case prReloadMsg:
		if msg.token != m.prToken || msg.wt != m.curWT {
			return m, nil // superseded, or about a worktree left behind
		}
		m.pr, m.prOK, m.prMsg, m.noGh = msg.pr, msg.ok, msg.msg, msg.noGh
		return m, nil

	case prFixMsg:
		m.prBusy = false
		if msg.err != nil {
			m.setToast(msg.err.Error())
			return m, nil
		}
		text := fixPrompt(msg.pr, msg.logs)
		return m, func() tea.Msg { return AgentMsg{Dir: msg.wt, Text: text} }

	case tea.MouseMsg:
		return m, m.handleMouse(msg)

	case tea.PasteMsg:
		// Pasted text goes into the comment or the filter being typed,
		// and runs no command.
		switch {
		case m.commenting:
			return m.handleCommentKey(msg)
		case m.filtering:
			return m.handleFilterKey(msg)
		}
		return m, nil

	case tea.KeyPressMsg:
		sel := m.diffSel
		m.diffSel = lineSpan{} // a key may move or change the lines it is of
		if m.commenting {
			switch msg.String() {
			case "f1", "f2", "f3", "f4", "f5":
				m.closeCommentInput() // the key goes on to the menu
			default:
				return m.handleCommentKey(msg)
			}
		}
		if m.filtering {
			switch msg.String() {
			case "f1", "f2", "f3", "f4", "f5":
				m.filtering = false // the filter stays, as with enter; the key goes on to the menu
			default:
				return m.handleFilterKey(msg)
			}
		}
		if mode, ok := m.keyMode(msg.String()); ok {
			m.overview = false
			return m, m.setMode(mode)
		}
		if m.overview {
			return m.handleOverviewKey(msg)
		}
		// The menu is above everything else, so its keys work in either
		// mode and are checked first.
		switch msg.String() {
		case "m":
			// The same menu without a function key: on a Mac laptop those
			// are the brightness and volume keys unless the system setting
			// is changed, so F1 alone would make the menu unreachable.
			modes := m.menuModes()
			next := modes[0]
			for i, mode := range modes {
				if mode == m.mode && i+1 < len(modes) {
					next = modes[i+1]
				}
			}
			return m, m.setMode(next)
		case "M":
			return m, nil // nerdr reads the terminal itself; see input.Router
		case "?":
			// ? is help everywhere in nerdr: its commands, keys and all.
			return m, func() tea.Msg { return HelpMsg{} }
		}
		if m.nerdrDraws() {
			// The shell has the keys while it runs; these arrive only
			// when it has exited, and nerdr handles enter. The messages'
			// keys are nerdr's.
			if k := msg.String(); k == "q" || k == "esc" || k == "ctrl+c" {
				return m, m.quit()
			}
			return m, nil
		}
		if m.mode == modePRs {
			if cmd, handled := m.handlePRKey(msg.String()); handled {
				return m, cmd
			}
			// Nothing else falls through: the review layout's keys act on
			// panes that aren't on screen, and silently toggling the base
			// diff or the file filter from here would only surprise.
			if k := msg.String(); k == "q" || k == "esc" || k == "ctrl+c" {
				return m, m.quit()
			}
			return m, nil
		}
		if m.onRepoBar {
			if m.focus != focusFiles || !m.hasRepoBar() {
				m.onRepoBar = false
			} else if cmd, ok := m.repoBarKey(msg.String()); ok {
				return m, cmd
			}
		}
		switch msg.String() {
		case "ctrl+c", "q":
			return m, m.quit()

		case "up", "k":
			if m.focus == focusFiles && m.cursor == 0 && m.hasRepoBar() {
				m.onRepoBar = true
				return m, nil
			}
			m.move(-1)
			return m, m.onFocusMove()

		case "down", "j":
			m.move(1)
			return m, m.onFocusMove()

		case "shift+up", "shift+down":
			// Lines chosen from the keyboard, as with the mouse: for r.
			if m.focus != focusDiff {
				return m, nil
			}
			if !sel.on {
				sel = lineSpan{from: m.diffCursor, to: m.diffCursor, on: true}
			}
			if msg.String() == "shift+up" {
				m.move(-1)
			} else {
				m.move(1)
			}
			sel.to = m.diffCursor
			m.diffSel = sel
			return m, nil

		case "pgup":
			m.page(-1)
			return m, nil

		case "pgdown":
			m.page(1)
			return m, nil

		case "right", "enter", "l":
			if m.focus == focusFiles {
				if m.openOrDescend(msg.String() == "enter") {
					return m, m.loadFocus()
				}
				return m, nil
			}
			if m.focus == focusDiff {
				if c, ok := m.commentAt(m.diffCursor); ok && msg.String() == "enter" {
					return m, m.editComment(c)
				}
				if cmd, ok := m.jumpToSelected(); ok {
					return m, cmd
				}
				if m.openWhyDetail() {
					return m, nil
				}
				if msg.String() == "enter" {
					return m, m.follow()
				}
				m.stepName(1)
				return m, nil
			}
			m.focusRight()
			return m, m.loadFocus()

		case "f":
			if m.focus == focusDiff {
				return m, m.followUses()
			}
			return m, nil

		case "u":
			return m, m.jumpBack()

		case "left", "esc", "h":
			if msg.String() != "esc" && m.focus == focusFiles {
				rows := m.flatRows()
				if m.cursor >= 0 && m.cursor < len(rows) && rows[m.cursor].node.isDir {
					m.expanded[rows[m.cursor].node.path] = false
					return m, nil
				}
			}
			if m.focus <= focusFiles {
				if msg.String() == "esc" {
					return m, m.quit()
				}
				return m, nil
			}
			if m.closePlaces() || msg.String() != "esc" && m.stepName(-1) {
				return m, nil
			}
			m.focusLeft()
			return m, nil

		case "n":
			m.moveToNextFile(1)
			return m, m.loadDiff()

		case "p":
			m.moveToNextFile(-1)
			return m, m.loadDiff()

		case "b":
			return m, m.toggleBase()

		case "v":
			return m, m.cycleDiffMode()

		case "[":
			return m, m.cyclePin(-1)

		case "]":
			return m, m.cyclePin(1)

		case "w":
			return m, m.toggleOverview()

		case "c":
			return m, m.cycleDiffColors()

		case "L":
			return m, m.toggleSide()

		case "/":
			m.startFilter()
			return m, nil

		case "o":
			return m, m.openEditor()

		case "t":
			return m, m.cycleFileList()

		case "d":
			return m, m.toggleFolderNote()

		case "e":
			return m, m.explainFile()

		case "E":
			return m, m.askExplain()

		case "g":
			return m, m.openWalkthrough()

		case "G":
			return m, m.askWalk(false)

		case "i":
			prev, _ := m.currentFile()
			m.hideIgnored = !m.hideIgnored
			m.rebuildTree(prev)
			return m, m.loadDiff()

		case "a":
			return m, m.askSelected(false)

		case "s":
			return m, m.askSelected(true)

		case "r":
			return m, m.startComment(sel)

		case "x":
			m.deleteComment()
			return m, nil

		case "R":
			return m, m.sendComments()

		case "z":
			m.zoomed = !m.zoomed
			// The viewport is sized from the pane height, which just
			// changed, so re-sync the cursor against the new geometry.
			m.setDiffCursor(m.diffCursor)
			return m, nil
		}
	}

	return m, nil
}

// move shifts the cursor within the currently focused pane.
func (m *Model) move(delta int) {
	switch m.focus {
	case focusFiles:
		m.moveCursor(delta)
	case focusDiff:
		m.setDiffCursor(m.diffCursor + delta)
	}
}

// onFocusMove reloads content when the cursor changes the selected context.
func (m *Model) onFocusMove() tea.Cmd {
	if m.focus == focusFiles {
		return m.loadDiff()
	}
	return nil
}

func (m *Model) focusRight() {
	if m.focus < focusDiff {
		m.focus++
	}
}

func (m *Model) focusLeft() {
	if m.focus > focusFiles {
		m.focus--
	}
}

// loadFocus loads the data required by the currently focused pane.
func (m *Model) loadFocus() tea.Cmd {
	switch m.focus {
	case focusFiles:
		return m.refreshFiles()
	case focusDiff:
		return m.loadDiff()
	}
	return nil
}

// page moves the focused pane's cursor by one screenful, in whichever
// direction dir points.
func (m *Model) page(dir int) {
	m.scrollDiffTo(m.diffViewTop + dir*m.diffInnerHeight())
}

// openEditor asks nerdr to open the selected file in the user's editor.
func (m *Model) openEditor() tea.Cmd {
	path, line, ok := m.editorTarget()
	if !ok {
		return nil
	}
	dir := m.worktrees[m.wtIdx].Path
	return func() tea.Msg { return EditMsg{Dir: dir, File: path, Line: line} }
}

// editorTarget is the selected file, as a full path, and the line being
// read in it (0 for none): pressing o almost always means "fix this", and
// hunting the place back down in the editor is the whole cost the key
// exists to save.
func (m *Model) editorTarget() (string, int, bool) {
	path, ok := m.currentFile()
	if !ok || m.wtIdx < 0 || m.wtIdx >= len(m.worktrees) {
		return "", 0, false
	}
	full := filepath.Join(m.worktrees[m.wtIdx].Path, filepath.FromSlash(path))
	return full, max(m.currentNewLine(), 0), true
}

// moveCursor moves the cursor within the visible tree rows.
func (m *Model) moveCursor(delta int) {
	m.clearPeek()
	rows := m.flatRows()
	m.cursor = clamp(m.cursor+delta, 0, len(rows)-1)
}

// moveToNextFile moves the cursor to the next/previous file row (skipping
// directories), wrapping at the ends.
func (m *Model) moveToNextFile(delta int) {
	m.clearPeek()
	rows := m.flatRows()
	var files []int
	for i, r := range rows {
		if !r.node.isDir {
			files = append(files, i)
		}
	}
	if len(files) == 0 {
		return
	}
	pos := -1
	if delta > 0 {
		for i, fi := range files {
			if fi > m.cursor {
				pos = i
				break
			}
		}
		if pos == -1 {
			pos = 0
		}
	} else {
		for i := len(files) - 1; i >= 0; i-- {
			if files[i] < m.cursor {
				pos = i
				break
			}
		}
		if pos == -1 {
			pos = len(files) - 1
		}
	}
	m.cursor = files[pos]
}

// openOrDescend opens a directory (or toggles it for Enter), or descends into
// the diff pane on a file. It reports whether focus moved to the diff pane.
func (m *Model) openOrDescend(toggle bool) bool {
	rows := m.flatRows()
	if m.cursor < 0 || m.cursor >= len(rows) || !rows[m.cursor].node.isDir {
		m.focusRight()
		return true
	}
	n := rows[m.cursor].node
	m.expanded[n.path] = !toggle || !m.isExpanded(n)
	return false
}

// decay ages out transient state (toast and recent markers).
func (m *Model) decay() {
	if m.toastTicks > 0 {
		m.toastTicks--
		if m.toastTicks == 0 {
			m.toast = ""
		}
	}
	for k, v := range m.recent {
		if v <= 1 {
			delete(m.recent, k)
		} else {
			m.recent[k] = v - 1
		}
	}
}

func (m *Model) setToast(s string) {
	m.toast = s
	m.toastTicks = 4
}

// topPaneHeight returns the height of the repo/worktree/files/diff row —
// shared by View() (to lay out those panes) and the diff-pane cursor logic
// (to know the viewport height without re-rendering). h is m.height, or 0
// to use the same fallback View() uses when the terminal size is unknown.
func (m Model) topPaneHeight(h int) int {
	if h == 0 {
		h = 32
	}
	if m.zoomed {
		return h - m.statusRows() - m.menuRows()
	}
	topH := h - m.statusRows() - m.menuRows()
	if topH < 3 {
		topH = 3
	}
	return topH
}

// diffInnerWidth is the width of the diff pane's text, roughly: the pane
// less its border and gutter.
func (m Model) diffInnerWidth() int {
	return m.diffPaneWidth() - 2 - 8
}

// diffPaneWidth is the width the diff pane is drawn.
func (m Model) diffPaneWidth() int {
	W, H := m.width, m.height
	if W == 0 {
		W = 120
	}
	if H == 0 {
		H = 32
	}
	w := m.layout(W, H).diff.w
	if m.zoomed || w == 0 {
		w = W
	}
	return w
}

// diffView is the diff as the pane wraps it at its size now.
func (m Model) diffView() diffView {
	return newCachedDiffView(m.rows, m.diffLines, m.diffPaneWidth(), m.diffInnerHeight())
}

// diffInnerHeight returns the number of code rows actually visible in the
// diff pane (topPaneHeight minus its border/title rows), matching
// renderDiff's own innerH — needed to keep the cursor viewport in sync
// without re-rendering.
func (m Model) diffInnerHeight() int {
	paneH := m.topPaneHeight(m.height)
	if !m.zoomed {
		H := m.height
		if H == 0 {
			H = 32
		}
		// Its title is in the border (renderTitledDiff): one row more.
		paneH = m.embeddedLayout(m.width, H).diff.h - titledHeader
	}
	h := paneH - 3 - hintRows
	if h < 1 {
		return 1
	}
	return h
}

// setDiffCursor moves the diff-pane cursor to v (clamped to the valid
// range) and adjusts the persisted viewport (diffViewTop) by the minimum
// amount needed to keep it visible: the cursor moves freely within the
// current view and only forces a scroll once it reaches the top/bottom
// edge, instead of the view re-centring on the cursor every time.
func (m *Model) setDiffCursor(v int) {
	m.diffCursor = clamp(v, 0, max(0, len(m.diffLines)-1))
	m.diffViewTop = m.diffView().fit(m.diffViewTop, m.diffCursor)
}

// openInBrowser opens url in the user's browser; see internal/browser.
func openInBrowser(url string) tea.Cmd {
	return func() tea.Msg {
		if err := browser.Open(url); err != nil {
			return toastMsg{browser.Command(url)[0] + ": " + err.Error()}
		}
		return toastMsg{"opened in the browser"}
	}
}

func clamp(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
