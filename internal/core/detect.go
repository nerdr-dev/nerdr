package core

import (
	"fmt"
	"time"

	"github.com/nerdr-dev/nerdr/internal/detect"
	"github.com/nerdr-dev/nerdr/internal/term"
)

// ScreenReading is what an agent's screen was found to say, for the pane,
// the manifest and the snapshot it was read with.
type ScreenReading struct {
	pane *term.Pane
	id   string
	gen  uint64
	Res  detect.Result
	// Processes is what detect.BackgroundProcesses reads on the screen.
	Processes int
	// Status is the state the agent last reported with OSC 7501, "" for
	// none, and when it did: see detect.Input.
	Status   string
	StatusAt time.Time
}

// ReadScreen is what the agent's screen says by its manifest. The
// snapshot is read again only once it has changed.
func (a *Agent) ReadScreen() detect.Result {
	in, gen := a.Pane.SnapshotGen()
	id := a.AgentID()
	if r := a.Reading; r.pane == a.Pane && r.id == id && r.gen == gen {
		return r.Res
	}
	res := detect.For(id).Classify(in)
	a.Reading = ScreenReading{pane: a.Pane, id: id, gen: gen, Res: res, Processes: detect.BackgroundProcesses(id, in), Status: in.Status, StatusAt: in.StatusAt}
	return res
}

func (a *Agent) AgentID() string {
	if a.DetectAs != "" {
		return a.DetectAs
	}
	return string(a.Agent)
}

// SetStatus changes a tab's light and records when.
func (a *Agent) SetStatus(s Status) {
	if a.Light != s {
		a.Light = s
		a.Changed = time.Now()
	}
}

// IdleDebounce is how long a working agent must look idle before it is
// shown as idle: agents briefly redraw their prompt between steps.
const IdleDebounce = 1200 * time.Millisecond

// A working agent animates something — a spinner, a clock — so one that
// has really stopped also stops drawing. Read off the screen, working turns
// idle only once the screen has been still for QuietForIdle as well, or has
// looked idle for IdleAnyway (an agent that keeps drawing when idle is not
// kept working for ever).
const (
	QuietForIdle = 2500 * time.Millisecond
	IdleAnyway   = 20 * time.Second
)

// InterruptQuiet is how long the screen of an agent whose hooks said it was
// working must be still, and look idle, to be taken as idle after all: a
// turn interrupted with esc ends without the hook that says so.
const InterruptQuiet = 6 * time.Second

// StaleBlocked is how long after its hooks said the agent asks something
// the screen is believed if it shows no question: by then the dialog has
// been drawn, so one not shown has been answered or dismissed.
const StaleBlocked = 2 * time.Second

// StaleIdle is how long after its hooks said the turn is over the screen
// is believed if it shows work: the title's spinner can outlast the Stop
// that ends the turn by a moment.
const StaleIdle = 2 * time.Second

// Classify reads the tab's screen and updates its light. visible is whether
// the user is looking at the tab right now.
func (a *Agent) Classify(visible bool, now time.Time) {
	if a.Pane == nil {
		if a.Light == StStarting || a.Light == StAsleep {
			return // not started yet: see start, and sleep.go
		}
		a.SetStatus(StExited)
		return
	}
	if exited, _, _ := a.Pane.Exited(); exited {
		a.SetStatus(StExited)
		return
	}
	if a.Spinoff.Asks() || a.AsksRun != "" || a.AsksRepos != "" {
		// nerdr itself is waiting for the user, whatever the agent does:
		// to go through the parts it split off, or to say whether it may
		// run a plugin or have repositories added to the tab.
		a.SetStatus(StBlocked)
		return
	}
	var res detect.Result
	hooked := a.Hook.Source != ""
	a.ReadScreen()
	if st := a.Reading.Status; st != a.Program.State {
		a.Program.State, a.Program.Since = st, now
	}
	a.Program.At = a.Reading.StatusAt
	reported, ok := a.Program.Detect()
	// Work just reported: the screen may not show it yet.
	fresh := hooked && a.Hook.State == detect.Working && now.Sub(a.Hook.At) < InterruptQuiet ||
		ok && reported == detect.Working && now.Sub(a.Program.Since) < InterruptQuiet
	if ok {
		res.State = a.programState(reported)
		a.Why = fmt.Sprintf("program status %s since %s ago", a.Program.State, now.Sub(a.Program.Since).Round(time.Second))
		if hooked {
			a.Why += fmt.Sprintf(", hook %v", a.Hook.State)
		}
		if res.State == detect.Idle && a.Raw != detect.Idle {
			a.IdleSince = now.Add(-IdleAnyway)
		}
	} else if hooked {
		res.State = a.HookState(now)
		r := a.Reading.Res
		a.Why = fmt.Sprintf("hook %v %s ago, screen %v by %s, quiet %s", a.Hook.State,
			now.Sub(a.Hook.At).Round(time.Second), r.State, r.Rule, a.Pane.Quiet().Round(100*time.Millisecond))
		if res.State == detect.Idle && a.Raw != detect.Idle {
			a.IdleSince = now.Add(-IdleAnyway)
		}
	} else {
		man := detect.For(a.AgentID())
		res = a.ReadScreen()
		if res.Skip {
			return
		}
		a.Why = fmt.Sprintf("screen %v by %s, quiet %s", res.State, res.Rule, a.Pane.Quiet().Round(100*time.Millisecond))
		if res.Rule == detect.FallbackRule && a.Raw == detect.Working && man.KnowsIdle() {
			// A screen no rule knows says nothing: an agent that was
			// working is not taken to be done because of it. Unless the
			// manifest has no idle rule, as opencode's has not: then
			// the fallback is the idle screen, and the quiet screen below
			// is what tells a pause from the end of the turn.
			res.State = detect.Working
		}
		if res.State == detect.Idle && a.Raw != detect.Idle {
			a.IdleSince = now
		}
	}
	a.ScreenProcesses = a.screenProcesses(hooked, fresh)
	if a.ScreenProcesses > 0 && res.State != detect.Blocked {
		res.State = detect.Working
	}
	if a.AwaitWork || a.Pane.Inputs() > 0 {
		a.Tasked = true
	}
	a.Raw = res.State
	switch res.State {
	case detect.Working:
		// Agents animate during startup too. Only work after a task
		// was given can leave an unseen result for the user.
		if a.Tasked {
			a.Worked = true
		}
		a.FirstToCome = false // taken up, if it had one
		if hooked && a.Hook.Processes > 0 && !a.backToWork(now) || a.ScreenProcesses > 0 {
			// The turn is over, and only what it left running goes on:
			// that is not the agent taking up a message sent from the
			// queue, nor a reason to carry on with a queue a stall paused.
			// The prompt it takes reports work with no processes.
			a.SetStatus(StBackground)
		} else {
			a.AwaitWork, a.QueuePaused, a.Begun = false, false, true
			a.SetStatus(StWorking)
		}
	case detect.Blocked:
		a.AwaitWork = false // it has taken the message up: it asks about it
		a.FirstToCome = false
		a.Begun = true
		a.SetStatus(StBlocked)
	case detect.Idle:
		if a.Light == StWorking {
			idleFor := now.Sub(a.IdleSince)
			if idleFor < IdleDebounce || (idleFor < IdleAnyway && a.Pane.Quiet() < QuietForIdle) {
				return
			}
		}
		if a.Worked && !visible {
			a.SetStatus(StDone)
		} else if a.Light != StDone || visible {
			a.SetStatus(StIdle)
		}
		if visible {
			a.Worked = false
		}
	default:
		a.SetStatus(StUnknown)
	}
}

// ProgramStatus is what the agent last said of itself with OSC 7501, the
// program status protocol, and when it said so; see term/status.go.
type ProgramStatus struct {
	State string // working, blocked, idle, done or error; "" for none
	// At is when the agent last reported it, the same again or not, as
	// the terminal took it: zero when not known, as after a restart.
	At time.Time
	// Since is when the state was first seen to be what it is.
	Since time.Time
}

// Detect is the state the status stands for, and whether there is one.
func (p ProgramStatus) Detect() (detect.State, bool) {
	switch p.State {
	case "working":
		return detect.Working, true
	case "blocked":
		return detect.Blocked, true
	case "idle", "done", "error":
		return detect.Idle, true
	}
	return detect.Unknown, false
}

// programState is the state of an agent that reports it with OSC 7501, as
// copilot does unasked, and claude once asked, from reported. The agent
// knows what it is doing better than its screen or its hooks can say, so
// both are left out, as herdr does — but for what its hooks say it left
// going in the background, which the status may not count: claude's turn
// over with subagents, or commands it started, still running is not done
// (with commands alone, it is the background's). Work it reports after
// the hook, as the terminal took the report, is its own again; with
// commands left running, see backToWork.
func (a *Agent) programState(reported detect.State) detect.State {
	if a.Hook.Source == "" || a.Hook.State != detect.Working || a.Hook.Processes == 0 && !a.Hook.Background {
		return reported
	}
	switch {
	case reported == detect.Working && a.Program.At.After(a.Hook.At):
		if a.Hook.Processes == 0 {
			a.Hook.Background = false
		}
	case reported == detect.Idle:
		return detect.Working
	}
	return reported
}

// backToWork reports whether an agent whose hooks said its turn is over,
// with commands left running, is at work again by its own status. The
// status alone does not say: claude 2.1.358 reports working right after
// the Stop for as long as they run ("1 shell still running"), at its
// prompt, and a dev server does not end. So its screen must show the work
// too, and not the turn's last spinner. An overlay (overlayRule) is not
// work: it says nothing of the agent under it, and must not pass for it
// taking up a message sent from the queue.
func (a *Agent) backToWork(now time.Time) bool {
	reported, ok := a.Program.Detect()
	if !ok || reported != detect.Working || !a.Program.At.After(a.Hook.At) || now.Sub(a.Hook.At) < StaleIdle {
		return false
	}
	s := a.ReadScreen()
	return s.State == detect.Working && s.Visible && s.Rule != overlayRule
}

// overlayRule is the rule of claude's manifest for what the user opens over
// the agent, /btw and whatever "esc to close" closes, which it has as work.
const overlayRule = "btw_overlay_working"

// screenProcesses is how many commands the agent's screen shows it left
// running in the background once its turn is over, or 0. Copilot's hooks
// do not say: its Stop can come with them running, or not come at all
// (in autopilot), while what they print keeps the screen from going
// still. The count is believed only on a screen that shows no work and
// no question of the agent's own, and not while its hooks have just said
// it works (fresh), nor while it waits on subagents, which are work.
func (a *Agent) screenProcesses(hooked, fresh bool) int {
	r := a.ReadScreen()
	n := a.Reading.Processes
	if n == 0 || r.State != detect.Idle {
		return 0
	}
	if fresh || hooked && a.Hook.Background {
		return 0
	}
	return n
}

// HookState is the state of an agent whose integration reports it. The
// report needs no debounce, and says when a turn is over, which the screen
// cannot always tell from a pause between steps. But some changes come
// with no report, and then a screen that clearly shows the state (a rule
// marked visible) wins:
//
//   - a question on the screen is a question, whatever was reported:
//     claude's trust prompt, an MCP server's, have no hook;
//   - a question reported but gone from the screen has been answered, and
//     the tool runs with no hook until it is done, or dismissed with esc,
//     which ends the turn with no Stop;
//   - work reported, but the screen still and at the prompt, since well
//     after the report too (one still from before it has yet to draw the
//     work): interrupted —
//     unless the turn is over and the agent waits on subagents in the
//     background, as the screen does not show;
//   - the turn reported over, but the screen at work: the agent has taken
//     up work no prompt started, and so no hook reports — claude's, once
//     a command it put in the background is done. The same with commands
//     still running: the news of one that ended, with others going on.
//
// An agent with no idle rule (copilot, cursor, agy, …) has no screen that
// clearly shows it idle: there a screen no rule knows, still for as long
// as an interrupted one, stands for it. Esc in copilot ends a turn, or
// dismisses its question, with no hook at all.
func (a *Agent) HookState(now time.Time) detect.State {
	state := a.Hook.State
	s := a.ReadScreen()
	stillFallback := s.Rule == detect.FallbackRule && !detect.For(a.AgentID()).KnowsIdle() && a.Pane.Quiet() >= InterruptQuiet
	if s.Skip || !s.Visible && !stillFallback {
		return state
	}
	switch {
	case s.State == detect.Blocked:
		return detect.Blocked
	case state == detect.Blocked && now.Sub(a.Hook.At) >= StaleBlocked:
		a.Hook.State = s.State
		return s.State
	case state == detect.Working && s.State == detect.Idle && a.Pane.Quiet() >= InterruptQuiet && now.Sub(a.Hook.At) >= InterruptQuiet && !a.Hook.Background:
		a.Hook.State = detect.Idle
		return detect.Idle
	case state == detect.Working && a.Hook.Processes > 0 && s.State == detect.Working && now.Sub(a.Hook.At) >= StaleIdle:
		a.Hook.Processes, a.Hook.Background = 0, false
		return detect.Working
	case state == detect.Idle && s.State == detect.Working && now.Sub(a.Hook.At) >= StaleIdle:
		a.Hook.State = detect.Working
		return detect.Working
	}
	return state
}

// Seen is called when the user looks at a tab: a finished agent's green
// light has done its job.
func (a *Agent) Seen() {
	if a.Light == StDone {
		a.SetStatus(StIdle)
	}
	a.Worked = false
}
