package app

import (
	"cmp"
	"fmt"
	"maps"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/browser"
	"github.com/nerdr-dev/nerdr/internal/config"
	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/editor"
	"github.com/nerdr-dev/nerdr/internal/fleet"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// The settings dialog (the prefix + p): every setting of the config file,
// docs/src/content/docs/configure/configuration.mdx's, and how each agent is started. A change is
// written to the file at once, the rest of it left as it was, and holds
// from then on, or from nerdr's next start for the few it reads only then.

// settingKind is how a setting is changed.
type settingKind int

const (
	sBool   settingKind = iota // on and off
	sChoice                    // one of choices
	sInt                       // a number from lo to hi
	sText                      // a string; choices are suggestions
	sList                      // an array of strings, typed as words
	sEnv                       // NAME=value words
	sAlias                     // an alias: agent=, model= and effort= words
)

// settingRow is one line of the dialog: a setting, or a heading when key
// is empty.
type settingRow struct {
	table, key string
	label      string
	// tab is the name of the dialog's tab the row is in.
	tab     string
	kind    settingKind
	choices []string
	// notes say what each choice means, shown after it in its line.
	notes  map[string]string
	lo, hi int
	def    string // the default, as the file would have it
	// desc says what the setting does, in plain words; a line break
	// starts a new line, one for each choice, say.
	desc string
	// example is the setting as a line of the config file.
	example string
	// restart is set for a setting nerdr reads only when it starts.
	restart bool
	// adds is set for the line that adds an alias, typed with its name.
	adds bool
}

func (r settingRow) heading() bool { return r.key == "" }

// settings is the dialog's state.
type settings struct {
	// mc is the machine whose core's own settings the dialog shows and
	// changes; the TUI's are the same on every machine.
	mc   *fleet.Machine
	rows []settingRow
	// aliases are those the rows were made with; see syncAliases.
	aliases []string
	// raw is what the TUI's config file sets, coreRaw what core's does,
	// read where core runs (see readCoreConfig): each setting is shown
	// from the file it is read from (config.ScopeOf). coreJob names the
	// read asked of core last, coreErr says why it failed.
	raw     map[string]any
	coreRaw map[string]any
	coreJob string
	coreErr string
	cursor  int
	top     int
	// editing is set while a value is typed in input.
	editing bool
	input   textinput.Model
	err     string
	// about is set while the picked setting's description is shown, over
	// its line; picking another hides it.
	about bool
}

func (m *Model) openSettings() tea.Cmd { return m.openSettingsAt("") }

// openSettingsAt opens the dialog with the cursor on the setting key of
// the top level, or on the first setting when there is none such.
func (m *Model) openSettingsAt(key string) tea.Cmd {
	d := &settings{mc: m.dialogOn()}
	m.dialog = d // the rows are of its machine's agents
	d.rows = m.settingRows()
	d.reload()
	d.cursor = d.next(-1, 1)
	for i, r := range d.rows {
		if key != "" && r.table == "" && r.key == key {
			d.cursor = i
		}
	}
	return m.readCoreConfig(d)
}

func (d *settings) machine() *fleet.Machine { return d.mc }

// reopen opens the dialog anew on the machine chosen, at the same setting.
func (d *settings) reopen(m *Model) tea.Cmd {
	if d.cursor >= len(d.rows) {
		return m.openSettings()
	}
	at := d.rows[d.cursor]
	cmd := m.openSettings()
	if nd, ok := m.dialog.(*settings); ok {
		nd.showTab(at.tab)
		for i, r := range nd.rows {
			if r.table == at.table && r.key == at.key && !r.heading() {
				nd.cursor = i
			}
		}
	}
	return cmd
}

// settingRows are the dialog's lines: nerdr's settings in groups, the
// review's, then each agent that can be started.
func (m *Model) settingRows() []settingRow {
	b := func(key, def, desc, example string) settingRow {
		return settingRow{key: key, kind: sBool, def: def, desc: desc, example: example}
	}
	t := func(key, desc, example string) settingRow {
		return settingRow{key: key, kind: sText, desc: desc, example: example}
	}
	rows := []settingRow{
		{label: "Keys and mouse"},
		{key: "prefix", kind: sText, def: `"ctrl+q"`, restart: true,
			desc: "The key you press before every nerdr command. Press it, let go, then press the command's key: with ctrl+q, ctrl+q and then t opens a shell in the tab's worktree.\n" +
				"Any ctrl+<letter> works. Pick one your agents do not use themselves, or they never get it.",
			example: `prefix = "ctrl+a"`},
		{key: "mouse", kind: sBool, def: "true", restart: true,
			desc: "Lets you use the mouse in nerdr: click a tab to go to it, click menus and buttons, scroll with the wheel and drag to select text.\n" +
				"Turn it off if you want your terminal to handle the mouse the way it does outside nerdr.",
			example: `mouse = false`},
		b("function_keys", "true",
			"Whether the review panel's screens are called F1 to F5 in its menu and hints, and opened with those keys.\n"+
				"Turn it off if your F-keys are hard to reach, as on a Mac laptop, where they change brightness and volume unless you hold fn. The menu and hints then show the prefix keys that do the same: the prefix and g c for F1, g g for F2, e for F3, k for F4 and h for F5.",
			`function_keys = false`),

		{label: "Folders"},
		{key: "repo_dirs", kind: sList,
			desc: "More folders where nerdr looks for repositories, besides the folder you start it in. Each repository found there can get tabs, just like those in the start folder.\n" +
				"Type the folders with a space between them; put a folder with spaces in its name in \"quotes\". ~/ is your home folder.",
			example: `repo_dirs = ["~/code", "~/work"]`},
		{key: "worktrees_dir", kind: sText, def: `"` + config.DefaultWorktreesDir + `"`, restart: true,
			desc: "The folder where nerdr makes a new worktree for each new tab: a checkout of the tab's branch, where its agent works.\n" +
				"~/ is your home folder. A relative path is taken from the folder you start nerdr in.",
			example: `worktrees_dir = "~/code/worktrees"`},
		{key: "data_dir", kind: sText, restart: true,
			desc: "Where nerdr keeps what agents write down about a change: explanations of the code (nerdr-explain's notes and the role of each file), code reviews and handoffs to another agent.\n" +
				"Empty: in the repository's .git/nerdr. Shared by all its worktrees, never committed, and kept when a worktree is deleted.\n" +
				"A relative path, such as .nerdr: a folder inside each worktree, kept out of git. Use this when the agent runs in a sandbox that can only reach its worktree. It is deleted with the worktree.\n" +
				"An absolute path, such as ~/nerdr-data: one folder for every repository, with a folder inside it for each.",
			example: `data_dir = ".nerdr"`},
		{key: "install", kind: sChoice, choices: []string{"home", "worktree", "off"}, restart: true,
			desc: "Where nerdr may install what it gives the agents: its skills, instructions that teach agents to explain their code, ask you questions, hand work over and more, and the plugins and hooks that tell nerdr when an agent is working or done. Which skills are on is chosen in F4. Older config files call this setting skills.\n" +
				"home: in the agents' own folders in your home folder, such as ~/.claude/skills. Agents you run outside nerdr see them too.\n" +
				"worktree: in each worktree, kept out of git. Use this when the agent runs in a sandbox that cannot reach your home folder.\n" +
				"off: nerdr installs nothing anywhere. Copy the skills yourself if you want them.",
			example: `install = "worktree"`},

		{label: "Programs"},
		t("shell",
			"The shell a terminal pane runs in the tab's worktree: the prefix and t t, or + terminal, open one. Empty: the one in $SHELL.",
			`shell = "/bin/zsh"`),
		t("browser",
			"The program that opens a pull request or a comment on GitHub or GitLab. nerdr adds the web address at the end. Empty: the one in $BROWSER, or else the system's own.",
			`browser = "open -a Safari"`),
		t("editor",
			"The program that o in the review panel opens a file in. Empty: the one in $VISUAL, else $EDITOR, else vim.",
			`editor = "nvim"`),
		t("worktree_editor",
			"The program that the prefix and o open the tab's whole worktree in. Empty: code (Visual Studio Code).",
			`worktree_editor = "cursor"`),

		{label: "Keep awake"},
		{key: "keep_awake", kind: sChoice, choices: []string{"busy", "always", "off"}, def: `"busy"`,
			desc: "Keeps the machine from going to sleep, since agents stop when it sleeps. A locked screen does not stop them.\n" +
				"busy: while an agent or reviewer works, and a minute after, so messages waiting for it get through.\n" +
				"always: as long as nerdr runs.\n" +
				"off: never; the machine sleeps as it is set to.",
			example: `keep_awake = "always"`},
		b("keep_screen_on", "false",
			"Also keeps the screen on and unlocked while the machine is kept awake, so you can follow the agents from across the room. It stops keep_screen_max minutes after your last key or click in nerdr.",
			`keep_screen_on = true`),
		{key: "keep_screen_max", kind: sInt, lo: 1, hi: 1440, def: "60",
			desc:    "With keep_screen_on: how many minutes after your last key or click in nerdr the screen is kept on. After that, the screen turns off and locks as your desktop is set to, while the machine stays awake. Your next key or click starts the count again.",
			example: `keep_screen_max = 120`},

		{label: "Plugins"},
		b("confirm_plugin_runs", "false",
			"Asks you before every run of a plugin an agent wants, showing the values it gives it: y runs it, n does not. Unanswered in about a minute and a half, it does not run.\n"+
				"Off, plugins you have allowed run when an agent asks, but for a plugin whose plugin.toml says confirm = true.",
			`confirm_plugin_runs = true`),
		b("open_global_plugins", "true",
			"Opens the global plugins' dialog by itself when an agent runs a global plugin, on that plugin, with its screen if it shows one. It does not when another dialog, or a panel you are in, has the keyboard, nor for a plugin whose plugin.toml says open = false.\n"+
				"Off, a note says the plugin runs, and the prefix and v opens the dialog.",
			`open_global_plugins = false`),

		{label: "Screen"},
		b("key_panel", "false",
			"Shows nerdr's keys all the time in a narrow column on the right, each with what it does. The keys of a group, such as a for the agent, open below it when you press the prefix and its key.\n"+
				"Off, the keys show in a box in the middle of the screen while nerdr waits for the key after the prefix, as prefix_hint says.",
			`key_panel = true`),
		b("prefix_hint", "true",
			"Shows a box in the middle of the screen with every key you can press after the prefix, the most used first, when you wait a moment after pressing it. A key marked › opens a group of its own: its keys then show in the box, and esc or backspace goes back.\n"+
				"Turn it off once you know the keys by heart. The prefix and ? (the command palette) list them all still.",
			`prefix_hint = false`),
		{key: "pane_min_width", kind: sInt, lo: 20, hi: 400, def: "60",
			desc: "The narrowest, in columns, the panes of a tab are shown side by side: its agent, and the terminals, agents and reviews opened beside it.\n" +
				"When there are more panes than fit at this width, two share a column, one over the other, if pane_stack is on. When that is not enough either, the ones you used longest ago are minimised into the row above them. Click one there to bring it back; the one you are in is always shown.",
			example: `pane_min_width = 80`},
		b("pane_stack", "true",
			"Splits columns in two, one pane over the other, when the panes of a tab do not all fit side by side. The columns to the right are split first, and only where each pane gets pane_min_height rows.\n"+
				"Off, columns are never split: the panes that do not fit side by side are minimised at once.",
			`pane_stack = false`),
		{key: "pane_min_height", kind: sInt, lo: 6, hi: 200, def: "15",
			desc:    "The lowest, in rows, each of two panes sharing a column is shown, its frame included. On a screen with less room than that for both, columns are not split. Only matters with pane_stack on.",
			example: `pane_min_height = 20`},
		{key: "tab_bar", kind: sChoice, choices: []string{"top", "left", "left-small"}, def: `"left"`,
			desc: "Where the repositories and their tabs are shown. The prefix and z t switch between top and left while nerdr runs, z m between left and left-small.\n" +
				"top: two rows above the agent, the repositories in the first and the active repository's tabs in the second.\n" +
				"left: two lists to the left of the agent, the repositories above the active repository's tabs.\n" +
				"left-small: the same lists made narrow, showing only each tab's status light, so the agent gets more room. Click a light to go to that tab; rest the pointer on it to see its name.",
			example: `tab_bar = "top"`},
		b("tab_details", "true",
			"Shows more about each tab next to its name: how many lines are added and removed, whether it has a pull request, and whether its CI checks pass.\n"+
				"Turn it off for a quieter tab list with names and status lights only.",
			`tab_details = false`),
		b("bottom_bar", "true",
			"Shows a row along the bottom of the screen. On its left, what wants a look in all the tabs: failing CI checks, news of your pull requests and issues, tabs waiting for you and tabs whose work is merged. In the middle, the active tab's branch, how far it is ahead of and behind its base, the files not committed, the commits not pushed, the lines changed and its pull request. On its right, the tab's tasks and the saved prompts. A click on any of them opens its screen.\n"+
				"Off, the news and the active tab's details show in the bar at the top instead. The prefix and l g shows or hides the row while nerdr runs.",
			`bottom_bar = false`),
		{key: "diff_colors", kind: sChoice, choices: []string{"github", "nerdr"}, def: `"github"`,
			desc: "The colours F1 shows changed lines in.\n" +
				"github: GitHub's diff in its dark mode, in its colours, with the old and new line numbers and all code coloured by its syntax.\n" +
				"nerdr: soft tints that are easy on the eyes, with the new line number only.\n" +
				"c in F1 switches between them.",
			example: `diff_colors = "nerdr"`},
		{key: "status_lights", kind: sChoice, choices: []string{"dots", "symbols"}, def: `"dots"`,
			desc: "How the status lights of tabs and agents are drawn.\n" +
				"dots: coloured circles, yellow ● working, red ● needs input, green ● done, ○ idle.\n" +
				"symbols: a shape of its own for each, in the same colours: ◐ working, × needs input, ✓ done, ○ idle. For telling them apart without the colours.",
			example: `status_lights = "symbols"`},
		{key: "fps", kind: sInt, lo: 1, hi: 120, def: "60", restart: true,
			desc: "The most times a second nerdr redraws the screen, from 1 to 120.\n" +
				"A lower number uses less CPU: at 30, an idle nerdr uses about a third less. What you type and what the agent writes can then show up to one frame later, about 33 ms at 30. Above 60 changes little, since agents' output is drawn at most about 60 times a second.",
			example: `fps = 30`},

		{label: "Tabs"},
		{key: "new_tab_agent", kind: sChoice, choices: m.newTabAgents(), def: `"first"`,
			desc: "Which agent is picked to begin with when you make a new tab, and the one a tab made through the API gets when none is named.\n" +
				"first: the first agent nerdr finds, at the top of the list.\n" +
				"Or name one. If it is not installed, the dialog says so and asks you to pick another.",
			example: `new_tab_agent = "codex"`},
		b("confirm_new_tab_agent", "true",
			"Asks which agent to start each time you make a new tab, with new_tab_agent picked: enter starts it. With only one agent installed, nerdr does not ask, unless new_tab_agent names another.\n"+
				"Off, new_tab_agent starts right away. The prefix and a s switches the tab to another agent afterwards.",
			`confirm_new_tab_agent = false`),
		{key: "max_tabs", kind: sInt, lo: 0, hi: 999, def: "20",
			desc: "The most tabs that can be open at once. When this many are open, nerdr will not open another until you close one. It keeps too many agents from running at the same time.\n" +
				"0 means no limit.",
			example: `max_tabs = 10`},
		{key: "port_base", kind: sInt, lo: 1024, hi: 65535, def: "20000",
			desc: "The first port of the ranges nerdr gives tabs. Each tab gets ports_per_tab ports of its own from here, so a dev server in one tab does not take the port of the same server in another. Its agents get them with nerdr ports; its terminals, plugins and setup in NERDR_PORT (the first) and NERDR_PORT_END (the last).\n" +
				"A new range applies to tabs opened after the change: open tabs keep theirs.",
			example: `port_base = 40000`},
		{key: "ports_per_tab", kind: sInt, lo: 0, hi: 1000, def: "10",
			desc: "How many ports each tab gets, from port_base on. An agent gets its tab's with nerdr ports, which works in a sandbox too.\n" +
				"0 means tabs get no ports.",
			example: `ports_per_tab = 20`},
		{key: "cold_days", kind: sInt, lo: 0, hi: 365, def: "5",
			desc: "After this many days with nothing done in a tab, by you or its agent, nerdr marks it as gone cold and lists it among the tabs that want a look. It reminds you of work you may have forgotten, to finish it or close the tab.\n" +
				"0 means tabs never go cold.",
			example: `cold_days = 14`},
		{key: "sleep_after", kind: sInt, lo: 0, hi: 1440, def: "0",
			desc: "After this many minutes with a tab's agents done, looked at and the tab out of sight, nerdr stops them, to save the memory and processes they hold. Their light shows z. When you go to the tab, they carry their conversations on, as a restart does; it takes a few seconds.\n" +
				"A tab is left running while it has a task waiting to be sent, a question, a code review going on, or an agent that would start a new conversation. Terminals beside the agent keep running. Tabs gone cold sleep from the start, whatever this says.\n" +
				"0 means agents are never put to sleep.",
			example: `sleep_after = 60`},
		{key: "headless_cols", kind: sInt, lo: 0, hi: 500, def: "0",
			desc: "The columns an agent or terminal starts at when no window shows it yet, such as one started from the API, or by a phone, with nerdr's window closed. Once a window or an app shows it, it takes that one's size.\n" +
				"0 means 120.",
			example: `headless_cols = 160`},
		{key: "headless_rows", kind: sInt, lo: 0, hi: 300, def: "0",
			desc: "The rows an agent or terminal starts at when no window shows it yet, as headless_cols.\n" +
				"0 means 40.",
			example: `headless_rows = 50`},
		b("close_merged", "true",
			"When a tab's pull request is merged, its panel says so: the work is in main, and x closes the tab. The tab is never closed for you.\n"+
				"Turn it off if you do not want that line.",
			`close_merged = false`),

		{label: "Notifications"},
		{key: "notify", kind: sChoice, choices: []string{"all", "blocked", "done", "off"}, def: `"all"`,
			desc: "When a tab tells you it needs you. While nerdr's window is not in front, you get a desktop notification; while you are in another tab, a message in the bar.\n" +
				"all: when an agent asks you something and when it has finished.\n" +
				"blocked: only when an agent asks you something and is waiting for an answer.\n" +
				"done: only when an agent has finished.\n" +
				"off: never.",
			example: `notify = "blocked"`},
		b("pr_notify", "true",
			"Tells you when a CI check fails on one of your open pull requests, or when someone reviews one. nerdr asks GitHub through gh, and GitLab through glab.\n"+
				"Turn it off and they are not asked.",
			`pr_notify = false`),
		b("issue_notify", "true",
			"Tells you when an issue on GitHub or GitLab is newly assigned to you. nerdr asks GitHub through gh, and GitLab through glab.\n"+
				"Turn it off and they are not asked.",
			`issue_notify = false`),
		{key: "github_refresh", kind: sInt, lo: 15, hi: 3600, def: "90",
			desc: "How many seconds apart nerdr asks GitHub (or GitLab) about the pull request of the tab on screen, and of a tab whose agent is working: its CI checks, reviews and whether it is merged.\n" +
				"nerdr's other questions to GitHub and GitLab follow along, in the same proportion: at 90, tabs out of sight are asked about every 10 minutes, the lists of pull requests and issues in F2 and the watch on your pull requests for notifications every 2 minutes, and new issues assigned to you every 5 minutes. At 180, all of them are twice as far apart.\n" +
				"A lower number shows a finished CI run sooner; a higher one uses less of GitHub's and GitLab's limits on requests, which matters with many tabs.",
			example: `github_refresh = 180`},
		{key: "repo_host", kind: sText, def: `"github.com"`,
			desc:    "Where the new-tab dialog clones a repository typed as owner/name from, and makes a new one on when you ask for it: github.com, gitlab.com or a server of your own. GitHub's are made with gh, GitLab's with glab.",
			example: `repo_host = "gitlab.com"`},

		{label: "Code review"},
		{table: "review", key: "auto", kind: sBool, def: "false",
			desc: "A second agent reviews the work by itself, without you asking, when the tab's agent has changed files. when says at which moment.\n" +
				"Off, a review starts only when you ask for one, with the prefix and t r in the agent's pane.",
			example: `auto = true`},
		{table: "review", key: "when", kind: sChoice, choices: []string{"ready", "turn"}, def: `"ready"`,
			desc: "With auto on: when the review starts.\n" +
				"ready: when the agent says the work is ready to be looked at. This skips reviews of half-done work.\n" +
				"turn: every time the agent finishes a turn in which it changed files.",
			example: `when = "turn"`},
		{table: "review", key: "agent", kind: sChoice, choices: m.reviewAgents(), def: `"other"`,
			desc: "Which agent does the review.\n" +
				"other: an agent of another kind than the one that did the work, for a fresh pair of eyes: Codex reviews Claude, and Claude reviews the rest.\n" +
				"Or name one, and that agent always reviews.",
			example: `agent = "codex"`},
		{table: "review", key: "rounds", kind: sInt, lo: 1, hi: maxRounds, def: "2",
			desc:    "How many times the same work is reviewed. After this many rounds of review and fixes, nerdr stops and leaves the rest to you, so the agents do not go on forever.",
			example: `rounds = 3`},
		{table: "review", key: "send_findings", kind: sChoice, choices: []string{"ask", "auto"}, def: `"ask"`,
			desc: "What happens to what the reviewer finds.\n" +
				"ask: it waits in F3 until you have read it and choose what to send to the agent.\n" +
				"auto: it goes straight to the agent, which starts fixing it.",
			example: `send_findings = "auto"`},
		{table: "review", key: "model_names", kind: sChoice, choices: []string{"nerdr", "agent"}, def: `"nerdr"`,
			desc: "When you ask the agent for a review with a model, as in \"review it with codex on astra 6.2\", who finds the agent's own name for that model.\n" +
				"nerdr: nerdr looks it up among the models the agent lists, so the review starts sooner. A name that could be several models is sent back, for the agent to ask you which.\n" +
				"agent: nerdr takes only the agent's own names, and the agent asking for the review looks the name up itself.",
			example: `model_names = "agent"`},

		{label: "Tester"},
		{table: "tester", key: "agent", kind: sChoice, choices: m.reviewAgents(), def: `"other"`,
			desc: "Which agent is first in the list +tester (the prefix and t e) opens, and the tester an agent starts without naming one. " +
				"The tester takes over the tab's testing: it checks the coverage of the work, writes the tests and runs them, and the other agents leave the tests to it while it runs.\n" +
				"other: an agent of another kind than the tab's, for a fresh pair of eyes: Codex tests Claude's work, and Claude the rest's.\n" +
				"Or name one, and that agent always tests.",
			example: `agent = "codex"`},

		{label: "Aliases"},
	}
	rows = append(rows, m.aliasRows()...)
	rows = append(rows, []settingRow{
		{label: "Automatic asks"},
		{table: "auto", key: "ci_failed", kind: sChoice, choices: []string{"off", "ask", "auto"}, def: `"off"`,
			desc: "When a CI check comes to fail on a pull request of yours that a tab works on, once the rest of the run has ended: the message F2's f writes, asking the tab's agent to fix it, with the failing jobs' logs.\n" +
				"ask: it waits in the tab's F3 for you to read and send, and you are told.\n" +
				"auto: it is sent when the agent is idle, unread. A CI log can hold text that others wrote, meant for the agent, so turn this on only where you trust what the build prints. The log of a branch in a fork is never sent unread.",
			example: `ci_failed = "ask"`},
		{table: "auto", key: "review_comments", kind: sChoice, choices: []string{"off", "ask", "auto"}, def: `"off"`,
			desc: "When a review that is not an approval comes in on a pull request of yours that a tab works on: the message F2's a writes, asking the agent to draft replies to the reviews and comments.\n" +
				"ask: it waits in the tab's F3 for you.\n" +
				"auto: it is sent when the agent is idle, but only when everyone it quotes is you or an owner, member or collaborator of the repository; otherwise it waits for you, as with ask.",
			example: `review_comments = "ask"`},
		{table: "auto", key: "conflicts", kind: sChoice, choices: []string{"off", "ask", "auto"}, def: `"off"`,
			desc: "When a pull request of yours that a tab works on comes to conflict with its base: a message asking the agent to rebase onto the base and resolve the conflicts. It quotes nobody.\n" +
				"ask: it waits in the tab's F3 for you. auto: it is sent when the agent is idle.",
			example: `conflicts = "auto"`},
		{table: "auto", key: "max_tries", kind: sInt, lo: 1, hi: 20, def: "3",
			desc:    "How many times in a row nerdr sends one of these by itself for the same pull request before it leaves the next to you, as with ask: so an agent that cannot fix it is not sent the same again and again. The checks passing, an approval or the conflict going away starts the count again.",
			example: `max_tries = 2`},
		{table: "auto", key: "wake", kind: sBool, def: "false",
			desc: "Lets an automatic message wake a tab whose agent nerdr put to sleep, or that has gone cold.\n" +
				"Off, the message waits in that tab's F3 for you, as with ask.",
			example: `wake = true`},
	}...)
	for _, k := range m.settingAgents() {
		table := "agents." + string(k)
		rows = append(rows, settingRow{label: "Agent: " + string(k)})
		if k == agents.Claude {
			rows = append(rows,
				b("claude_status_line", "true",
					"Starts claude with nerdr's status line, which tells nerdr how much of your Claude plan's rate limits is used, for the usage dialog. It then shows your own status line, if you have set one in claude's settings, or a short one of nerdr's.\n"+
						"Turn it off to leave claude's status line alone; the usage dialog then has codex's limits only.",
					`claude_status_line = false`))
		}
		if k == agents.OpenCode {
			rows = append(rows, settingRow{table: table, key: "config_model", kind: sText,
				desc:    "The model opencode uses, written as provider/model. nerdr puts it in opencode's OPENCODE_CONFIG_CONTENT and runs it with --standalone, since opencode 2 has no --model. Empty: opencode's own default.",
				example: `config_model = "anthropic/claude-opus-5-5"`})
		}
		rows = append(rows,
			settingRow{table: table, key: "args", kind: sList,
				desc: "Arguments added every time the agent starts, in a new tab or when a conversation is resumed. Use the agent's own options, such as which model it uses.\n" +
					"Type them with a space between; put one with spaces in \"quotes\".",
				example: `args = ["--model", "opus"]`},
			settingRow{table: table, key: "env", kind: sEnv,
				desc:    "Environment variables the agent gets, on top of those nerdr has. Type them as NAME=value with a space between. NERDR_ and HERDR_ variables are nerdr's own and cannot be set here.",
				example: `env = { HTTPS_PROXY = "http://proxy:8080" }`},
			settingRow{table: table, key: "command", kind: sList, def: fmt.Sprintf("%q", agents.DefaultSpec(k).Command),
				desc:    "The program that starts the agent. Change it to run the agent through a wrapper, such as a sandbox, or a copy installed elsewhere. The first word must be a program on your PATH, or the name of a [wrappers.<name>] script in the config file. nerdr adds args, and then its own arguments for the conversation, at the end; a wrapper must pass them on.",
				example: fmt.Sprintf(`command = ["my-sandbox", "--", %q]`, string(k))},
			settingRow{table: table, key: "sandboxed", kind: sBool, def: "false",
				desc: "Say that command runs the agent in a sandbox, so nerdr is not its way out: " +
					"nerdr does not open terminals for it, start agents or tabs that are not sandboxed, pass its messages to them, or let it read their panes or the other tabs.\n" +
					"Reviews of its work also run only in sandboxed agents.\n" +
					"It takes effect when the agent next starts. It does not make a sandbox: command must.",
				example: `sandboxed = true`},
			settingRow{table: table, key: "check_command", kind: sList,
				desc: "With sandboxed on: what nerdr's check of the sandbox runs through, for a wrapper that does not take the agent's program as a word of its own in command, but picks the agent with an option, or by default. " +
					"nerdr adds its own program and arguments at the end; the command must run them in the same sandbox as the agent.\n" +
					"Empty: the check runs through command, with nerdr in place of the agent's program.\n" +
					"If this command gives nerdr another sandbox policy than the agent's, the check does not try the sandbox the agent gets.",
				example: `check_command = ["my-sandbox", "exec", "--"]`},
			settingRow{table: table, key: "sandbox_check", kind: sChoice, choices: []string{agents.CheckAlways, agents.CheckOnce}, def: `"always"`,
				desc: "With sandboxed on: how often nerdr checks the sandbox before the agent starts, which takes as long as the sandbox takes to start.\n" +
					"always: before every start, in that tab's folder and environment.\n" +
					"once: until a check passes, then not again while nerdr's core runs, unless this agent's settings, the wrapper or the repository change. " +
					"Quicker, but a sandbox whose own files or environment loosen it meanwhile is not noticed until the core starts again.",
				example: `sandbox_check = "once"`},
			settingRow{table: "review.args", key: string(k), label: "review args", kind: sList,
				desc:    "Arguments added when this agent reviews another's work, after its args. Reviewers are told not to change files; this is where you make sure they cannot, with the agent's own read-only mode.",
				example: reviewArgsExample(k)},
		)
		if agents.TakesModel(k) {
			rows = append(rows, settingRow{table: "review.models", key: string(k), label: "review model", kind: sText,
				desc: "The model this agent reviews with, in its own names; empty: the one it starts with otherwise. " +
					"A model picked in the review pane (m), or given to nerdr request-review, goes for that review instead.",
				example: string(k) + ` = "` + reviewModelExample(k) + `"`},
				settingRow{table: "tester.models", key: string(k), label: "tester model", kind: sText,
					desc: "The model this agent tests with, as a tab's tester, in its own names; empty: the one it starts with otherwise. " +
						"A model picked in the tester's pane (m) is kept here; one given to nerdr tester goes for that tester instead.",
					example: string(k) + ` = "` + reviewModelExample(k) + `"`})
		}
	}
	// Each heading starts a group of its tab, the first in settingTabs
	// whose groups name it.
	tab := ""
	for i, r := range rows {
		if r.heading() {
			for _, t := range settingTabs {
				for _, g := range t.groups {
					if r.label == g || strings.HasPrefix(r.label, g) && strings.HasSuffix(g, ": ") {
						tab = t.name
					}
				}
			}
		}
		rows[i].tab = tab
	}
	return rows
}

// settingTabs are the dialog's tabs, in order, each with the headings of
// its groups; "Agent: " is the start of every agent's.
var settingTabs = []struct {
	name   string
	groups []string
}{
	{"General", []string{"Keys and mouse", "Folders", "Programs", "Keep awake", "Plugins"}},
	{"Screen", []string{"Screen"}},
	{"Tabs", []string{"Tabs"}},
	{"Notifications", []string{"Notifications"}},
	{"Agents", []string{"Code review", "Tester", "Aliases", "Agent: "}},
}

// reviewArgsExample is review args' example for agent k: its own
// read-only mode, where nerdr knows it.
func reviewArgsExample(k agents.Kind) string {
	switch k {
	case agents.Codex:
		return `codex = ["--sandbox", "read-only"]`
	case agents.Claude:
		return `claude = ["--permission-mode", "plan"]`
	}
	return ""
}

// reviewModelExample is review model's example for agent k.
func reviewModelExample(k agents.Kind) string {
	switch k {
	case agents.Claude:
		return "opus"
	case agents.OpenCode:
		return "anthropic/claude-opus-5-5"
	}
	return "a-model"
}

// settingAgents are the agents the dialog has a part for: those nerdr
// knows, the installed first, and those of the config's own.
func (m *Model) settingAgents() []agents.Kind {
	out := m.dialogOn().Core.Available()
	for _, k := range agents.All {
		if !core.Contains(out, k) {
			out = append(out, k)
		}
	}
	var own []agents.Kind
	for k := range m.dialogOn().Core.Cfg.Agents {
		if !core.Contains(out, k) {
			own = append(own, k)
		}
	}
	sort.Slice(own, func(i, j int) bool { return own[i] < own[j] })
	return append(out, own...)
}

// reviewAgents are review.agent's choices.
func (m *Model) reviewAgents() []string {
	out := m.agentChoices(config.ReviewOther)
	for _, a := range m.dialogOn().Core.AliasPicks() {
		out = append(out, a.Name)
	}
	return out
}

// aliasRows are the lines of the aliases core's config file sets, by name,
// and the one that adds another.
func (m *Model) aliasRows() []settingRow {
	d, _ := m.dialog.(*settings)
	if d == nil {
		return nil
	}
	const desc = "A name of your own for an agent with a model and an effort. " +
		"Say it wherever an agent is named, as in \"review it with chatgpt\", and it is picked just as set here; the lists +review and +tester open have it too. " +
		"Capitals, spaces and dashes do not matter: \"Chat GPT\" is chatgpt.\n" +
		"agent: the agent it starts. model: in the agent's own name for it; left out, the one it starts with otherwise. " +
		"effort: how hard it thinks, in the agent's own word, for claude, codex, copilot, agy and, with a model, opencode."
	var rows []settingRow
	for _, n := range d.aliases {
		rows = append(rows, settingRow{table: "aliases", key: n, kind: sAlias, desc: desc,
			example: n + ` = { agent = "codex", model = "gpt-6.3-astra", effort = "high" }`})
	}
	return append(rows, settingRow{table: "aliases", key: "new alias", kind: sAlias, adds: true,
		desc:    desc + "\nType the name first: chatgpt agent=codex model=gpt-6.3-astra effort=high",
		example: `chatgpt = { agent = "codex", model = "gpt-6.3-astra", effort = "high" }`})
}

// syncAliases makes the rows anew when the aliases in core's file are not
// those they were made with, the cursor staying on its setting.
func (d *settings) syncAliases(m *Model) {
	set, _ := d.coreRaw["aliases"].(map[string]any)
	names := slices.Sorted(maps.Keys(set))
	if d.editing || slices.Equal(names, d.aliases) {
		return
	}
	at := d.rows[d.cursor]
	was := d.cursor
	d.aliases = names
	d.rows = m.settingRows()
	d.cursor = min(was, len(d.rows)-1)
	for i, r := range d.rows {
		if r.table == at.table && r.key == at.key && r.label == at.label {
			d.cursor = i
			return
		}
	}
	d.cursor = d.next(d.cursor-1, 1) // its alias is gone
}

// aliasEdit is text, as typed for r, as an edit of the config file.
func (m *Model) aliasEdit(d *settings, r settingRow, text string) (config.Edit, error) {
	e := config.Edit{Table: r.table, Key: r.key}
	words, err := splitWords(text)
	if err != nil || len(words) == 0 {
		return e, err
	}
	if r.adds {
		e.Key, words = words[0], words[1:]
		if slices.Contains(d.aliases, e.Key) {
			return e, fmt.Errorf("%s is there already", e.Key)
		}
	}
	var a config.Alias
	for _, w := range words {
		name, value, _ := strings.Cut(w, "=")
		switch name {
		case "agent":
			a.Agent = agents.Kind(strings.ToLower(value))
		case "model":
			a.Model = value
		case "effort":
			a.Effort = value
		default:
			return e, fmt.Errorf("%q is not agent=, model= or effort=", w)
		}
	}
	e.Value = a.Table()
	return e, d.mc.Core.Cfg.CheckAlias(e.Key, a)
}

// newTabAgents are new_tab_agent's choices.
func (m *Model) newTabAgents() []string { return m.agentChoices(config.FirstAgent) }

// agentChoices is first, then the agents there are to name.
func (m *Model) agentChoices(first string) []string {
	out := []string{first}
	for _, k := range m.dialogOn().Core.Available() {
		if string(k) != first {
			out = append(out, string(k))
		}
	}
	return out
}

func (d *settings) reload() {
	raw, err := config.Raw()
	d.raw, d.err = raw, ""
	if err != nil {
		d.err = err.Error()
	}
}

// value is what the file sets for r, and whether it sets it.
func (d *settings) value(r settingRow) (any, bool) {
	cur := d.raw
	if config.ScopeOf(r.table, r.key) == config.ScopeCore {
		cur = d.coreRaw
	}
	if r.table != "" {
		for _, part := range strings.Split(r.table, ".") {
			next, ok := cur[part].(map[string]any)
			if !ok {
				return nil, false
			}
			cur = next
		}
	}
	v, ok := cur[r.key]
	return v, ok
}

// text is r's value as it is typed: words for a list, NAME=value for
// variables.
func (d *settings) text(r settingRow) string {
	v, ok := d.value(r)
	if !ok {
		return ""
	}
	switch v := v.(type) {
	case string:
		return v
	case []any:
		var words []string
		for _, w := range v {
			words = append(words, quoteWord(fmt.Sprint(w)))
		}
		return strings.Join(words, " ")
	case map[string]any:
		var names []string
		for k := range v {
			names = append(names, k)
		}
		sort.Strings(names)
		var words []string
		for _, k := range names {
			words = append(words, quoteWord(k+"="+fmt.Sprint(v[k])))
		}
		return strings.Join(words, " ")
	}
	return fmt.Sprint(v)
}

// current is r's value, the file's or the default, as text.
func (d *settings) current(r settingRow) string {
	if _, ok := d.value(r); ok {
		return d.text(r)
	}
	if s, err := strconv.Unquote(r.def); err == nil {
		return s
	}
	return r.def
}

// span is where the cursor's tab's rows are: from lo to before hi.
func (d *settings) span() (lo, hi int) {
	if d.cursor >= len(d.rows) {
		return 0, len(d.rows)
	}
	tab := d.rows[d.cursor].tab
	lo, hi = d.cursor, d.cursor+1
	for lo > 0 && d.rows[lo-1].tab == tab {
		lo--
	}
	for hi < len(d.rows) && d.rows[hi].tab == tab {
		hi++
	}
	return lo, hi
}

// switchTab puts the cursor on the first setting of the next tab (step 1)
// or the one before (-1).
func (d *settings) switchTab(step int) {
	if len(d.rows) == 0 {
		return
	}
	i := 0
	for j, t := range settingTabs {
		if t.name == d.rows[d.cursor].tab {
			i = j
		}
	}
	d.showTab(settingTabs[(i+step+len(settingTabs))%len(settingTabs)].name)
}

// showTab puts the cursor on the first setting of the tab name.
func (d *settings) showTab(name string) {
	for i, r := range d.rows {
		if r.tab == name {
			d.cursor, d.top, d.about = i, i, false
			d.cursor = d.next(i-1, 1)
			return
		}
	}
}

// next is the setting step rows from from, in the cursor's tab: from
// itself when there is none.
func (d *settings) next(from, step int) int {
	lo, hi := d.span()
	for i := from + step; i >= lo && i < hi; i += step {
		if !d.rows[i].heading() {
			return i
		}
	}
	if from < 0 {
		return 0
	}
	return from
}

func (d *settings) key(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	if d.editing {
		switch msg.String() {
		case "esc":
			d.editing = false
			return nil
		case "enter":
			d.editing = false
			return m.saveSetting(d, d.rows[d.cursor], d.input.Value())
		}
		var cmd tea.Cmd
		d.input, cmd = d.input.Update(m.typed(msg))
		return cmd
	}
	r := d.rows[d.cursor]
	from := d.cursor
	defer func() {
		if d.cursor != from {
			d.about = false
		}
	}()
	switch msg.String() {
	case "?", "i":
		d.about = !d.about
	case "esc", "q", "ctrl+c":
		m.dialog = nil
	case "up", "k":
		d.cursor = d.next(d.cursor, -1)
	case "down", "j":
		d.cursor = d.next(d.cursor, 1)
	case "pgup":
		for range 10 {
			d.cursor = d.next(d.cursor, -1)
		}
	case "pgdown":
		for range 10 {
			d.cursor = d.next(d.cursor, 1)
		}
	case "home", "g":
		lo, _ := d.span()
		d.cursor = d.next(lo-1, 1)
	case "end", "G":
		_, hi := d.span()
		d.cursor = d.next(hi, -1)
	case "tab", "right", "l":
		d.switchTab(1)
	case "shift+tab", "left", "h":
		d.switchTab(-1)
	case "d", "delete", "backspace":
		return m.saveSetting(d, r, "")
	case "-":
		return m.stepSetting(d, r, -1)
	case "+", "=":
		return m.stepSetting(d, r, 1)
	case "enter", "space":
		switch r.kind {
		case sBool, sChoice:
			return m.stepSetting(d, r, 1)
		}
		d.edit(r)
		return textinput.Blink
	}
	return nil
}

// edit starts typing r's value.
func (d *settings) edit(r settingRow) {
	in := newInput()
	in.Prompt = ""
	in.SetValue(d.text(r))
	if r.def != "" {
		in.Placeholder = d.current(settingRow{def: r.def})
	}
	if r.adds {
		in.Placeholder = "chatgpt agent=codex model=gpt-6.3-astra effort=high"
	}
	in.Focus()
	in.CursorEnd()
	d.input, d.editing = in, true
}

// stepSetting turns r on or off, or to the next (step 1) or previous of its
// choices, or its number up or down.
func (m *Model) stepSetting(d *settings, r settingRow, step int) tea.Cmd {
	cur := d.current(r)
	switch r.kind {
	case sBool:
		on := cur == "true"
		return m.saveSetting(d, r, strconv.FormatBool(!on))
	case sInt:
		n, _ := strconv.Atoi(cur)
		return m.saveSetting(d, r, strconv.Itoa(min(max(n+step, r.lo), r.hi)))
	case sChoice, sText:
		if len(r.choices) == 0 {
			return nil
		}
		i := 0
		for j, c := range r.choices {
			if c == cur {
				i = j
			}
		}
		return m.saveSetting(d, r, r.choices[(i+step+len(r.choices))%len(r.choices)])
	}
	return nil
}

// saveSetting writes text as r's value to the config file, "" removing it
// so the default holds, and takes the file in.
func (m *Model) saveSetting(d *settings, r settingRow, text string) tea.Cmd {
	if r.kind == sAlias {
		e, err := m.aliasEdit(d, r, strings.TrimSpace(text))
		switch {
		case err != nil:
			d.err = r.key + ": " + err.Error()
			return nil
		case r.adds && e.Value == "":
			return nil
		}
		if e.Value == "" {
			if in := d.mc.Core.Cfg.AliasUsedIn(e.Key); in != "" {
				d.err = e.Key + " is " + in + ": pick another there first"
				return nil
			}
		}
		d.err = ""
		return m.editCoreConfig(e.Key, core.EditConfig{Keys: []config.Edit{e}})
	}
	value, err := tomlValue(r, strings.TrimSpace(text))
	if err != nil {
		d.err = r.key + ": " + err.Error()
		return nil
	}
	if config.ScopeOf(r.table, r.key) == config.ScopeCore {
		// Core's to write, where it runs; the dialog reads it again
		// once saved.
		return m.editCoreConfig(r.key, core.EditConfig{Keys: []config.Edit{{Table: r.table, Key: r.key, Value: value}}})
	}
	if err := config.SetKey(r.table, r.key, value); err != nil {
		d.err = r.key + ": not saved: " + err.Error()
		return nil
	}
	d.reload()
	return m.applySettings(r)
}

// tomlValue is text, as typed for r, as the config file writes it; ""
// for none.
func tomlValue(r settingRow, text string) (string, error) {
	if text == "" {
		return "", nil
	}
	switch r.kind {
	case sBool:
		b, err := strconv.ParseBool(text)
		if err != nil {
			return "", fmt.Errorf("true or false")
		}
		return strconv.FormatBool(b), nil
	case sInt:
		n, err := strconv.Atoi(text)
		if err != nil || n < r.lo || n > r.hi {
			return "", fmt.Errorf("a number from %d to %d", r.lo, r.hi)
		}
		return strconv.Itoa(n), nil
	case sList:
		words, err := splitWords(text)
		if err != nil {
			return "", err
		}
		return config.List(words), nil
	case sEnv:
		words, err := splitWords(text)
		if err != nil {
			return "", err
		}
		env := map[string]string{}
		for _, w := range words {
			name, value, ok := strings.Cut(w, "=")
			if !ok || name == "" {
				return "", fmt.Errorf("%q is not NAME=value", w)
			}
			env[name] = value
		}
		return config.Table(env), nil
	}
	return config.Quote(text), nil
}

// applySettings takes in the config file after r was changed in it.
func (m *Model) applySettings(settingRow) tea.Cmd { return m.reloadConfig() }

// restartSettings are what nerdr reads only when it starts, each as a
// config has it: they keep their value until then. The prefix is the key
// the terminal's input is split by, say.
var restartSettings = []struct {
	key string
	get func(config.Config) string
}{
	{"prefix", func(c config.Config) string { return c.Prefix }},
	{"worktrees_dir", func(c config.Config) string { return c.WorktreesDir }},
	{"mouse", func(c config.Config) string { return fmt.Sprint(c.Mouse != nil && *c.Mouse) }},
	{"install", func(c config.Config) string { return c.Install }},
	{"data_dir", func(c config.Config) string { return c.DataDir }},
	{"fps", func(c config.Config) string { return strconv.Itoa(c.FPS) }},
}

// reloadConfig takes in the config file, however it was changed. What
// restartSettings has keeps its value, and a toast says which of those
// changed, once for each new value.
func (m *Model) reloadConfig() tea.Cmd {
	c, err := config.Load()
	if err != nil {
		m.toast(err.Error())
		return nil
	}
	home := m.home()
	old := home.Core.Cfg
	if home.Conn != nil {
		// Core's own settings are in the file where it runs, which it
		// watches itself; this one's are the TUI's alone.
		c = config.Merge(old, c)
	}
	var pending []string
	if m.restartNoted == nil {
		m.restartNoted = map[string]string{}
	}
	for _, rs := range restartSettings {
		v := rs.get(c)
		switch {
		case v == rs.get(old):
			delete(m.restartNoted, rs.key)
		case m.restartNoted[rs.key] != v:
			m.restartNoted[rs.key] = v
			pending = append(pending, rs.key)
		}
	}
	c.Prefix, c.WorktreesDir, c.Mouse = old.Prefix, old.WorktreesDir, old.Mouse
	c.Install, c.DataDir, c.EnabledSkills, c.FPS = old.Install, old.DataDir, old.EnabledSkills, old.FPS
	// The TUI's own settings are each machine's copy's too, and go to
	// each machine's core.
	for _, mc := range m.fleet.Live() {
		if mc == home {
			mc.Core.Cfg = c
		} else {
			mc.Core.Cfg = config.Merge(mc.Core.Cfg, c)
		}
		if !mc.Away {
			m.doOn(mc, core.SetConfig{Cfg: mc.Core.Cfg})
		}
	}
	browser.Setting = c.Browser
	lightSymbols = c.StatusLights == "symbols"
	editor.File, editor.Worktree = c.Editor, c.WorktreeEditor
	switch len(pending) {
	case 0:
	case 1:
		m.toast(pending[0] + " changed: restart nerdr to use it")
	default:
		m.toast(strings.Join(pending, ", ") + " changed: restart nerdr to use them")
	}
	// Only what changed in the file: the panel's width and the details
	// are changed in nerdr too, and a reload must not undo that.
	if old.TabDetails == nil || *c.TabDetails != *old.TabDetails {
		m.showDetails = *c.TabDetails
	}
	resize := false
	if on := c.BottomBar == nil || *c.BottomBar; old.BottomBar == nil || on != *old.BottomBar {
		m.bottomBar = on
		resize = true
	}
	if c.TabBar != old.TabBar {
		m.sideBar, m.sideSmall = strings.HasPrefix(c.TabBar, "left"), c.TabBar == "left-small"
		resize = true
	}
	// The dialog's panel, and each view pane's.
	set := func() tea.Cmd {
		if old.FunctionKeys == nil || *c.FunctionKeys != *old.FunctionKeys {
			m.review = m.review.SetScreenKeys(m.screenMenuKeys())
		}
		if c.GitHubRefresh != old.GitHubRefresh {
			m.review = m.review.SetPRRefresh(home.Core.GithubEvery(core.PrPanelEvery))
		}
		var colors tea.Cmd
		if c.DiffColors != old.DiffColors {
			m.review, colors = m.review.SetDiffColors(c.DiffColors)
		}
		return colors
	}
	colors := tea.Batch(set(), m.eachView(func(*core.Tab, *core.PaneTab) tea.Cmd { return set() }))
	if c.PaneMinWidth != old.PaneMinWidth || c.PaneMinHeight != old.PaneMinHeight ||
		(c.PaneStack == nil || *c.PaneStack) != (old.PaneStack == nil || *old.PaneStack) || core.IsOn(c.KeyPanel) != core.IsOn(old.KeyPanel) {
		resize = true
	}
	if resize {
		return tea.Batch(colors, m.resize())
	}
	return colors
}

// configCheck takes in the config file when it has changed since the
// last look: edited by hand, or by nerdr itself, which reloading again
// does no harm.
func (m *Model) configCheck() tea.Cmd {
	st, err := os.Stat(config.Path())
	if err != nil {
		return nil
	}
	if st.ModTime().Equal(m.cfgMod) {
		return nil
	}
	m.cfgMod = st.ModTime()
	return m.reloadConfig()
}

func (d *settings) view(m *Model, w, h int) string {
	d.syncAliases(m)
	inner := min(max(w-8, 40), 110)
	keyW := 0
	for _, r := range d.rows {
		keyW = max(keyW, lipgloss.Width(rowName(r)))
	}
	foot := d.footer(m, inner)
	var about []string
	if d.about {
		about = d.aboutLines(inner)
	}
	tabs := d.tabsLine(m)
	listH := max(h-len(foot)-8, 3)
	rowsH := max(listH-len(about), 1)
	// Two lines of what is around the cursor stay in view, where there are.
	margin := min(2, (rowsH-1)/2)
	lo, hi := d.span()
	d.top = min(max(d.top, lo), hi)
	if d.cursor-margin < d.top {
		d.top = max(d.cursor-margin, lo)
	}
	if d.cursor+margin >= d.top+rowsH {
		d.top = min(d.cursor+margin-rowsH+1, max(hi-rowsH, lo))
	}
	lines := []string{tabs, ""}
	for i := d.top; i < hi && i < d.top+rowsH; i++ {
		r := d.rows[i]
		if i == d.cursor {
			lines = append(lines, about...)
		}
		if r.heading() {
			if r.label == r.tab {
				continue // the tab's name says it
			}
			lines = append(lines, lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("110")).Render(r.label))
			continue
		}
		mark := "  "
		if i == d.cursor {
			mark = keyHint("▸ ")
		}
		name := rowName(r)
		val := d.shown(r)
		if len(m.fleet.Machines()) > 1 && config.ScopeOf(r.table, r.key) == config.ScopeCore {
			val += dim("  " + machineLabel(d.mc) + "'s")
		}
		if i == d.cursor && d.editing {
			d.input.SetWidth(max(inner-keyW-6, 10))
			val = d.input.View()
		}
		line := mark + name + strings.Repeat(" ", keyW-lipgloss.Width(name)+2) + val
		line = ansi.Truncate(line, inner, "…")
		i := i
		lines = append(lines, m.onClick(line, func(m *Model) tea.Cmd {
			if d.editing {
				return nil
			}
			if d.cursor == i {
				return d.key(m, keyMsg("enter"))
			}
			d.cursor, d.about = i, false
			return nil
		}))
	}
	// A blank line as wide as the dialog keeps the box from narrowing to
	// whichever lines happen to be in view; box leaves 6 columns for its
	// border and padding.
	lines = append(lines, strings.Repeat(" ", inner))
	return box(m.onTitle("Settings"), append(lines, foot...), inner+6)
}

// tabsLine names the dialog's tabs, the cursor's bold, each a button
// that shows it.
func (d *settings) tabsLine(m *Model) string {
	on := ""
	if d.cursor < len(d.rows) {
		on = d.rows[d.cursor].tab
	}
	var out []string
	for _, t := range settingTabs {
		if t.name == on {
			out = append(out, lipgloss.NewStyle().Bold(true).Underline(true).Foreground(lipgloss.Color("110")).Render(t.name))
			continue
		}
		name := t.name
		out = append(out, m.onClick(dim(name), func(m *Model) tea.Cmd {
			if !d.editing {
				d.showTab(name)
			}
			return nil
		}))
	}
	return strings.Join(out, "   ") + "    " + keyHint("← →") + dim(" view")
}

// aboutLines are what the picked setting does, shown over its line.
func (d *settings) aboutLines(w int) []string {
	r := d.rows[d.cursor]
	desc := r.desc
	if r.restart {
		desc += "\nTakes effect from nerdr's next start."
	}
	style := lipgloss.NewStyle().Foreground(lipgloss.Color("110")).Italic(true)
	var out []string
	for _, para := range strings.Split(desc, "\n") {
		for _, l := range wrapWords(para, w-4) {
			out = append(out, "    "+style.Render(l))
		}
	}
	if r.example != "" {
		where := "Example: "
		if r.table != "" {
			where = "Example, under [" + r.table + "]: "
		}
		out = append(out, "    "+style.Render(where)+ansi.Truncate(r.example, w-4-lipgloss.Width(where), "…"))
	}
	return out
}

// rowName is the setting's name in its line.
func rowName(r settingRow) string {
	if r.label != "" {
		return r.label
	}
	return r.key
}

// shown is r's value in its line: the file's, or the default dimmed.
func (d *settings) shown(r settingRow) string {
	_, set := d.value(r)
	s := d.current(r)
	switch r.kind {
	case sBool:
		if s == "true" {
			s = "on"
		} else {
			s = "off"
		}
	case sChoice, sText:
		if s == "" {
			s = "–"
		}
	case sAlias:
		if r.adds {
			s = "NAME agent=codex model=… effort=high"
		}
	case sList, sEnv:
		if s == "" {
			s = "–"
		}
		if r.key == "command" && !set {
			s = strings.Trim(r.def, `[]"`)
		}
	}
	note := ""
	if n, ok := r.notes[d.current(r)]; ok {
		note = dim("  " + n)
	}
	if !set {
		return dim(s) + note
	}
	return lipgloss.NewStyle().Bold(true).Render(s) + note
}

// footer is where changes go, and the keys.
func (d *settings) footer(m *Model, w int) []string {
	r := d.rows[d.cursor]
	var out []string
	home, _ := os.UserHomeDir()
	if d.err != "" || d.coreErr != "" {
		out = append(out, warn(ansi.Truncate(cmp.Or(d.err, d.mc.Core.ConfigPath()+": "+d.coreErr), w, "…")))
	} else {
		out = append(out, dim(ansi.Truncate("Saved to "+core.TildePath(config.Path(), home)+" as you go; dimmed is the default.", w, "…")))
	}
	out = append(out, dim(ansi.Truncate(m.versionNote(d.mc), w, "…")))
	out = append(out, "")
	if d.editing {
		hint := "enter save · esc cancel"
		switch r.kind {
		case sList:
			hint = "words, space between; \"quote\" one with spaces · " + hint
		case sAlias:
			hint = "agent=codex model=… effort=high · " + hint
			if r.adds {
				hint = "NAME " + hint
			}
		case sEnv:
			hint = "NAME=value, space between · " + hint
		}
		return append(out, m.keys("enter", "save", "esc", "cancel")+dim("  "+strings.TrimSuffix(hint, " · enter save · esc cancel")))
	}
	act := "edit"
	switch r.kind {
	case sBool:
		act = "on/off"
	case sChoice:
		act = "next"
	}
	pairs := []string{"↑↓", "choose", "enter", act}
	if r.kind == sInt || r.kind == sChoice || len(r.choices) > 0 {
		pairs = append(pairs, "- +", "change")
	}
	pairs = append(pairs, "?", "about")
	switch {
	case r.adds: // nothing there to take out
	case r.kind == sAlias:
		pairs = append(pairs, "d", "remove")
	default:
		pairs = append(pairs, "d", "default")
	}
	pairs = append(pairs, "esc", "close")
	return append(out, m.withMachineKey(m.keys(pairs...)))
}

// SetVersion says which version of nerdr this client is, for the
// settings to show beside the version of each machine's.
func (m *Model) SetVersion(v string) { m.version = v }

// versionNote says which version of nerdr the core of mc is, as it said
// when the client last connected to it, and this client's when the two
// differ. Machines of other versions but the same protocol work together:
// it is said here, and nowhere warned of. A machine not connected to says
// so, with the version it had, when it had one.
func (m *Model) versionNote(mc *fleet.Machine) string {
	v := mc.Version
	if mc.Conn == nil && !grey(mc) {
		v = m.version // core in the client's process
	}
	on := "nerdr on " + machineLabel(mc)
	switch {
	case grey(mc) || mc.Away:
		if v == "" {
			return on + ": not connected, its version not known"
		}
		return on + ": not connected; it was " + v + " when last connected"
	case v == "":
		return on + ": its version not known"
	case m.version != "" && v != m.version:
		return "nerdr " + v + " on " + machineLabel(mc) + " · this client is " + m.version
	}
	return "nerdr " + v + " on " + machineLabel(mc)
}

// wrapWords breaks s into lines of at most w columns.
func wrapWords(s string, w int) []string {
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		if line != "" && lipgloss.Width(line)+1+lipgloss.Width(word) > w {
			out = append(out, line)
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

// splitWords splits s at spaces, as a shell would, with "…" and '…' for a
// word with spaces in it.
func splitWords(s string) ([]string, error) {
	var words []string
	var cur strings.Builder
	in, quote := false, rune(0)
	for _, c := range s {
		switch {
		case quote != 0 && c == quote:
			quote = 0
		case quote != 0:
			cur.WriteRune(c)
		case c == '"' || c == '\'':
			quote, in = c, true
		case unicode.IsSpace(c):
			if in {
				words = append(words, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteRune(c)
			in = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("a %c is not closed", quote)
	}
	if in {
		words = append(words, cur.String())
	}
	return words, nil
}

// quoteWord is w as splitWords reads it back.
func quoteWord(w string) string {
	if w != "" && !strings.ContainsAny(w, " \t\"'") {
		return w
	}
	if strings.Contains(w, `"`) {
		return "'" + w + "'"
	}
	return `"` + w + `"`
}
