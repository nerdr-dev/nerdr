package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/config"
	"github.com/nerdr-dev/nerdr/internal/detect"
	"github.com/nerdr-dev/nerdr/internal/hooks"
	"github.com/nerdr-dev/nerdr/internal/state"
)

// Startup titles can animate even though no task has been submitted.
// Exercise the real screen rules, including an idle hook which the screen
// overrides after StaleIdle, without mistaking that override for a work hook.
func TestStartupSpinnerIsNotUnseenWork(t *testing.T) {
	for _, kind := range []agents.Kind{agents.Codex, agents.Claude} {
		for _, hooked := range []bool{false, true} {
			t.Run(string(kind)+map[bool]string{false: "/screen", true: "/idle-hook"}[hooked], func(t *testing.T) {
				a := silent(t)
				a.Agent = kind
				a.Light = StStarting
				now := time.Now()
				if hooked {
					a.Hook = HookAuthority{Source: "test", State: detect.Idle, At: now.Add(-StaleIdle)}
				}
				a.Pane.Focus(false) // focus reports are not user input
				a.Pane.Feed([]byte("\x1b]0;⠙ Agent\x07"))
				a.Classify(false, now)
				if a.Light != StWorking || a.Worked || a.Tasked {
					t.Fatalf("startup: light=%s worked=%v tasked=%v", a.Light.Label(), a.Worked, a.Tasked)
				}
				// A second tick must not turn a screen-derived Hook.State into a task.
				a.Classify(false, now.Add(time.Second))
				if a.Worked {
					t.Fatal("startup counted as work on the next tick")
				}
				a.Pane.Feed([]byte("\x1b]0;✳ Agent\x07"))
				if hooked {
					a.Hook.State = detect.Idle
				}
				a.Classify(false, now.Add(2*time.Second))
				a.Classify(false, now.Add(2*time.Second+IdleAnyway))
				if a.Light != StIdle || a.Worked {
					t.Fatalf("after startup: light=%s worked=%v", a.Light.Label(), a.Worked)
				}
			})
		}
	}
}

func TestTaskFinishesUnseen(t *testing.T) {
	for _, source := range []string{"typed", "queue", "hook"} {
		t.Run(source, func(t *testing.T) {
			a := silent(t)
			a.Agent = agents.Codex
			now := time.Now()
			switch source {
			case "typed":
				a.Pane.Input([]byte("do the task\r"))
			case "queue":
				a.AwaitWork = true
			case "hook":
				tb := &Tab{AgentState: *a}
				c := &Core{Client: NoClient{}, Tabs: []*Tab{tb}}
				c.OnHook(hooks.Report{Method: hooks.ReportAgent, Pane: tb.HookKey(), Source: "test", State: "working"})
				a = &tb.AgentState
			}
			for turn := 0; turn < 2; turn++ {
				a.Pane.Feed([]byte("\x1b]0;⠙ Agent\x07"))
				if source == "hook" {
					a.Hook.State = detect.Working
				}
				a.Classify(false, now)
				if a.Light != StWorking || !a.Worked || !a.Begun || a.AwaitWork {
					t.Fatalf("task not taken up: %+v", a)
				}
				a.Pane.Feed([]byte("\x1b]0;✳ Agent\x07"))
				if source == "hook" {
					a.Hook.State = detect.Idle
				}
				a.Classify(false, now.Add(time.Second))
				a.Classify(false, now.Add(time.Second+IdleAnyway))
				if a.Light != StDone {
					t.Fatalf("finished unseen: %s", a.Light.Label())
				}
				a.Seen()
				if a.Worked || a.Light != StIdle {
					t.Fatal("Seen did not clear completion")
				}
				now = now.Add(time.Minute)
			}
		})
	}
}

func TestStartupPromptCountsAsTaskAndResetsOnRestart(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "agent.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n[ \"$1\" = resume ] && exit 0\nprintf '%s\\n' \"$@\" > \"$0.args\"\nsleep 30\n"), 0755); err != nil {
		t.Fatal(err)
	}
	tb := &Tab{AgentState: Agent{Tab: state.Tab{ID: "first", Name: "first", Dir: dir, Agent: agents.Codex, Messages: []state.Message{{Text: "do the first task", Auto: true}}}}}
	c := &Core{Client: NoClient{}, Tabs: []*Tab{tb}, Cfg: config.Config{Agents: map[agents.Kind]agents.Spec{agents.Codex: {Command: []string{script}}}}}
	askedHelp(c.Cfg.Agents)
	c.Start(tb, false)
	if tb.Pane == nil {
		t.Fatal(tb.Err)
	}
	t.Cleanup(func() { tb.Pane.Close() })
	waitFor(t, "prompt passed as argument", func() bool {
		b, _ := os.ReadFile(script + ".args")
		return strings.Contains(string(b), "do the first task")
	})
	if !tb.Tasked || tb.Pane.Inputs() != 0 || len(tb.Messages) != 0 {
		t.Fatal("startup prompt was not recorded as a task")
	}
	now := time.Now()
	tb.Pane.Feed([]byte("\x1b]0;⠙ Agent\x07"))
	tb.Classify(false, now)
	tb.Pane.Feed([]byte("\x1b]0;✳ Agent\x07"))
	tb.Classify(false, now.Add(time.Second))
	tb.Classify(false, now.Add(time.Second+IdleAnyway))
	if tb.Light != StDone || !tb.Worked {
		t.Fatal("startup task did not finish unseen")
	}
	tb.Pane.Close()
	c.Start(tb, false)
	if tb.Pane == nil {
		t.Fatal(tb.Err)
	}
	if tb.Tasked || tb.Worked {
		t.Fatal("new process inherited task/completion state")
	}
}

// TestCopilotTurnOverWithShellsInTheBackground: copilot 1.0.120, its turn
// over with a shell it started in the background, shows "1 background
// /tasks" at the head of its footer, and its hooks say nothing of it: its
// Stop may come, or (in autopilot) not, while what the shell prints keeps
// the screen from going still. The light is the background's, not work's,
// until the shell is over.
func TestCopilotTurnOverWithShellsInTheBackground(t *testing.T) {
	a := silent(t)
	a.Agent = agents.Copilot
	a.Tasked, a.Worked, a.Begun = true, true, true
	draw := func(footer string) {
		a.Pane.Feed([]byte("\x1b[2J\x1b[H ● Task complete\r\n\r\n ~/w [b]\r\n ▌\r\n " + footer))
	}
	now := time.Now()
	for _, c := range []struct {
		name   string
		hook   HookAuthority
		footer string
		want   Status
		n      int
	}{
		{"stop came", HookAuthority{Source: "s", State: detect.Idle, At: now.Add(-time.Minute)}, "1 background /tasks · Autopilot", StBackground, 1},
		{"no stop", HookAuthority{Source: "s", State: detect.Working, At: now.Add(-time.Minute)}, "2 background /tasks · Autopilot", StBackground, 2},
		{"copilot 1.0.98", HookAuthority{Source: "s", State: detect.Working, At: now.Add(-time.Minute)}, "● Waiting for background shells · 609 B", StBackground, 1},
		{"work just reported", HookAuthority{Source: "s", State: detect.Working, At: now}, "1 background /tasks · Autopilot", StWorking, 0},
		{"subagents going", HookAuthority{Source: "s", State: detect.Working, At: now.Add(-time.Minute), Background: true}, "1 background /tasks · Autopilot", StWorking, 0},
		{"at work on the screen", HookAuthority{Source: "s", State: detect.Working, At: now.Add(-time.Minute)}, "◉ Working ctrl+c interrupt", StWorking, 0},
		{"no hook", HookAuthority{}, "1 background /tasks · Autopilot", StBackground, 1},
		{"shell over", HookAuthority{Source: "s", State: detect.Idle, At: now.Add(-time.Minute)}, "Autopilot", StDone, 0},
	} {
		a.Hook = c.hook
		draw(c.footer)
		if a.Classify(false, now); a.Light != c.want || a.ScreenProcesses != c.n {
			t.Errorf("%s: %s with %d processes (%s), want %s with %d", c.name, a.Light.Label(), a.ScreenProcesses, a.Why, c.want.Label(), c.n)
		}
	}

	// Work reported on a screen already still for longer than an
	// interrupted turn's: it is not taken as interrupted at once, nor as
	// the background, nor the agent as at its prompt for the queue, check
	// after check, until copilot has had the time to draw it.
	draw("1 background /tasks · Autopilot")
	time.Sleep(InterruptQuiet + 100*time.Millisecond)
	now = time.Now()
	a.Hook = HookAuthority{Source: "s", State: detect.Working, At: now}
	for _, at := range []time.Time{now, now.Add(StaleIdle), now.Add(InterruptQuiet - time.Second)} {
		if a.Classify(false, at); a.Light != StWorking || a.ScreenProcesses != 0 || a.AtPrompt() {
			t.Errorf("fresh work on a still screen, %s on: %s with %d processes, at prompt %v (%s)",
				at.Sub(now), a.Light.Label(), a.ScreenProcesses, a.AtPrompt(), a.Why)
		}
	}
}

// TestProgramStatusRulesTheLight: an agent that reports its state with
// OSC 7501, as copilot does unasked, has the light it reports, whatever
// its screen and its hooks say, at once, with no wait for its screen to
// go still; once it clears the status, they say again.
func TestProgramStatusRulesTheLight(t *testing.T) {
	a := silent(t)
	a.Agent = agents.Copilot
	a.Tasked = true
	now := time.Now()
	a.Hook = HookAuthority{Source: "s", State: detect.Idle, At: now.Add(-time.Minute)}
	a.Pane.Feed([]byte("\x1b[2J\x1b[H ● Task complete\r\n\r\n ~/w [b]\r\n ▌\r\n Autopilot"))
	for i, c := range []struct {
		status string
		want   Status
	}{
		{"working", StWorking},
		{"blocked:kind=permission", StBlocked},
		{"working", StWorking},
		{"done", StDone},
		{"working", StWorking},
		{"error", StDone},
		{"working", StWorking},
		{"idle", StDone},
	} {
		a.Pane.Feed([]byte("\x1b]7501;state=" + c.status + ":app=copilot\x1b\\"))
		if a.Classify(false, now.Add(time.Duration(i)*time.Second)); a.Light != c.want {
			t.Errorf("%d %s: %s (%s), want %s", i, c.status, a.Light.Label(), a.Why, c.want.Label())
		}
	}

	// Cleared: the hook says the turn is over.
	a.Seen()
	a.Pane.Feed([]byte("\x1b]7501;state=working\x07"))
	a.Classify(false, now.Add(10*time.Second))
	a.Pane.Feed([]byte("\x1b]7501;state=clear\x07"))
	if a.Classify(false, now.Add(11*time.Second)); a.Light != StDone || a.Program.State != "" {
		t.Errorf("cleared: %s (%s), status %q", a.Light.Label(), a.Why, a.Program.State)
	}
}

// TestProgramStatusWithShellsInTheBackground: copilot reports work while
// a shell it started runs on in the background, its turn over: the light
// is the background's, as with no status, once copilot has had the time to
// draw work begun; and claude, whose hooks say what it left running, is in
// the background too when it reports its turn done.
func TestProgramStatusWithShellsInTheBackground(t *testing.T) {
	a := silent(t)
	a.Agent = agents.Copilot
	a.Tasked = true
	now := time.Now()
	a.Pane.Feed([]byte("\x1b[2J\x1b[H ● Task complete\r\n\r\n ~/w [b]\r\n ▌\r\n 1 background /tasks · Autopilot\x1b]7501;state=working:app=copilot\x07"))
	if a.Classify(false, now); a.Light != StWorking {
		t.Errorf("work just reported: %s (%s)", a.Light.Label(), a.Why)
	}
	if a.Classify(false, now.Add(InterruptQuiet)); a.Light != StBackground || a.ScreenProcesses != 1 {
		t.Errorf("turn over, shell running: %s with %d (%s)", a.Light.Label(), a.ScreenProcesses, a.Why)
	}
	a.Pane.Feed([]byte("\x1b[2J\x1b[H ◉ Working ctrl+c interrupt\r\n 1 background /tasks"))
	if a.Classify(false, now.Add(2*InterruptQuiet)); a.Light != StWorking {
		t.Errorf("at work with a shell running: %s (%s)", a.Light.Label(), a.Why)
	}

	c := silent(t)
	c.Agent = agents.Claude
	c.Tasked = true
	c.Hook = HookAuthority{Source: "s", State: detect.Working, At: now, Processes: 1}
	c.Pane.Feed([]byte("\x1b]7501;state=done:app=claude-code\x07"))
	if c.Classify(false, now); c.Light != StBackground {
		t.Errorf("claude done with a command running: %s (%s)", c.Light.Label(), c.Why)
	}
	c.Pane.Feed([]byte("\x1b]7501;state=working:app=claude-code\x07"))
	if c.Classify(false, now.Add(time.Second)); c.Light != StWorking || c.Hook.Processes != 0 {
		t.Errorf("claude at work again: %s with %d (%s)", c.Light.Label(), c.Hook.Processes, c.Why)
	}
}

// TestProgramStatusBeforeStop: work claude reported before its Stop, read
// only after it, is not work since: the commands the Stop says it left
// running still count, as they do when it then reports the turn done; and
// a turn reported done while the Stop waits on a subagent is not done.
func TestProgramStatusBeforeStop(t *testing.T) {
	c := silent(t)
	c.Agent = agents.Claude
	c.Tasked = true
	c.Pane.Feed([]byte("\x1b]7501;state=working:app=claude-code\x07"))
	time.Sleep(time.Millisecond)
	now := time.Now()
	c.Hook = HookAuthority{Source: "s", State: detect.Working, At: now, Processes: 1}
	if c.Classify(false, now); c.Light != StBackground || c.Hook.Processes != 1 {
		t.Errorf("working, then the Stop: %s with %d (%s)", c.Light.Label(), c.Hook.Processes, c.Why)
	}
	c.Pane.Feed([]byte("\x1b]7501;state=done:app=claude-code\x07"))
	if c.Classify(false, now.Add(time.Second)); c.Light != StBackground {
		t.Errorf("then done: %s (%s)", c.Light.Label(), c.Why)
	}

	s := silent(t)
	s.Agent = agents.Claude
	s.Tasked = true
	s.Hook = HookAuthority{Source: "s", State: detect.Working, At: now, Background: true}
	s.Pane.Feed([]byte("\x1b]7501;state=done:app=claude-code\x07"))
	if s.Classify(false, now.Add(time.Second)); s.Light != StWorking {
		t.Errorf("done with a subagent going: %s (%s)", s.Light.Label(), s.Why)
	}
}
