// Package app is nerdr's screen: a row of tabs, each an agent working in
// its own git worktrees, with the review panel beside it.
package app

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nerdr-dev/nerdr/internal/attach"
	"github.com/nerdr-dev/nerdr/internal/config"
	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/fleet"
	"github.com/nerdr-dev/nerdr/internal/input"
	"github.com/nerdr-dev/nerdr/internal/linecomments"
	"github.com/nerdr-dev/nerdr/internal/review"
	"github.com/nerdr-dev/nerdr/internal/reviewsource"
	"github.com/nerdr-dev/nerdr/internal/state"
	"github.com/nerdr-dev/nerdr/internal/statedir"
	"github.com/nerdr-dev/nerdr/internal/term"

	tea "charm.land/bubbletea/v2"
)

// Model is the whole program's state. It is used through a pointer: the
// panes' goroutines hold on to it (notify), so it must not be copied.
type Model struct {
	// fleet holds the cores the TUI shows, a machine's each: the TUI's
	// copy of core's state, which core.Connect keeps up to date, or core
	// itself when it runs in this process (NERDR_HOLDER=0). Core is
	// reached through it alone; see TestModelReachesCoreByFleet.
	fleet fleet.Fleet
	// laidRows and laidSide are the bar rows and the sidebar's width at
	// the end of the last Update, laidOut once they are; see Update.
	laidRows, laidSide int
	laidOut            bool
	// tabLooks and paneLooks are how the tabs and panes are shown; see
	// look.go.
	tabLooks  map[*core.Tab]*tabLook
	paneLooks map[*core.PaneTab]*paneLook
	// Active is the index in Tabs of the tab in front, the client's own:
	// core knows only what Front says.
	Active int
	// Loop runs core on its own goroutine, once the program has started; nil
	// in tests that drive Update by hand.
	Loop *core.Loop
	// skillsAsked is the tab whose skills core was last asked to look at,
	// at skillsAskedAt; see lookAtSkills.
	skillsAsked   string
	skillsAskedAt time.Time
	// reviewAsk is what the review panel reads the repositories through
	// when core is in another process: it asks core (core.ReadForReview).
	reviewAsk *reviewsource.Asker
	// reviewOn is the machine whose repositories reviewAsk asks: that of
	// the tab the panel shows. It is read by the panel's own goroutines.
	reviewOn atomic.Pointer[fleet.Machine]
	// telling is the machine whose core's event Tell takes, while it
	// does; nil for core in the TUI's process, which tells it itself: see
	// tellingOn.
	telling *fleet.Machine
	// chosen is the machine the dialog open was moved to (ctrl+o), nil
	// while it is the active tab's: see dialogOn. It goes with the dialog.
	chosen *fleet.Machine
	// moving is the move of a tab to another machine going on; see
	// move.go.
	moving *moveRun
	// spinoffRun is a part being made on another machine than its tab's;
	// see spinoffremote.go.
	spinoffRun *spinoffRun
	// spinoffParked are the spinoff dialogs, by their tab, waiting for a
	// part's prompt to make its tab on another machine, kept when they
	// close: the prompt comes to one all the same, and the user, back in
	// its tab, to it as they left it.
	spinoffParked map[core.TabRef]*spinoffDialog
	// tellFn gives the program what comes of a connection to a machine's
	// core, as NewRemote was given it: for the machines connected to
	// later.
	tellFn func(any)
	// dial connects to a server's core over ssh; see SetDial.
	dial Dialer
	// version is this nerdr's, the client's; see SetVersion.
	version string
	// loggingIn is the login to a server shown, while ssh runs; see
	// login.
	loggingIn *loginDialog
	// goneErr is why the TUI ended, its core gone; see GoneErr.
	goneErr string
	// closing is set once the TUI is ending of its own will: the
	// connection closing then is no news.
	closing bool
	// keysTo is the agent core was last told has the keyboard (KeysTo):
	// told again only when that changes, not after every message.
	keysTo     keysTarget
	prefixPage int
	// prefixAt is when the prefix was pressed: the hint shows once it has
	// waited hintDelay for the next key.
	prefixAt time.Time
	// keyTop is the first of the key panel's rows in sight.
	keyTop int
	// keyGroup is the group of commands the prefix went into ("i", say),
	// waiting for the command's key; "" at the top.
	keyGroup string
	// groupWalk is set while the group stays on after an arrow stepped
	// along the panes (t ←): a key that is none of its commands is then
	// typed to the pane walked to, as after walking along the tabs.
	groupWalk bool
	// groupBack is set while the prefix is on after esc out of a group: the
	// prefix then starts a new command, rather than cancel.
	groupBack bool

	// cfgMod is the config file's time when last taken in; restartNoted
	// the settings read only at start that the file has changed, and to
	// what, told once (see reloadConfig).
	cfgMod time.Time
	// cfgWhat names each change the TUI asked core to make to its config
	// file, by job, for a toast should it fail.
	cfgWhat      map[string]string
	restartNoted map[string]string
	router       *input.Router
	// clicks are the last clicks passed to a program, and to which: a copy
	// it makes just after is the user's (see checkCopied).
	clicks input.Inputs

	started time.Time // when the last input was first asked for: input counts from then
	// screenKeeper keeps the screen on, made the first time it is wanted;
	// screenErr is why it could not, as last told. See keepScreen.
	screenKeeper keeper
	screenErr    string

	// lastInGroup is the id of the tab last active in each group, so
	// moving to a group returns to where you were in it.
	lastInGroup map[string]core.TabRef

	review review.Model
	// reviewView is the review panel as last drawn. It is drawn again from
	// it when reviewReuse says the last message was one that leaves the
	// panel as it was: panes drawing, which an agent at work does many
	// times a second, and the ticks that look at the tabs. The panel is the
	// costly part of the screen. See reuseCheck.
	reviewView  string
	reviewReuse bool
	// reviewGen is core's Gen when the panel was last drawn anew: core,
	// on its own goroutine, may have changed what it shows since.
	reviewGen uint64
	// panelDlg is the panel as a dialog over the window. See screens.go.
	panelDlg bool
	// global is the global tab, of the global plugins. See global.go.
	global globalTab
	// views are the view panes' panels; viewIn the one in the panel's
	// place, in viewTab, while one is (viewDraw: being drawn); dragView
	// the one a drag started in. See views.go.
	views    map[*core.PaneTab]*viewPane
	viewIn   *core.PaneTab
	viewTab  *core.Tab
	viewDraw bool
	dragView *core.PaneTab
	// dialogView is the view pane whose panel opened the dialog open now:
	// what is chosen in it is done in that panel.
	dialogView *core.PaneTab
	dialogFor  dialog
	// viewPick is, by tab, the plugin (its folder) the plugins pane asked
	// for it and not here yet is to be on: see showPluginRun.
	viewPick map[*core.Tab]string
	// btnsOut is the buttons for new panes not fitting in the frame of the
	// last pane of the tab being drawn: they go in the row over its panes.
	btnsOut bool
	// later are commands to run at the end of the message being handled,
	// from code that has none to return.
	later []tea.Cmd
	// screenTab is the tab whose screen the review panel shows; see
	// pinReview.
	screenTab *core.Tab
	focus     core.FocusArea

	// split is the tab shown beside the active one, splitLeft whether it
	// is on the left, and splitWidth the right-hand tab's share of the
	// window in percent; see split.go.
	split      *core.Tab
	splitLeft  bool
	splitWidth int
	// reviewerCursor is the agent picked in a review pane to review with;
	// see reviewerpanel.go.
	reviewerCursor int
	// reviewPick is the model being picked for the agent picked there, nil
	// while the agent is; agentModels the models each agent listed; see
	// reviewmodels.go.
	reviewPick *modelPick

	// paneBars is what each tab's row of panes showed when last drawn.
	paneBars map[*core.Tab]*barRow

	// blurred is set while the terminal has taken focus away from
	// nerdr's window: then even the active tab is not being looked at.
	blurred bool

	// autoMessage is whether a new message is ticked to go by itself: as
	// the last one written was. msgCursor is the message selected in F3.
	autoMessage bool
	msgCursor   int
	// f3 is the view F3 shows, and msgCursor an index in it. f3Picked is
	// set when what opened F3 says which: see openF3.
	f3       f3View
	f3Picked bool
	// saved is F3's saved prompts; see prompts.go.
	saved savedView
	// briefDraft is the prompt by questions not sent yet, whether its
	// dialog is open or was closed, by whatever closed it.
	briefDraft *briefForm
	// briefTries are the prompts by questions core has been asked to type
	// in and has not answered for, by the token of each; see briefTyped.
	briefTries map[string]briefTry
	// typedInto is the agent core last said it typed into without saying
	// for which request.
	typedInto *core.Tab
	// skills is the F4 screen's; see skillspanel.go.
	skills skillsView
	// plugins is the plugins screen's state, and the plugins' screens started.
	plugins pluginsView
	// lastAsk numbers the view panes' readers; see viewOf.
	lastAsk int
	// pluginJobs are what waits for core's answers to the plugins pane's questions, by
	// job (see pluginJob); pluginAsking the question whether an agent may
	// run a plugin, while it is asked. The client's, not one panel's.
	pluginJobs   map[string]func(m *Model, ev any) tea.Cmd
	pluginAsking *runQuestion
	// asksAnswered are the questions answered of late: see askAnswered.
	asksAnswered map[askKey]time.Time
	// asksAside are those of the active tab closed without an answer, to
	// be shown again when the user next comes to the tab or the agent.
	asksAside map[askKey]bool
	// pluginsStale is pluginsChanged asked for in a view pane's panel,
	// to be done for every panel once out of it.
	pluginsStale bool
	// uiKeyFocused is focusedPluginKey as the frame being drawn began.
	uiKeyFocused string
	// history is the plugins screen's: what the bar has said; see history.go.
	history historyView

	// prefix is set after the prefix key, until the command key arrives;
	// nav keeps it on after a key that went to another tab, until enter.
	prefix bool
	nav    bool
	// onGroups is whether the arrows after the prefix walk the group row
	// (← → between repositories) rather than the tab row (← → between the
	// group's tabs); ↓ and ↑ move between the two. See startPrefix.
	onGroups bool
	// scrolling is the scrollback view of the active tab's pane with the
	// keyboard.
	scrolling bool

	// dialog is whatever modal is open: the new-tab wizard, a
	// confirmation, the help. nil when none is.
	dialog dialog

	// editor is a program (vim, from the review panel's "o") shown over
	// everything until it exits.
	editor *term.Pane

	width, height int

	// The mouse; see mouse.go and zones.go. zoneFns and zoneRects are
	// the last drawn screen's zones, and zoneTips their tips (see
	// tooltip.go); those from dialogZones on are the open dialog's, from
	// hintZones on the prefix hint's.
	zoneFns                []zoneFn
	zoneTips               []string
	zoneAreas              []bool // zones drawn with area, not shown with a hand
	hover                  hover
	hand                   bool // the pointer was made a hand (see pointer.go)
	zoneRects              []zoneRect
	dialogZones, hintZones int
	// rowZones are the zones in rows that can be dragged, and rowDrag the
	// row being dragged; see rowdrag.go.
	rowZones map[int]rowID
	rowDrag  *rowDrag
	// underZones to panelZones are the zones of the panes drawn under the
	// panel's dialog, while it is open: out of the mouse's reach.
	underZones, panelZones int
	// frame is the screen as last drawn, and sameFrame says the last
	// message left it as it was: the pointer moving with no tip coming or
	// going, which the terminal reports for every cell it crosses.
	frame     string
	sameFrame bool
	// frameGen is core's Gen when the frame was drawn.
	frameGen uint64
	// lookGen is the fleet's Gen when the looks were last pruned to the
	// tabs and panes there are; see pruneLooks.
	lookGen uint64
	// quiet is set while Update handles a message that changed nothing the
	// TUI shows or says: a frame of a core in another process, whose
	// screens come by themselves (core.ScreensMsg), and what such a core
	// sent that is only passed on. An agent at work has them come many
	// times a second; the frame is then the last one drawn, and what
	// Update does every time is left until something has changed.
	quiet bool
	// keepFrame is set while Update handles what a core in another
	// process sent that leaves the frame to a message that follows it; see
	// InboxMsg.
	keepFrame bool
	// fromCore is set while Update handles what a machine's core told the
	// TUI (fleet.Told), not a message of the TUI's own.
	fromCore bool
	// sideMemo is the wide sidebar's width as last worked out, for
	// sideMemoKey: within one Update or View, where it is asked for many
	// times over. See wideW.
	sideMemo    int
	sideMemoKey sideKey
	sideMemoOK  bool
	// reviewFit is reviewView fitted to the panel's area, for reviewFitOf:
	// the drawing it was fitted from, by reviewSeq, which counts them, and
	// the area. See panelBody.
	reviewSeq   uint64
	reviewFit   []string
	reviewFitOf reviewFitKey
	mouse       mouseMode
	drag        dragKind
	// title is the terminal window's, for View.
	title string
	// pasted is the text of the paste being handled, as pasteKey; see
	// typed and inputBytes.
	pasted string
	// dragTab and dragDiv are, while a divider between panes is dragged,
	// its tab and which divider.
	dragTab *core.Tab
	dragDiv paneDiv
	// sel is the text being chosen in selPane with the mouse, drawn while
	// selShown; see drawPane.
	sel      term.Selection
	selPane  core.Program
	selShown bool
	// drawnPanes are the programs' screens as last drawn; see drawPane.
	drawnPanes map[core.Program]*drawnPane
	// textSel is the text in a dialog being selected; see textsel.go.
	textSel *textSel
	// lastWheelStep is when the wheel last stepped to another tab or
	// group, lastWheel when it last turned at all, and wheelHeld says the
	// wheel is not heard until it has been still; see wheelStep and
	// wheelHeard.
	lastWheelStep, lastWheel time.Time
	wheelHeld                bool
	// wheelStepped says a step of the wheel's is still to be drawn, and
	// wheelSkipped that wheelStep held back the turn being handled.
	wheelStepped, wheelSkipped bool

	// prPanel is all your pull requests as the review panel's F2 shows
	// them, and prPanelShown whether it did at the last look; see
	// prpanel.go.
	prPanel *prList

	prPanelShown bool
	// prPanelOn and issuePanelOn are the machines the lists were filled
	// from: another's tab in front, they are filled afresh from its.
	prPanelOn, issuePanelOn *fleet.Machine
	// branchPanel is what F2 shows about the active tab's branches, as the
	// tab panel does, and branchShown whether F2 showed it at the last
	// look; see prpanel.go.
	branchPanel *tabPanel
	branchShown bool
	// issuePanel is the issues as F2's third view shows them, and
	// issuePanelShown whether it did at the last look; see issuepanel.go.
	issuePanel      *issueList
	issuePanelShown bool
	// prAsking is the PRs a message for an agent is being made for, by
	// machine and prKey, so a second f does not make another.
	prAsking map[string]prAsk
	// prPick is the id of what core is asked for a PR picked in F2's
	// list, while it is: where it is checked out, a fork's fetched; and
	// prPickOn the dialog open then. The answer is gone on with only while
	// that is still so: else the user has gone on to something else.
	prPick   string
	prPickOn dialog

	// sideWidth is the columns the sidebar's edge was dragged to, its
	// frames included; 0 for as wide as its names need.
	sideWidth int
	// machTop is the first machine shown at the foot of the sidebar's
	// tabs, when they are too many to show at once: the wheel moves it,
	// and sets machScrolled; until then the active tab's machine is kept
	// in view. machAt and machN are the rows of the list of tabs they
	// take, as last drawn, for the wheel.
	machTop, machAt, machN int
	machScrolled           bool

	toastText  string
	toastUntil time.Time
	// toastSeq is the history's entry for the toast shown; see say.
	toastSeq int
	// deniedSaid is how many denials each machine's core had noted when
	// the last was said in a toast, and by nil the TUI's own process's
	// (see toastDenied).
	deniedSaid map[*fleet.Machine]int
	// inApp is what tabs behind the one shown have to say this tick, and
	// inAppTabs the tabs saying it; see notify.go. toastTabs are the tabs
	// the toast shown tells of, toastOf the text it was for them.
	inApp     []string
	inAppTabs []*core.Tab
	toastTabs []*core.Tab
	toastOf   string

	// notes are the notifications due this tick; see notify.go.
	notes []core.Note
	// heldDone are the agents done whose news waits for the work in
	// their tab to be over, with when each was done; see holdDone.
	heldDone map[*core.Tab]time.Time

	// entered is the tab last come to; see attention.go.
	entered *core.Tab
	// landed is when the active tab was come to, and looking is set until
	// it has been looked at; see seenAfter.
	landed  time.Time
	looking bool

	showDetails bool
	// bottomBar is whether the row along the bottom is shown; see
	// bottombar.go.
	bottomBar  bool
	hideGroups bool // the repository row put away; see showGroups
	sideBar    bool // the repositories and tabs left of the body; see sidebar.go
	sideSmall  bool // and made small, to their lights

	// groupRow and tabRows are what the bars showed when last drawn, the
	// tab row's per group; see barscroll.go. roomAsked is set while a new
	// tab goes ahead after the offer to make room for it.
	groupRow  barRow
	tabRows   map[string]*barRow
	roomAsked bool

	shutdown sync.Once

	// afterSetup is what waits for the user to say whether repositories'
	// .nerdr.toml may be done, by the token askSetup gave it.
	afterSetup map[int]func(m *Model) tea.Cmd
	lastSetup  int

	// lineComments are the user's comments on lines in F1, shared by all
	// the review panels; see review.SetComments.
	lineComments *linecomments.Store
	// queuedSent is what to hand the review panel once core says the
	// message of a token is queued, by the token; lastQueued is the last
	// token given. See onQueued.
	queuedSent map[string]tea.Msg
	lastQueued int
	// queuedMissing is how many agents the message of a token was not
	// queued for, as core said, for the dialog to tell the user.
	queuedMissing map[string]int
}

// New builds the model for a session rooted at root.
func New(cfg config.Config, root string, router *input.Router, sess state.Session) *Model {
	m := &Model{
		fleet: fleet.New(&fleet.Machine{Core: core.Core{
			Cfg:  cfg,
			Root: root,
			Wake: make(chan struct{}, 1),
		}}),
		router:      router,
		review:      review.NewEmbedded(review.Local{}),
		splitWidth:  50,
		lastInGroup: map[string]core.TabRef{},
		showDetails: *cfg.TabDetails,
		bottomBar:   cfg.BottomBar == nil || *cfg.BottomBar,
		sideBar:     cfg.TabBar == "left" || cfg.TabBar == "left-small",
		sideSmall:   cfg.TabBar == "left-small",
		mouse:       mouseCells,
		width:       120,
		height:      40,
	}
	m.queuedSent = map[string]tea.Msg{}
	m.lineComments = linecomments.Open(filepath.Join(statedir.Dir(), linecomments.FileName))
	m.review = m.review.SetFocused(false).SetScreenKeys(m.screenMenuKeys()).SetComments(m.lineComments)
	m.review, _ = m.review.SetDiffColors(cfg.DiffColors)
	m.review = m.review.SetPRRefresh(m.home().Core.GithubEvery(core.PrPanelEvery))
	if st, err := os.Stat(config.Path()); err == nil {
		m.cfgMod = st.ModTime()
	}
	lightSymbols = cfg.StatusLights == "symbols"
	if !m.mouseOn() {
		m.mouse = mouseOff
	}
	now := time.Now()
	m.home().Core.Restore(sess, now)
	m.restoreLayout(core.LayoutOf(sess))
	m.home().Core.Client = m
	return m
}

// restoreLayout lays the tabs out as sess was left.
func (m *Model) restoreLayout(sess core.Layout) {
	if sess.Active >= 0 && sess.Active < len(m.fleet.Tabs()) {
		m.Active = sess.Active
	}
	m.entered = m.Cur() // as enter does; core marks it active
	for i, t := range m.fleet.Tabs() {
		if sess.Split != "" && t.ID == sess.Split && i != m.Active && m.fleet.Group(t) == m.curGroup() {
			m.split, m.splitLeft = t, sess.SplitLeft
		}
	}
	m.sideWidth = sess.SideWidth
}

// Init starts the restored tabs' agents, or the new-tab wizard when there
// are none.
func (m *Model) Init() tea.Cmd {
	m.fleet.Lock()
	defer m.fleet.Unlock()
	if m.Remote() {
		return m.initRemote()
	}
	// Core's own ticks wait on Mu until this is done.
	if m.Loop != nil {
		m.Loop.Start()
	}
	// A title of its own, which a terminal that names its tab after the
	// program running in it can show in place of the one running last
	// under nerdr: its shells and git.
	m.title = "nerdr"
	cmds := []tea.Cmd{m.review.Init()}
	if m.home().Core.Cfg.Install == "" {
		// The first start: where the worktrees, the skills and plugins and the notes
		// go, before anything else. The new-tab dialog follows when there
		// are no tabs.
		var then func(m *Model) tea.Cmd
		if len(m.fleet.Tabs()) == 0 {
			then = (*Model).openWizard
		}
		cmds = append(cmds, m.openSetup(then))
	} else {
		m.doOn(m.home(), core.ApplySkills{})
	}
	if len(m.fleet.Tabs()) == 0 {
		if m.dialog == nil {
			cmds = append(cmds, m.openWizard())
		}
	} else {
		cmds = append(cmds, m.restoreStarts()...)
		cmds = append(cmds, m.pinReview(), fromCore(core.PruneOrders(m.fleet.Tabs())))
		m.toast("restored " + core.Plural(len(m.fleet.Tabs()), "tab"))
		if t := m.Cur(); t != nil && t.Spinoff != nil && m.dialog == nil {
			cmds = append(cmds, m.openSpinoff(t))
		}
	}
	m.syncInput()
	return tea.Batch(cmds...)
}

// ofBubbleTea reports whether msg is a message of Bubble Tea's own package,
// which its program takes as it comes: a tea.BatchMsg, a sequence, the
// screen cleared or the mouse turned on.
func ofBubbleTea(msg tea.Msg) bool {
	ty := reflect.TypeOf(msg)
	return ty != nil && ty.PkgPath() == reflect.TypeOf(tea.BatchMsg(nil)).PkgPath()
}

// isKey reports whether msg is the key k.
func isKey(msg tea.Msg, k string) bool {
	km, ok := msg.(tea.KeyPressMsg)
	return ok && km.String() == k
}

// Update handles one message.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	// What core's loop hands the TUI in its own process comes as the home
	// machine's (see fleet.Machine.Tell): a panic in it, and what a Cmd of
	// the TUI's ran there returned, are looked for inside as well.
	inner := msg
	t, told := msg.(fleet.Told)
	if told {
		inner = t.Msg
	}
	if p, ok := inner.(core.PanicMsg); ok {
		panic(p.String()) // here, where the terminal is put back
	}
	if told && ofBubbleTea(inner) {
		// A tea.BatchMsg, a sequence or one of Bubble Tea's own is only
		// done as a message of its own, not inside a Told.
		return m, func() tea.Msg { return inner }
	}
	m.fleet.Lock()
	defer m.fleet.Unlock()
	_, m.fromCore = msg.(fleet.Told)
	mc, msg := m.machineMsg(msg)
	if mc == nil {
		// Of a machine no longer the fleet's: a connection made for it
		// is let go of.
		if back, ok := msg.(coreBackMsg); ok {
			back.conn.Close("")
		}
		return m, nil
	}
	m.sideMemoOK = false
	msgs := m.panelMessages()
	if !m.laidOut {
		m.laidRows, m.laidSide, m.laidOut = m.barRows(), m.sideW(), true
	}
	switch msg.(type) {
	case core.FrameMsg, core.DetectMsg, core.InfoTickMsg, core.RedrawMsg, core.ScreensMsg:
		m.reviewReuse = m.fleet.Gen() == m.reviewGen
	default:
		m.reviewReuse = false
	}
	m.sameFrame, m.quiet, m.keepFrame = false, false, false
	cmd := m.updateOn(mc, msg)
	if gen := m.fleet.Gen(); gen != m.lookGen {
		// A tab or pane may be gone, from this client or from core.
		m.pruneLooks()
		m.lookGen = gen
	}
	if m.quiet {
		// Nothing changed: the frame is the last one, if core has not
		// changed it meanwhile (see View).
		m.sameFrame = true
		later := m.later // what the last drawing left to do
		m.later = nil
		return m, tea.Batch(append(later, cmd)...)
	}
	if m.dialog == nil {
		m.chosen = nil // a dialog opened next starts on the active tab's
	}
	if d := m.loggingIn; d != nil && m.dialog != d {
		// Given up: ssh ends with its terminal, and says so.
		d.close()
		m.loggingIn = nil
	}
	m.askPluginRuns()
	m.askReviewDone()
	if m.barRows() != m.laidRows || m.sideW() != m.laidSide {
		// The repository row came or went: a second repository's first
		// tab, its last one closed, or b. Or the sidebar came, went or
		// changed its width with a tab's name. Measured against the last
		// Update, not this one's start: core, on its own goroutine, may
		// have changed them in between.
		cmd = tea.Batch(cmd, m.resize())
	}
	m.laidRows, m.laidSide = m.barRows(), m.sideW()
	if m.panelMessages() && (!msgs || isKey(msg, "f3") && m.dialog == nil) {
		// Arriving on F3, the keyboard goes with it — and on F3 pressed
		// again from the agent: the arrows and space are for the list then,
		// not the agent, whose ↑ brings back the message it was last sent.
		m.setFocus(core.FocusReview)
		m.msgCursor = core.NoMessage
		if !msgs && !m.f3Picked {
			m.showF3Waiting()
		}
	}
	m.f3Picked = false
	if m.split != nil && m.splitTab() == nil {
		// Its tab was closed, became the active one, or the active tab is
		// in another repository.
		m.split = nil
		m.resizePanes()
	}
	if s := m.review.PopToast(); s != "" {
		m.toast(s) // the panel has no status bar of its own
	}
	// Off screen, the panel's file list is left until it is back.
	var shown tea.Cmd
	m.review, shown = m.review.SetShown(m.panelDlg)
	m.syncInput()
	m.sayStates()
	if m.keepFrame {
		m.sameFrame = true
	}
	if m.dialog == nil || m.dialog != m.dialogFor {
		m.dialogView, m.dialogFor = nil, nil
	}
	m.ensureViews()
	later := m.later
	m.later = nil
	m.syncMouse()
	return m, tea.Batch(append(later, cmd, shown)...)
}

// machineMsg is the machine msg is of, and msg itself: what a machine's
// core told the TUI comes as fleet.Told, and what is of none is home's.
// The machine is nil when it is no longer the fleet's.
func (m *Model) machineMsg(msg tea.Msg) (*fleet.Machine, tea.Msg) {
	if t, ok := msg.(fleet.Told); ok {
		return m.fleet.Named(t.Machine), t.Msg
	}
	return m.home(), msg
}

// update handles msg, as Update does but for what is done every time.
func (m *Model) update(msg tea.Msg) tea.Cmd {
	mc, msg := m.machineMsg(msg)
	if mc == nil {
		return nil
	}
	return m.updateOn(mc, msg)
}

// updateOn handles msg, of machine mc.
func (m *Model) updateOn(mc *fleet.Machine, msg tea.Msg) tea.Cmd {
	if m.home().Core.Quitting {
		return m.whileQuitting(mc, msg)
	}
	if mc.Conn == nil {
		if cmd, ok := mc.Core.Handle(msg); ok {
			return fromCore(cmd)
		}
	}
	switch msg := msg.(type) {
	case viewMsg:
		return m.onViewMsg(mc, msg)
	case core.InboxMsg:
		gen := m.fleet.Gen()
		evs := mc.Conn.Take()
		// What core sent leaves the review panel as it was when it is only
		// what is passed on, each drawn by its own rules, and no part:
		// a part moves Gen on. A program drawing sends a frame many
		// times a second, and the panel is the costly part to draw.
		onlyPassed := !slices.ContainsFunc(evs, func(ev core.Event) bool { return !passedOn(ev) })
		leaves := !slices.ContainsFunc(evs, func(ev core.Event) bool { return !leavesPanel(ev) })
		m.reviewReuse = m.fleet.Gen() == m.reviewGen && leaves
		cmd := m.told(mc, evs)
		// Nothing to draw or do for it here: what is passed on comes to
		// Update by itself.
		m.quiet = onlyPassed && m.fleet.Gen() == gen
		// The start and end of core's look at the agents are followed by
		// its RedrawMsg, which draws what they left to draw.
		m.keepFrame = leaves && m.fleet.Gen() == gen
		if mc.Conn.Started() {
			m.quiet, m.keepFrame = false, false
			// A program core started at the size the TUI last said: it
			// gets the size it is shown at now.
			m.reviewReuse = false
			m.resizePanes()
		}
		return cmd

	case core.CoreGoneMsg:
		if mc.Conn.Past(msg) {
			return nil // one the TUI has gone on from: see coreBack
		}
		if mc.TryUnderWay() {
			// What was asked over it is let go of as the try ends, when
			// the core can be told (see letGo).
			return m.coreGone(mc, msg.Why)
		}
		// What a move asked of it will not be answered; the core gives
		// the move up itself (see core's movesGone).
		moved := m.moveMachineGone(mc)
		return tea.Batch(moved, m.spinoffMachineGone(mc), m.coreGone(mc, msg.Why))

	case core.WirePanic:
		// A core in another process panicked: it ends, and the TUI is told
		// it is gone as for any other end. The TUI itself goes on.
		m.Notice("the core of " + machineLabel(mc) + " panicked: " + msg.Value)
		return nil

	case core.CoreAnswerMsg:
		return m.coreAnswer(mc)

	case coreTakenMsg:
		if msg.try != mc.Tries.Load() {
			return nil
		}
		return m.goneFor(mc, attach.ByeTakenOver, attach.ByeTakenOver)

	case coreAnswersMsg:
		return m.onCoreAnswers(mc, msg)

	case coreBackMsg:
		return m.coreBack(mc, msg.conn, msg.try)

	case coreEndedMsg:
		return m.onCoreEnded(mc, msg)

	case serverDialedMsg:
		return m.onServerDialed(msg)

	case callsAgainMsg:
		return m.callsAgain(msg)

	case loginOutputMsg:
		m.fleet.Bump()
		if msg.done || msg.typed || m.loggingIn != msg.d {
			return nil
		}
		return msg.d.readCmd()

	case core.ChangedMsg, core.RedrawMsg:
		return nil // only to draw what core has done

	case tea.WindowSizeMsg:
		if msg.Width == m.width && msg.Height == m.height {
			return nil // the size asked for again below, unchanged
		}
		m.width, m.height = msg.Width, msg.Height
		// Terminal.app can drop the last size of a resize, leaving nerdr
		// drawn narrower than the window with the old screen showing
		// beside it: the screen is cleared, and the size asked for again
		// once the resize has settled.
		return tea.Batch(m.resize(), tea.ClearScreen, tea.Tick(core.ResizeSettle, func(time.Time) tea.Msg {
			return tea.RequestWindowSize()
		}))

	case core.ScreensMsg:
		m.checkCopied()
		return nil

	case selectionMsg:
		if !msg.whole {
			m.toast("the text chosen could not be read from nerdr's core: try again")
			return nil
		}
		m.copyText(msg.text)
		return nil

	case core.FrameMsg:
		if mc.Screens != nil {
			mc.Screens.Drop(mc.Core.Runs)
		}
		// A program of a core in another process has drawn: its screen,
		// when the TUI shows it, comes by itself (core.ScreensMsg), and
		// there is nothing here to draw. The TUI's own program, the
		// editor, says so with a frame of the TUI's own.
		m.quiet = m.fromCore && mc.Conn != nil && m.editor == nil
		m.checkEditor()
		if mc.Conn == nil { // core looks at its programs itself
			m.doOn(mc, core.CheckPrograms{})
		}
		m.checkCopied()
		return nil

	case core.DetectMsg:
		return m.doOn(mc, core.Detect{})

	case core.ToastMsg:
		m.toast(string(msg))
		return nil

	case core.InfoTickMsg:
		m.toastDenied()
		// Core has looked at what goes on in the background; see core.InfoTick.
		return tea.Batch(m.configCheck(), m.syncPRPanel())

	case input.PrefixMsg:
		cmd := m.startPrefix()
		if m.router != nil {
			m.router.PrefixSeen()
		}
		return cmd

	case hintDueMsg:
		return nil // only to draw the hint, if the prefix still waits

	case tea.FocusMsg:
		core.Debugf("focus")
		m.blurred = false
		m.wheelHeld = true // a glide begun elsewhere may still be coming
		if t := m.Cur(); t != nil {
			m.focusTerms(t)
			if m.dwelt() {
				m.do(core.SeeAgent{A: m.fleet.Ref(t), Glance: true})
			}
		}
		return nil

	case tea.BlurMsg:
		core.Debugf("blur")
		m.blurred = true
		if t := m.Cur(); t != nil {
			m.focusTerms(t)
		}
		return nil

	case tea.KeyPressMsg:
		m.hideTip()
		return m.handleKey(msg)

	case tea.PasteMsg:
		// A paste goes where a key would, as pasteKey: into a dialog's
		// text, say, or on to an agent.
		m.hideTip()
		m.pasted = msg.Content
		defer func() { m.pasted = "" }()
		return m.handleKey(tea.KeyPressMsg{Code: pasteKey})

	case tea.MouseMsg:
		return m.handleMouse(msg)

	case tipMsg:
		m.onTip(msg)
		return nil

	case review.LayoutMsg:
		return m.onPanelLayout(msg.Beside)

	case review.LeaveMsg:
		m.setFocus(core.FocusAgent)
		return nil

	case review.HelpMsg:
		return m.openPalette()

	case review.CopyMsg:
		m.copyText(msg.Text)
		return nil

	case review.EditMsg:
		return m.openEditor(msg)

	case review.WatchMsg:
		return m.doOn(m.machineOf(m.panelOwner()), core.WatchForReview{Wt: msg.Wt})

	case review.AgentMsg:
		return m.askAgent(msg)

	case review.ExplainMsg:
		m.dialog = &explainDialog{e: msg}
		return nil

	case sentShowMsg:
		msg.d.shown = true
		return nil

	case closeShowMsg:
		if m.dialog == msg.c {
			msg.c.shown = true
		}
		return nil

	case moveShowMsg:
		msg.d.shown = true
		return nil

	case spinoffHoldLateMsg:
		return m.spinoffHoldLate(msg.job)

	case briefLateMsg:
		delete(m.briefTries, msg.token)
		return nil

	case promptEnterMsg:
		m.promptEnter(msg.t, msg.token)
		return nil

	case quitReadyMsg:
		return tea.Quit
	}

	// Everything else is the review panel's own business: its ticks, the
	// results of its background loads.
	var cmd tea.Cmd
	var rm tea.Model
	rm, cmd = m.review.Update(msg)
	m.review = rm.(review.Model)
	return cmd
}

// whileQuitting handles msg once the agents are being stopped. Nothing
// is looked at or started any more: an agent stopped would be taken for
// one that died, and one that was resuming its conversation started anew
// in its place, its conversation forgotten. Which conversation each agent
// is in is still taken, and saved, for the next start to resume: one it
// moved to just before (a /clear), one found for it. A report waiting
// for an answer is told why there is none.
func (m *Model) whileQuitting(mc *fleet.Machine, msg tea.Msg) tea.Cmd {
	if _, ok := mc.Core.Handle(msg); ok {
		return nil
	}
	switch msg := msg.(type) {
	case quitReadyMsg:
		return tea.Quit
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m.resize()
	}
	return nil
}

// syncInput tells the input router where keys go now: straight to the
// active agent, or through bubbletea to nerdr.
func (m *Model) syncInput() {
	if m.router == nil {
		return
	}
	// An editor, and a full-screen program in a terminal, have F1-F5 for
	// themselves: htop, mc and vim use them. A shell at its prompt does
	// not, and leaves them to the panel's screens. The prefix leads to the
	// screens either way (e 1-6).
	m.router.PassFKeys(false)
	if m.editor != nil {
		if exited, _, _ := m.editor.Exited(); !exited {
			m.router.PassFKeys(true)
			m.router.PassthroughTo(m.editor.Input, m.editor)
			return
		}
	}
	t := m.Cur()
	if d, ok := m.dialog.(*loginDialog); ok && !m.prefix {
		// What is typed goes to ssh, logging in.
		m.router.PassthroughTo(d.write, d)
		return
	}
	if m.home().Core.Quitting || m.prefix || m.dialog != nil || m.scrolling || t == nil || grey(m.machineOf(t)) {
		m.router.Passthrough(nil)
		return
	}
	if p := m.pluginUIPane(); p != nil {
		// A plugin's screen in the plugins pane; F1-F5 and the prefix stay nerdr's.
		m.router.PassthroughTo(p.Input, p)
		return
	}
	p := m.keyPane()
	f := m.focused(t)
	a := f.A
	if p == nil || (f.Kind != core.PaneShell && a != nil && a.Light == core.StExited) {
		m.router.Passthrough(nil)
		return
	}
	if exited, _, _ := p.Exited(); exited {
		m.router.Passthrough(nil)
		return
	}
	if f.Kind != core.PaneShell && a != nil {
		// Core follows what is typed to an agent but Claude, whose
		// prompts it reads from its log: the program it gives then does.
		if to := (keysTarget{m.fleet.PaneRef(f), a.ID}); to != m.keysTo {
			m.keysTo = to
			m.do(core.KeysTo{Ref: core.ProgramRef{Pane: to.pane}})
			p = m.keyPane()
		}
	}
	m.router.PassFKeys(f.Kind == core.PaneShell && p.AltScreen())
	m.router.PassthroughTo(p.Input, p)
}

// keysTarget is an agent with the keyboard: its pane, and which agent is in
// it.
type keysTarget struct {
	pane  core.PaneRef
	agent string
}

// tabShown reports whether t is on screen: in front, or beside it.
func (m *Model) tabShown(t *core.Tab) bool {
	return t == m.Cur() || t == m.splitTab() && m.splitShown()
}

// detected is the TUI's part once core has looked at every agent: news of
// the tabs shown has done its job, and what was gathered to tell is told.
func (m *Model) detected(now time.Time) tea.Cmd {
	if m.editor == nil && !m.blurred {
		for _, t := range m.fleet.Tabs() {
			if m.tabShown(t) {
				m.toastSeen(t)
			}
		}
	}
	m.tellOn(m.tellingOn(), core.KeepAwake{})
	m.keepScreen(now)
	m.releaseDone(now)
	m.flushNotes()
	return nil
}

// agentVisible reports whether agent a is on screen, in a pane of the tab
// shown, and you are looking.
func (m *Model) agentVisible(a *core.Tab) bool {
	o := a.Owner()
	if o == m.Cur() && !m.dwelt() {
		return false // only passed on the way: see seenAfter
	}
	if o != m.Cur() && (o != m.splitTab() || !m.splitShown()) {
		return false
	}
	p := a.PaneOf()
	return p != nil && m.paneShown(o, p) && m.editor == nil && !m.blurred
}

// resize lays everything out again for the current window size.
func (m *Model) resize() tea.Cmd {
	m.resizePanes()
	rw, rh := m.reviewSize()
	m.review = m.review.SetMenu(false)
	var cmd tea.Cmd
	var rm tea.Model
	rm, cmd = m.review.Update(tea.WindowSizeMsg{Width: rw, Height: rh})
	m.review = rm.(review.Model)
	if m.editor != nil {
		m.editor.Resize(m.width, m.height)
	}
	return cmd
}

func (m *Model) resizePanes() {
	if m.viewIn == nil {
		// The view panes' panels, to their panes' new sizes.
		m.later = append(m.later, m.sizeViews())
	}
	for _, t := range m.fleet.Tabs() {
		for _, p := range t.Panes() {
			switch {
			case p.Kind == core.PaneShell:
				if pr := m.program(p); pr != nil {
					pr.Resize(m.shellSize(t, p))
				}
			case p.A != nil && p.A.HasProgram():
				if pr := m.program(p); pr != nil {
					pr.Resize(m.paneSize(p.A))
				}
			}
		}
	}
}

// agentArea is the active tab's part of the body, its panes' frames and
// row included: below the bars, left of the review panel and the column
// between them, or its side of the split.
func (m *Model) agentArea() (int, int) {
	w := m.mainW()
	if m.splitShown() {
		lw, rw := m.splitWidths()
		w = lw
		if m.splitLeft {
			w = rw
		}
	}
	return max(w, 12), max(m.bodyH(), 5)
}

// mainW is the columns of the body left of the menu's column.
func (m *Model) mainW() int { return m.bodyW() - m.railCols() }

// agentSize is the area the active tab's agent draws in: its area inside
// the frame.
func (m *Model) agentSize() (int, int) {
	w, h := m.agentArea()
	return w - 2, h - 2
}

// reviewSize is the area the review panel draws in: its dialog's, or
// while a view pane's panel is in its place, the pane's.
func (m *Model) reviewSize() (int, int) {
	if v := m.views[m.viewIn]; m.viewIn != nil && v != nil && v.w > 0 {
		return v.w, v.h
	}
	_, _, w, h := m.dlgRect()
	return w, h
}

// pinReview points the review panel at the active tab's worktrees.
func (m *Model) pinReview() tea.Cmd {
	t := m.Cur()
	var pins []review.Pin
	if t != nil {
		pins = m.tabPins(t)
	}
	if m.viewIn != nil {
		return nil // a view pane's panel is its own tab's
	}
	// A dialog is the tab's it was opened in, and closes.
	moved := t != m.screenTab
	var cmd tea.Cmd
	m.review, cmd = m.review.Pin(pins)
	if moved && t != nil && m.panelDlg {
		m.panelDlg = false
		if m.focus == core.FocusReview {
			m.focus = core.FocusAgent
			m.review = m.review.SetFocused(false)
		}
		cmd = tea.Batch(cmd, m.syncPRPanel())
	}
	// Each view pane's panel follows its own tab's worktrees.
	cmd = tea.Batch(cmd, m.eachView(func(t *core.Tab, p *core.PaneTab) tea.Cmd {
		var c tea.Cmd
		m.review, c = m.review.Pin(m.tabPins(t))
		return c
	}))
	m.screenTab = t
	if t != nil && m.reviewAsk != nil {
		m.reviewOn.Store(m.machineOf(t))
	}
	var unseen map[string]map[string]bool
	if t != nil {
		unseen = t.Unseen
	}
	m.review = m.review.SetUnseen(unseen)
	m.shareOverlaps()
	return cmd
}

// shareOverlaps tells the review panel which of the active tab's files
// other tabs change too.
func (m *Model) shareOverlaps() {
	m.shareOverlapsOf(m.Cur())
	m.eachView(func(t *core.Tab, _ *core.PaneTab) tea.Cmd {
		m.shareOverlapsOf(t)
		return nil
	})
}

// shareOverlapsOf tells the panel in the panel's place which of t's files
// other tabs change too, and how many each of t's worktrees changes.
func (m *Model) shareOverlapsOf(t *core.Tab) {
	var shared map[string][]string
	if t != nil {
		for k, names := range m.machineOf(t).Core.Shared[t.ID] {
			if shared == nil {
				shared = map[string][]string{}
			}
			shared[review.SharedKey(k.Repo, k.File)] = names
		}
	}
	m.review = m.review.SetShared(shared)
	var counts []int
	if t != nil {
		for i := range t.Worktrees {
			n := -1
			if i < len(t.Info.Wts) && t.Info.Known() && t.Info.Wts[i].Err == "" {
				n = len(t.Info.Wts[i].Stats.Changed)
			}
			counts = append(counts, n)
		}
	}
	m.review = m.review.SetPinCounts(counts)
}

// setFocus moves the keyboard between the agent and the review panel.
// Within a view pane's panel, it is only that panel's to have or not.
func (m *Model) setFocus(f core.FocusArea) {
	if m.global.shown && m.viewIn == nil && f != core.FocusReview {
		// The keyboard going back to the agent leaves the global tab.
		m.leaveGlobal()
	}
	if m.viewIn != nil {
		if f != core.FocusReview {
			m.plugins.uiFocus = ""
		}
		m.focus = f
		m.review = m.review.SetFocused(f == core.FocusReview)
		return
	}
	if f == core.FocusAgent || f == core.FocusReview && !m.review.Plugins() {
		m.plugins.uiFocus = ""
	}
	if f == core.FocusReview {
		m.showPanel()
		m.resizePanes()
	}
	if f == core.FocusAgent && m.panelDlg {
		// The dialog closes with the keyboard going back.
		if cmd := m.closePanelDialog(); cmd != nil {
			m.later = append(m.later, cmd)
		}
		m.resizePanes()
	}
	m.focus = f
	m.review = m.review.SetFocused(f == core.FocusReview)
}

// selectTab makes tab i the active one.
func (m *Model) selectTab(i int) tea.Cmd {
	if i < 0 || i >= len(m.fleet.Tabs()) {
		return nil
	}
	// Going to a tab, the one active under it too, leaves the global tab.
	m.leaveGlobal()
	if i != m.Active {
		m.plugins.uiFocus = ""
	}
	if old := m.Cur(); old != nil && i != m.Active {
		for _, p := range old.Panes() {
			if pr := m.program(p); pr != nil {
				pr.Focus(false)
			}
		}
	}
	if s := m.splitTab(); s != nil && m.fleet.Tabs()[i] == s {
		// The other tab on screen: the keyboard moves across, and each
		// keeps its side.
		m.split, m.splitLeft = m.Cur(), !m.splitLeft
	}
	splitEnded := m.split != nil && m.fleet.Group(m.split) != m.fleet.Group(m.fleet.Tabs()[i])
	if splitEnded {
		m.split = nil // only tabs of one repository share the screen
	}
	m.Active = i
	m.asksAside = nil // come to, the tab asks again
	m.scrolling = false
	t := m.fleet.Tabs()[i]
	tracked := m.track() // before seen: a finished agent is summed up as finished
	m.lastInGroup[m.fleet.Group(t)] = m.fleet.Ref(t)
	m.landed, m.looking = time.Now(), true
	m.focusTerms(t)
	if m.split != nil || splitEnded {
		m.resizePanes() // the tab may have changed sides, or have the window
	}
	m.saveLayout()
	var ask tea.Cmd
	if m.dialog == nil && t.Spinoff != nil {
		ask = m.openSpinoff(t)
	}
	return tea.Batch(tracked, m.pinReview(), ask)
}

// look marks the active tab looked at once it has been so for seenAfter
// with you looking: not away in another window or behind an editor.
func (m *Model) look() {
	t := m.Cur()
	if !m.looking || t == nil || !m.dwelt() || m.blurred || m.editor != nil {
		return
	}
	m.looking = false
	// The user has seen what became of the last message too.
	m.do(core.SeeAgent{A: m.fleet.Ref(t)})
}

// dwelt reports whether the active tab has been so long enough to count as
// looked at.
func (m *Model) dwelt() bool {
	return time.Since(m.landed) >= core.SeenAfter
}

func (m *Model) toast(s string) { m.say(catInfo, s, 4*time.Second) }

// Shutdown stops every agent. The session file keeps the tabs, so the next
// start resumes them. It runs with the program no longer updating the
// model: after it has ended, or in a test.
func (m *Model) Shutdown() {
	if m.Loop != nil {
		m.Loop.Stop()
	}
	m.shutdown.Do(func() {
		m.fleet.Lock()
		panes, wait := m.stopping()
		m.fleet.Unlock()
		core.StopPanes(panes)
		wait()
	})
}

// stopping saves the session and lists every program to stop, there and
// then: what reads the model is done before the programs are stopped,
// which takes a while and runs out of the screen's way when quitting. The
// plugins' runs are told to stop; wait waits for them, and is to be called
// with the fleet unlocked, as the panes are stopped.
func (m *Model) stopping() (panes []*term.Pane, wait func()) {
	for _, mc := range m.fleet.Machines() {
		mc.Core.Quitting = true
		mc.Core.SaveSession()
	}
	for _, t := range m.fleet.Tabs() {
		for _, p := range t.Panes() {
			if tp := p.Term(); tp != nil {
				panes = append(panes, tp)
			}
		}
	}
	if m.editor != nil {
		panes = append(panes, m.editor)
	}
	var waits []func()
	for _, mc := range m.fleet.Machines() {
		ui, w := mc.Core.PluginUIPanes()
		panes = append(panes, ui...)
		waits = append(waits, w)
	}
	return panes, func() {
		var wg sync.WaitGroup
		for _, w := range waits {
			wg.Go(w)
		}
		wg.Wait()
	}
}

// onPanelLayout hears of F1's file list going beside the diff or back
// above it: the pane keeps its width, which can be dragged wider.
func (m *Model) onPanelLayout(bool) tea.Cmd { return nil }

// tabPins is what the review panel shows for the tab.
func (m *Model) tabPins(t *core.Tab) []review.Pin {
	var out []review.Pin
	machine := m.machineOf(t).Name
	for _, w := range t.Worktrees {
		out = append(out, review.Pin{Repo: w.Repo, Path: w.Path, Machine: machine})
	}
	return out
}
