package detect

import (
	"os"
	"path/filepath"
	"testing"
)

func TestClaudeTitleSpinnerIsWorking(t *testing.T) {
	r := For("claude").Classify(Input{Title: "◑ Fixing the tests", Screen: "❯ \n"})
	if r.State != Working {
		t.Fatalf("got %v (%s), want working", r.State, r.Rule)
	}
}

func TestClaudePromptBoxIsIdle(t *testing.T) {
	screen := "● Done.\n\n" +
		"────────────────────────────────────────\n" +
		"❯ \n" +
		"────────────────────────────────────────\n" +
		"  ⏵⏵ auto mode on (shift+tab to cycle)\n"
	r := For("claude").Classify(Input{Title: "✳ Fixing the tests", Screen: screen})
	if r.State != Idle {
		t.Fatalf("got %v (%s), want idle", r.State, r.Rule)
	}
}

// TestClaudeWithABackgroundShell: claude 2.1.312, a command left running
// with run_in_background. Its turn is over, as copilot's is with a shell
// left running: a dev server runs for ever. When the shell ends, claude
// takes its turn up again by itself, and the title's spinner says so.
func TestClaudeWithABackgroundShell(t *testing.T) {
	m := For("claude")
	screen := "● started\n\n" +
		"✻ Cooked for 5s · done 9:08 PM · 1 shell still running\n\n" +
		"────────────────────────────────────────\n" +
		"❯ \n" +
		"────────────────────────────────────────\n" +
		"  ⏵⏵ auto mode on · 1 shell · ← 1 agent\n"
	if r := m.Classify(Input{Title: "✳ Background sleep command", Screen: screen}); r.State != Idle {
		t.Errorf("waiting on the shell: got %v (%s), want idle", r.State, r.Rule)
	}
	if r := m.Classify(Input{Title: "◐ Background sleep command", Screen: screen}); r.State != Working || !r.Visible {
		t.Errorf("woken by the shell's end: got %v (%s, visible %v), want working", r.State, r.Rule, r.Visible)
	}
}

func TestClaudePermissionPromptIsBlocked(t *testing.T) {
	screen := "Bash command\n  rm -rf build\n\nDo you want to proceed?\n❯ 1. Yes\n  2. No\n\nEsc to cancel · Tab to amend\n"
	r := For("claude").Classify(Input{Screen: screen})
	if r.State != Blocked {
		t.Fatalf("got %v (%s), want blocked", r.State, r.Rule)
	}
}

// TestVisibleMarksTheStatesOwnUI covers Result.Visible: a dialog or the
// prompt box is the state's own UI; text that merely tends to go with a
// question is not.
func TestVisibleMarksTheStatesOwnUI(t *testing.T) {
	m := For("claude")
	if r := m.Classify(Input{Screen: "Bash command\n  rm -rf build\n\nDo you want to proceed?\n❯ 1. Yes\n  2. No\n\nEsc to cancel · Tab to amend\n"}); r.State != Blocked || !r.Visible {
		t.Errorf("permission prompt: %+v", r)
	}
	if r := m.Classify(Input{Screen: "Do you want to keep the old name? yes, I think so\n"}); r.State != Blocked || r.Visible {
		t.Errorf("a question in the agent's text: %+v", r)
	}
	if r := m.Classify(Input{Screen: "nothing known\n"}); r.Rule != FallbackRule || r.Visible {
		t.Errorf("fallback: %+v", r)
	}
}

func TestAllBundledManifestsCompile(t *testing.T) {
	files, err := bundled.ReadDir("manifests")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 20 {
		t.Fatalf("only %d manifests bundled", len(files))
	}
	for _, f := range files {
		data, err := bundled.ReadFile("manifests/" + f.Name())
		if err != nil {
			t.Fatal(err)
		}
		m, err := Parse(data)
		if err != nil {
			t.Fatalf("%s: %v", f.Name(), err)
		}
		// For looks a kind up by its file name.
		if m.ID+".toml" != f.Name() {
			t.Errorf("%s has id %q", f.Name(), m.ID)
		}
	}
}

// The codex screens below were captured from codex-cli 0.160.0 running in
// nerdr's own terminal.

const codexTrust = `
  Folder access
  /home/me/src/app

  Trust this folder? Codex can read, edit, and run files here, subject to your permission
  settings. Folder settings can run code automatically, even without a model request. Continue
  only if you trust these files. Your trust decision will be saved.

› 1. Trust and continue
  2. Quit

  enter continue · esc quit
`

const codexWorking = `  >_ OpenAI Codex (v0.160.0)
     /home/me/src/app

› Run the shell command sleep 10 then reply done

• I’ll run sleep 10, then reply.

• Working (9s • esc to interrupt) · 1 background terminal running · /ps to view · /stop to close

› Ask Codex to do anything

  GPT-6.1-Sol default · /home/me/src/app
  ← for agents · ? for shortcuts
`

const codexDone = `  >_ OpenAI Codex (v0.160.0)
     /home/me/src/app

› Reply with just the word hi

• hi

  Worked for 2s • 8:33 PM

› Ask Codex to do anything

  GPT-6.1-Sol default · /home/me/src/app
  ← for agents · ? for shortcuts
`

func TestCodexStates(t *testing.T) {
	m := For("codex")
	for _, c := range []struct {
		name string
		in   Input
		want State
	}{
		{"trust dialog", Input{Screen: codexTrust}, Blocked},
		{"spinner in the title", Input{Title: "⠏ Run sleep 10 command | app", Screen: codexWorking}, Working},
		{"working, no title", Input{Screen: codexWorking}, Working},
		{"done", Input{Title: "Reply with hi | app", Screen: codexDone}, Idle},
		{"done, no title", Input{Screen: codexDone}, Idle},
		{"action required", Input{Title: "Action Required | app", Screen: codexDone}, Blocked},
	} {
		if r := m.Classify(c.in); r.State != c.want {
			t.Errorf("%s: got %v (%s), want %v", c.name, r.State, r.Rule, c.want)
		}
	}
}

// The agy screens below were captured from Antigravity CLI 1.2.16 running
// in nerdr's own terminal.

const agyTrust = `Accessing workspace:
/home/me/src/app

Do you trust the contents of this project?
Antigravity CLI requires permission to read, edit, and execute files here.

> Yes, I trust this folder
  No, exit

  ↑/↓ Navigate · enter Confirm
                                                                                 Gemini 3.8 Flash · high
`

const agyPermission = `  Antigravity CLI 1.2.16
  /home/me/src/app
────────────────────────────────────────────────────────────
> Run the shell command: touch hello.txt

● Bash(touch hello.txt) (ctrl+o to expand)
Command
────────────────────────────────────────────────────────────────────────────────────────────────────────
Requesting permission for:
   touch hello.txt

Run this command?
> 1. Yes, run command
  2. Yes, and always allow in this conversation for commands that start with 'touch'
  3. Yes, and always allow for commands that start with 'touch' (Persist to settings.json)
  4. No, cancel

  ↑/↓ Navigate · tab Amend · ctrl+g edit/expand command
esc to cancel                                                                    Gemini 3.8 Flash · high
`

const agyIdle = `  Antigravity CLI 1.2.16
  /home/me/src/app
────────────────────────────────────────────────────────────────────────────────────────────────────────
>
────────────────────────────────────────────────────────────────────────────────────────────────────────
? for shortcuts                                                                  Gemini 3.8 Flash · high
`

func TestAgyStates(t *testing.T) {
	m := For("agy")
	for _, c := range []struct {
		name   string
		screen string
		want   State
	}{
		{"trust dialog", agyTrust, Blocked},
		{"permission prompt", agyPermission, Blocked},
		{"prompt box", agyIdle, Idle},
	} {
		if r := m.Classify(Input{Screen: c.screen}); r.State != c.want {
			t.Errorf("%s: got %v (%s), want %v", c.name, r.State, r.Rule, c.want)
		}
	}
}

// Captured from Grok Build 1.0.70 in a pseudo-terminal.
func TestGrokStates(t *testing.T) {
	m := For("grok")
	trust := "Do you trust the contents of this directory?\n/some/folder\n\n" +
		"Grok Build may run or modify contents in this directory,\nposing security risks.\n\n" +
		"Yes, proceed\nNo, quit\n"
	for _, c := range []struct {
		name, title, screen string
		want                State
	}{
		{"trust dialog", "grok", trust, Blocked},
		{"working", "⠋ - Waiting for response… - grok", "⠴ Thinking…\n", Working},
		{"permission", "⚠ Action Required - ⠋ - Remove zz.txt… - grok", "(●) Yes, proceed\n(○) No, reject (type to add feedback)\n", Blocked},
		{"idle", "grok", "Worked for 7.9s\n\nShift+Tab:mode  Ctrl+x:shortcuts\n", Idle},
		{"the question quoted", "grok", "Grok asks: do you trust the contents of this directory?\n\nCtrl+x:shortcuts\n", Idle},
	} {
		if r := m.Classify(Input{Title: c.title, Screen: c.screen}); r.State != c.want {
			t.Errorf("%s: got %v (%s), want %v", c.name, r.State, r.Rule, c.want)
		}
	}
}

// The opencode screens below were captured from opencode v2.0.20 running
// in nerdr's own terminal.

func TestOpenCodeStates(t *testing.T) {
	m := For("opencode")
	for _, c := range []struct {
		name string
		in   Input
		want State
	}{
		{"working footer", Input{Screen: "  ╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n  ⬝⬝⬝⬝⬝⬝⬝⬝ esc interrupt  ↓ 1 shell · $0.00  ctrl+p commands  /tmp/opencode\n"}, Working},
		{"permission", Input{Screen: "  △ Permission required\n  bash: ls\n  ⇆ select  enter confirm  esc reject\n"}, Blocked},
		// Questions, captured from opencode 2.6.7.
		{"question", Input{Screen: "  ┃  Which colour?\n  ┃\n  ┃  1. Red\n  ┃     r\n  ┃  3. Type your own answer\n  ┃\n  ┃  ↑↓ select  enter submit  esc dismiss\n  ┃\n"}, Blocked},
		{"one of more questions", Input{Screen: "  ┃  Colour  Sizes  Submit\n  ┃\n  ┃  1. [ ] S\n  ┃\n  ┃  ⇆ tab  ↑↓ select  enter toggle  esc dismiss\n  ┃\n"}, Blocked},
		{"answers to look over", Input{Screen: "  ┃  Colour: Red\n  ┃  Sizes: (not answered)\n  ┃\n  ┃  ⇆ tab  enter submit  esc dismiss\n  ┃\n"}, Blocked},
		{"transcript quotes a question's footer", Input{Screen: "     ↑↓ select  enter submit  esc dismiss\n     That is the footer.\n  ┃\n  ┃\n  ┃  Build · M Fake\n  ╹▀▀▀▀▀▀▀▀\n  /tmp/opencode  ctrl+p commands\n"}, Idle},
		// A conversation that quotes the working hint or the dialog's title
		// above the footer must not read as working or asking.
		{"transcript quotes the hint", Input{Screen: "  - The footer says esc interrupt while working.\n  ╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n  /tmp/opencode  ctrl+p commands\n"}, Idle},
		{"transcript quotes the title", Input{Screen: "  - The permission dialog shows `△ Permission required`.\n"}, Idle},
	} {
		if r := m.Classify(c.in); r.State != c.want {
			t.Errorf("%s: got %v (%s), want %v", c.name, r.State, r.Rule, c.want)
		}
	}
}

// TestCopilotWaitingForBackgroundAgents: copilot 1.0.98, captured in
// nerdr's own terminal, waiting for a subagent it started in the
// background; the dot before the line changes.
func TestCopilotWaitingForBackgroundAgents(t *testing.T) {
	m := For("copilot")
	for _, dot := range []string{"●", "◎"} {
		screen := " ● started\n" +
			" /tmp/cp                                Session: 0.39 AIC used\n" +
			"╻▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄\n┃\n╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n" +
			" " + dot + " Waiting for background agents · 207 B esc stop agents                    Auto → gpt-6-luna\n"
		if r := m.Classify(Input{Screen: screen}); r.State != Working || !r.Visible {
			t.Errorf("%s: got %v (%s, visible %v), want working", dot, r.State, r.Rule, r.Visible)
		}
	}
}

// TestCopilotWaitingForBackgroundShells: copilot 1.0.98, captured in
// nerdr's own terminal, with a dev server left running in an async shell.
// Its turn is over: waiting on the shell is not work. The same footer
// during a turn is.
func TestCopilotWaitingForBackgroundShells(t *testing.T) {
	m := For("copilot")
	screen := func(footer string) string {
		return " ● Storybook is running at http://localhost:6006/.\n" +
			" /tmp/cp                                Session: 0.13 AIC used\n" +
			"╻▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄\n┃\n╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n" +
			" " + footer + "                    Auto → gpt-6-luna\n"
	}
	if r := m.Classify(Input{Screen: screen("● Waiting for background shells · 609 B esc esc interrupt")}); r.State != Idle {
		t.Errorf("waiting for shells: got %v (%s), want idle", r.State, r.Rule)
	}
	if r := m.Classify(Input{Screen: screen("◉ Working · 147 B esc esc interrupt")}); r.State != Working {
		t.Errorf("working: got %v (%s), want working", r.State, r.Rule)
	}
}

// TestCopilotCtrlCInterrupt: copilot 1.0.107 and newer end a turn's footer
// with "ctrl+c interrupt". The footers are those reported for 1.0.107 to
// 1.0.114 in herdrdev/herdr#5799, not captured here.
func TestCopilotCtrlCInterrupt(t *testing.T) {
	m := For("copilot")
	screen := func(body, footer string) string {
		return body +
			" /tmp/cp                                Session: 0.13 AIC used\n" +
			"╻▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄\n┃\n╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n" +
			" " + footer + "                    Auto → gpt-6-luna\n"
	}
	for _, c := range []struct {
		name, body, footer string
		want               State
	}{
		{"working", " ● started\n", "◉ Working ctrl+c interrupt", Working},
		{"running a tool", " ● started\n", "◎ Running bash · 1m 07s · 2.6 KiB ctrl+c interrupt", Working},
		{"waiting for shells", " ● started\n", "● Waiting for background shells · 609 B ctrl+c interrupt", Idle},
		{"conversation quotes the hint", " ● The footer says ctrl+c interrupt while it works.\n ● It is\n ● gone when\n ● the turn is over.\n", "", Idle},
	} {
		if r := m.Classify(Input{Screen: screen(c.body, c.footer)}); r.State != c.want {
			t.Errorf("%s: got %v (%s), want %v", c.name, r.State, r.Rule, c.want)
		}
	}
}

// TestCopilotEnterSelectIsBlocked: copilot 1.0.109's permission prompt, as
// reported in herdrdev/herdr#5799.
func TestCopilotEnterSelectIsBlocked(t *testing.T) {
	m := For("copilot")
	screen := " Do you want to run this command?\n ❯ 1. Yes\n   2. No (Esc)\n ↑/↓ navigate · ctrl+e explain · enter select · esc cancel\n"
	if r := m.Classify(Input{Screen: screen}); r.State != Blocked {
		t.Errorf("got %v (%s), want blocked", r.State, r.Rule)
	}
}

func TestPromptMarkerRegions(t *testing.T) {
	for _, c := range []struct{ screen, spec, want string }{
		{"before\n› input\nafter", "after_last_prompt_marker", "after"},
		{"before\n› input\nafter", "before_current_prompt_marker", "before"},
		{"before\n› input\nafter", "whole_recent_without_current_prompt_marker", ""},
		{"no marker", "whole_recent_without_current_prompt_marker", "no marker"},
		{"• old\n■ latest\n› input", "current_prompt_block_marker", "■ latest"},
		{"• old\n■ latest\n› input", "after_current_prompt_block_marker", "■ latest\n› input"},
		// A response after the prompt makes it an old one, not the current.
		{"› old\n• new", "current_prompt_block_marker", ""},
		{"› old\n• new", "before_current_prompt_marker", "› old\n• new"},
	} {
		if got := region(Input{Screen: c.screen}, c.spec); got != c.want {
			t.Errorf("%s of %q: %q, want %q", c.spec, c.screen, got, c.want)
		}
	}
}

func TestManifestForNewerEngineIsRefused(t *testing.T) {
	if _, err := Parse([]byte("id = \"x\"\nmin_engine_version = 99\n")); err == nil {
		t.Fatal("a manifest for a newer engine was taken")
	}
}

// TestOlderHerdrCacheLosesToBundled covers herdr's cached manifest being
// left behind by the bundled one: herdr refreshes it only while it runs.
func TestOlderHerdrCacheLosesToBundled(t *testing.T) {
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	dir := filepath.Join(state, "herdr", "agent-detection", "remote")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(version string) {
		data := "id = \"codex\"\nversion = \"" + version + "\"\nmin_engine_version = 3\n"
		if err := os.WriteFile(filepath.Join(dir, "codex.toml"), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("2000.01.01.1")
	if m := load("codex"); m.Source != "bundled" {
		t.Errorf("an older cache was used: %s %s", m.Source, m.Version)
	}
	write("9999.01.01.1")
	if m := load("codex"); m.Source == "bundled" {
		t.Error("a newer cache was passed over")
	}
}

func TestOlderVersion(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"2026.09.23.1", "2026.10.01.1", true},
		{"2026.10.01.1", "2026.10.01.1", false},
		{"2026.10.01.2", "2026.10.01.1", false},
		{"2026.9.30.1", "2026.10.01.1", true},
		{"", "2026.10.01.1", true},
	} {
		if got := olderVersion(c.a, c.b); got != c.want {
			t.Errorf("olderVersion(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestKnowsIdle(t *testing.T) {
	for id, want := range map[string]bool{"claude": true, "codex": true, "opencode": false, "copilot": false} {
		if got := For(id).KnowsIdle(); got != want {
			t.Errorf("%s: %v, want %v", id, got, want)
		}
	}
}

func TestGoRegexTakesHerdrsRustSyntax(t *testing.T) {
	for in, want := range map[string]string{
		`^\s*[\u2800-\u28FF]+\s+\p{Alphabetic}+\w*ing\b`: `^\s*[\x{2800}-\x{28FF}]+\s+\p{L}+\w*ing\b`,
		`\u{2800}`:     `\x{2800}`,
		`a\\u2800`:     `a\\u2800`,
		`(?i)thinking`: `(?i)thinking`,
	} {
		if got := goRegex(in); got != want {
			t.Errorf("goRegex(%q) = %q, want %q", in, got, want)
		}
	}
	r := For("cursor").Classify(Input{Screen: "  ⠋ Generating\n"})
	if r.State != Working {
		t.Errorf("cursor's spinner: %+v", r)
	}
}

// TestCopilotBackgroundProcesses: the footer of copilot 1.0.120 with its
// turn over and a shell in the background (from a photo of one), and the
// activity line of 1.0.98 waiting for its shells. Other agents, and
// sessions in the background, are not counted.
func TestCopilotBackgroundProcesses(t *testing.T) {
	body := " ● Task complete\n   └ Lyset er gult.\n ~/develop/worktrees/w [b]     Session: 2063.38 AIC used\n ▌\n"
	for _, c := range []struct {
		kind, footer string
		want         int
	}{
		{"copilot", " 1 background /tasks · ← open sidebar · Autopilot · Allow All · /… · ctrl+y view/edit plan", 1},
		{"copilot", " 12 background /tasks · Autopilot", 12},
		{"copilot", " ● Waiting for background shells · 609 B ctrl+c interrupt", 1},
		{"copilot", " 2 background /sessions · Autopilot", 0},
		// Wrapped in a narrow pane.
		{"copilot", " 1 background /tasks ·\n Autopilot", 1},
		{"copilot", " ● Waiting for background shells · 609 B\n ctrl+c interrupt", 1},
		{"copilot", " 1 background /tasks · ← open\n sidebar · Autopilot · Allow\n All · /… · ctrl+y\n view/edit plan", 1},
		{"copilot", " 3 background\n /tasks · Autopilot", 3},
		{"copilot", " ← open sidebar · Autopilot", 0},
		{"claude", " 1 background /tasks", 0},
	} {
		if got := BackgroundProcesses(c.kind, Input{Screen: body + c.footer}); got != c.want {
			t.Errorf("%s %q: %d, want %d", c.kind, c.footer, got, c.want)
		}
	}
	// An answer, or the prompt typed in, quoting the footer right above
	// it, is not it; nor is the count anywhere but at its head.
	for _, screen := range []string{
		" ● You will see 1 background /tasks here\n ← open sidebar · Autopilot",
		" ▌ 1 background /tasks\n ← open sidebar · Autopilot",
		" ● started\n Autopilot · 1 background /tasks",
	} {
		if got := BackgroundProcesses("copilot", Input{Screen: screen}); got != 0 {
			t.Errorf("%q: %d", screen, got)
		}
	}
}

// TestUnverbose: a pattern in Rust's verbose mode, as herdr's copilot
// manifest of 2026.12.05.2 has them, written for Go, which has none.
func TestUnverbose(t *testing.T) {
	for in, want := range map[string]string{
		"(?imx)a b # c d\n [ x]\\ y\n": `(?im)ab[x]\x20y`,
		// A # in a class starts a comment too; the class goes on below.
		"(?x)[a # b]\n c]": `[ac]`,
		"(?x)[^] \\#]":     `[^]\#]`,
		"(?x) a \\# b":     `a\#b`,
		"(?i) a b":         "(?i) a b",
		"a b":              "a b",
	} {
		if got := unverbose(in); got != want {
			t.Errorf("unverbose(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestCopilotFootersFromHerdr covers the rules taken from herdr's copilot
// manifest of 2026.12.05.2: hints wrapped in a narrow pane, over a box's
// sides, and a mode before the line. The screens are made up from the
// rules, not captured.
func TestCopilotFootersFromHerdr(t *testing.T) {
	m := For("copilot")
	for _, c := range []struct {
		name, screen string
		want         State
	}{
		{"enter wrapped", " ❯ 1. Yes\n ↑/↓ navigate · enter\n select · esc cancel\n", Blocked},
		{"select wrapped mid-word", " ❯ 1. Yes\n ↑/↓ navigate · enter sel\nect · esc cancel\n", Blocked},
		{"wrapped after to", " ❯ 1. Yes\n ↑/↓ navigate · enter to\n select · esc cancel\n", Blocked},
		{"wrapped after to, bordered", "│ ↑/↓ navigate · enter to │\n│ select · esc to   │\n│ cancel            │\n", Blocked},
		{"esc first", " ❯ 1. Yes\n esc to cancel · enter to confirm\n", Blocked},
		{"bordered rows", "│ ❯ 1. Yes                        │\n│ ↑/↓ to navigate · enter to select │\n│ esc to cancel                    │\n", Blocked},
		{"interrupt wrapped", " ● started\n ◉ Working\n ctrl+c interrupt\n", Working},
		{"interrupt wrapped after the bytes", " ● started\n ◎ Running bash · 1m 07s\n · 2.6 KiB ctrl+c interrupt\n", Working},
		{"agents after a mode", " ● started\n autopilot · ◎ Waiting for background agents · 207 B\n", Working},
		{"shells after a mode", " ● started\n autopilot · ● Waiting for background shells · 609 B ctrl+c interrupt\n", Idle},
	} {
		if r := m.Classify(Input{Screen: c.screen}); r.State != c.want {
			t.Errorf("%s: got %v (%s), want %v", c.name, r.State, r.Rule, c.want)
		}
	}
	// An answer quoting the whole footer, above the prompt, asks nothing.
	idle := "   ↑/↓ navigate · enter select · esc cancel\n\n" +
		" ~/w [b]                                Session: 0.13 AIC used\n" +
		"╻▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄\n┃\n╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n" +
		" ← open sidebar · Autopilot\n"
	if r := m.Classify(Input{Screen: idle}); r.State == Blocked {
		t.Errorf("the footer quoted above the prompt: blocked (%s)", r.Rule)
	}
	// Both hints apart in an answer ask nothing (the one to cancel reads
	// as work, by a rule of its own).
	if r := m.Classify(Input{Screen: " ● Press enter to select a file.\n ● Later, esc to cancel it.\n"}); r.State == Blocked {
		t.Errorf("hints apart in an answer: blocked (%s)", r.Rule)
	}
	if got := BackgroundProcesses("copilot", Input{Screen: " ● started\n autopilot · ● Waiting for background shells · 609 B"}); got != 1 {
		t.Errorf("shells after a mode: %d processes", got)
	}
}
