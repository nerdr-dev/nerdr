package core

import (
	"time"

	"github.com/nerdr-dev/nerdr/internal/detect"
	"github.com/nerdr-dev/nerdr/internal/state"
	"github.com/nerdr-dev/nerdr/internal/term"
)

// Status is what an agent's traffic light shows.
type Status int

const (
	StStarting Status = iota
	StIdle
	StWorking
	StBlocked
	StDone // idle after work the user has not looked at yet
	StUnknown
	StExited
	// StAsleep is an agent nerdr stopped, done and seen, while nobody
	// looked at its tab, to carry its conversation on when it is visited.
	StAsleep
	// StBackground is an agent whose turn is over, with commands or monitors
	// it started still running: a test run it takes up again when it ends,
	// or a dev server that never does. Only the light and the text differ:
	// to everything else in nerdr it is an agent at work (see AtWork), not
	// done until the last of them is over.
	StBackground
)

// AtWork reports whether a turn is still going on, in the agent or in what
// it left running.
func (s Status) AtWork() bool { return s == StWorking || s == StBackground }

// Label is how the status is named to the user.
func (s Status) Label() string {
	switch s {
	case StStarting:
		return "starting"
	case StIdle:
		return "idle"
	case StWorking:
		return "working"
	case StBackground:
		return "background process"
	case StBlocked:
		return "needs input"
	case StDone:
		return "done"
	case StExited:
		return "exited"
	case StAsleep:
		return "asleep"
	}
	return "unknown"
}

// AgentState is Agent under a name that leaves t.Agent, on a Tab that has it
// embedded, the kind of agent, as state.Tab has it.
type AgentState = Agent

// Agent is one agent: what is saved of it, its program, and what is known of
// what it is doing.
type Agent struct {
	state.Tab
	Pane *term.Pane `json:"-"`
	// PidStart is when Pane's process started, as spawn.Proc has it:
	// what tells it from a process given its id once it has ended. 0 when
	// not known.
	PidStart uint64 `json:"-"`
	// Gen names the program it runs, different for each program started, so
	// that work for one started before is not done to the one running now,
	// not even by an agent since replaced by another with the same ID, as a
	// reviewer can be.
	Gen uint64

	Light Status
	// Raw is the state the screen showed at the last check, before the
	// idle debounce; IdleSince is when it last turned idle.
	Raw       detect.State
	IdleSince time.Time
	// AsksRun is the plugin the user is asked whether it may run, "" when
	// none: the light is red until they answer.
	AsksRun string
	// AsksRepos is the repositories the user is asked whether the agent
	// may have added to the tab, by name, "" when none: red as well.
	AsksRepos string
	// Why is what the last check went by, for the debug log: core's
	// alone, and not sent, as it changes at every check.
	Why string `json:"-"`
	// Changed is when Light last changed, to pick the most recent of
	// several agents that need attention.
	Changed time.Time
	// Tasked records that this process has been given work, by a startup
	// prompt, queued message, typed input or a working hook. Startup screen
	// activity alone does not qualify, and Seen does not clear it.
	Tasked bool
	// TakenUp is set when the program was taken up from the holder, where it
	// ran before core was started again: its startup is long over, so work
	// it shows is on something it was given, Tasked or not.
	TakenUp bool
	// Worked is set once the agent has been seen working on a task since it was
	// last looked at; only then does going idle mean "done".
	Worked bool
	// Begun is set once the agent has been seen taking up something it
	// was given, working on it, asking about it or answering it, since it
	// was started, or since nerdr last typed it a message.
	Begun bool
	// PartPutAt is when the user had the prompt of a part split off put in
	// the agent's input (PutIn), until something is seen sent from there:
	// meanwhile what it works on is not the part.
	PartPutAt time.Time
	// Reading is the last reading of the agent's screen, kept while the
	// screen is the same; see ReadScreen.
	Reading ScreenReading `json:"-"`
	// ScreenProcesses is how many commands the agent's screen shows it
	// left running in the background, its turn over: copilot's, whose
	// hooks do not say (see detect.BackgroundProcesses). Like
	// Hook.Processes, it makes the light StBackground.
	ScreenProcesses int
	// Program is the state the agent last reported with OSC 7501, which
	// rules its light while it has one; see programState.
	Program ProgramStatus `json:"-"`

	// FirstToCome is set when the process was started with its first
	// task on the command line, until it is seen taking it up: it may look
	// idle for a moment before it does. See Tab.firstToCome.
	FirstToCome bool
	// DraftHolds is set while a text in the agent's input box holds its
	// queue up: one nerdr put in, until the user sends or clears it (see
	// draftHolds), or one the user typed a short while ago (see typing).
	// Kept here for Lit, where a client has no pane to ask.
	DraftHolds bool
	// AwaitWork is set when a queued message has been sent, until the
	// agent is seen working on it (or SentAt is long past), so the next
	// one is not sent into the same idle moment.
	AwaitWork bool
	// SentGen is the generation of the program it was typed in to.
	SentGen uint64
	SentAt  time.Time
	// EnterAt is when enter was pressed after it; QueuePaused is set when
	// the agent did not take the message up, until the user has looked.
	EnterAt     time.Time
	QueuePaused bool
	// EnterAgain is how many more times enter was pressed after EnterAt,
	// for an agent whose hook had not said it took the prompt; Unsent is
	// set with QueuePaused when the hook never did, so the prompt is most
	// likely still in its input box.
	EnterAgain int
	Unsent     bool
	// SentCommand is set when the message is a slash command or a shell
	// command (/compact, !ls), which an agent may run with no
	// UserPromptSubmit: its screen says whether it was taken up.
	SentCommand bool

	// Hook is what the integration in the agent has reported.
	Hook HookAuthority
	// InSandbox is set while the agent runs as its kind's sandboxed setting
	// said when it was started: see Confined.
	InSandbox bool
	// DetectAs is the agent the screen is read as, and the one its
	// integration reports as; see AgentID.
	DetectAs string
	// StarterTold is set once the agent that started this one has been
	// told it was closed or stopped, for it to be told only once.
	StarterTold bool `json:"-"`
	// OwesStarter is set while the agent has a task or message from the
	// agent that started it that it has not answered with nerdr send; and
	// BlockedTold once that agent has been told this one waits for the
	// user, until it no longer does. See WatchForStarter.
	OwesStarter bool `json:"-"`
	BlockedTold bool `json:"-"`
}

// HookAuthority is what an integration has said about an agent.
type HookAuthority struct {
	Source string // the integration reporting state; "" when none is
	State  detect.State
	At     time.Time // when state was reported
	Msg    string
	Seq    map[string]int64 // the last sequence number taken, per source
	// WorkingAt is when the agent last reported work of its own, with no
	// commands left running in the background: it took a prompt then (the
	// UserPromptSubmit hook), or went on with one.
	WorkingAt time.Time
	// Background says the agent's turn is over, but it waits on work it
	// started in the background, subagents or commands: its screen is
	// still and at the prompt meanwhile, and says nothing of it.
	Background bool
	// Processes is how many commands and monitors that work is, when it
	// is nothing else: the agent is not at work itself, StBackground.
	Processes int
}
