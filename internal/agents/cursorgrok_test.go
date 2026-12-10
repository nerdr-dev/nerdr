package agents

import (
	"os"
	"path/filepath"
	"testing"
)

// fakeCursor is a cursor-agent in its own folder that prints version for
// --version and makes chat "chat-1" for create-chat.
func fakeCursor(t *testing.T, name, version string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	writeFile(t, path, "#!/bin/sh\ncase \"$1\" in\n--version) echo '"+version+"' ;;\ncreate-chat) echo chat-1 ;;\nesac\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// noCursorSwitch keeps the user's own Cursor settings out of a test.
func noCursorSwitch(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("CURSOR_CONFIG_DIR", dir)
	return dir
}

// The Cursor CLI nerdr knows starts as itself; one that is Grok Build's
// unified CLI, by its version or by the binary it is, starts with a note
// to switch the tab to grok.
func TestCursorThatIsGrokBuildSaysSo(t *testing.T) {
	noCursorSwitch(t)
	cursor := fakeCursor(t, "cursor-agent", "2026.11.19-f005e9d")
	unified := fakeCursor(t, "cursor-agent", "grok 2.0.13 (abc123) [unified]")
	host := fakeCursor(t, "agent-host-2.0.13-linux-x86_64", "grok 2.0.13")
	link := filepath.Join(t.TempDir(), "cursor-agent")
	if err := os.Symlink(host, link); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		command string
		grok    bool
	}{{cursor, false}, {unified, true}, {link, true}} {
		specs := map[Kind]Spec{Cursor: {Command: []string{c.command}}}
		l := NewSessionIn(specs, Cursor, t.TempDir())
		if got := l.Note == CursorGrokNote; got != c.grok {
			t.Errorf("%s: note %q, want Grok Build's: %v", c.command, l.Note, c.grok)
		}
		if l.SessionID != "chat-1" {
			t.Errorf("%s: session %q, want the chat it made", c.command, l.SessionID)
		}
	}
}

// A Cursor CLI switched over to Grok Build, as its grok-switch.json
// records, says so too: only a record of schema 1 whose state is pending
// or active is a switch.
func TestCursorSwitchedToGrokBuild(t *testing.T) {
	cursor := fakeCursor(t, "cursor-agent", "2026.11.19-f005e9d")
	specs := map[Kind]Spec{Cursor: {Command: []string{cursor}}}
	for rec, switched := range map[string]bool{
		`{"schema":1,"state":"active"}`:   true,
		`{"schema":1,"state":"pending"}`:  true,
		`{"schema":1,"state":"reverted"}`: false,
		`{"schema":1.0,"state":"active"}`: false,
		`{"schema":"1","state":"active"}`: false,
		`{"schema":2,"state":"active"}`:   false,
		`not json`:                        false,
	} {
		dir := noCursorSwitch(t)
		writeFile(t, filepath.Join(dir, "grok-switch.json"), rec)
		if got := CursorIsGrok(specs, t.TempDir()); got != switched {
			t.Errorf("%s: switched %v, want %v", rec, got, switched)
		}
	}
}

// The switch record is looked for where cursor, as the config runs it,
// keeps its settings: its env's CURSOR_CONFIG_DIR before nerdr's own.
func TestCursorSwitchInTheConfiguredProfile(t *testing.T) {
	cursor := fakeCursor(t, "cursor-agent", "2026.11.19-f005e9d")
	own := noCursorSwitch(t)
	writeFile(t, filepath.Join(own, "grok-switch.json"), `{"schema":1,"state":"active"}`)
	profile := t.TempDir()
	specs := map[Kind]Spec{Cursor: {Command: []string{cursor}, Env: map[string]string{"CURSOR_CONFIG_DIR": profile}}}
	if CursorIsGrok(specs, t.TempDir()) {
		t.Error("switched by the record of a profile cursor does not use")
	}
	writeFile(t, filepath.Join(profile, "grok-switch.json"), `{"schema":1,"state":"active"}`)
	writeFile(t, filepath.Join(own, "grok-switch.json"), `{"schema":1,"state":"reverted"}`)
	if !CursorIsGrok(specs, t.TempDir()) {
		t.Error("not switched by the record of the profile cursor uses")
	}
}

// Only the unified build's own names are taken for it by name; a wrapper
// whose name begins the same is told by its version.
func TestAgentHostNames(t *testing.T) {
	for name, want := range map[string]bool{
		"agent-host":                         true,
		"agent-host-2.0.13-linux-x86_64":     true,
		"agent-host-0.1.7567-macos-aarch64":  true,
		"agent-host-wrapper":                 false,
		"agent-host-2.0.13-linux-x86_64.bak": false,
		"cursor-agent":                       false,
	} {
		if got := isAgentHost("/x/" + name); got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}

// With no folder of its own set, cursor keeps its settings in the HOME
// the config gives it, if it gives one.
func TestCursorSwitchInTheConfiguredHome(t *testing.T) {
	cursor := fakeCursor(t, "cursor-agent", "2026.11.19-f005e9d")
	t.Setenv("CURSOR_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	own, other := t.TempDir(), t.TempDir()
	t.Setenv("HOME", own)
	writeFile(t, filepath.Join(own, ".cursor", "grok-switch.json"), `{"schema":1,"state":"active"}`)
	specs := map[Kind]Spec{Cursor: {Command: []string{cursor}, Env: map[string]string{"HOME": other}}}
	if CursorIsGrok(specs, t.TempDir()) {
		t.Error("switched by the record in a home cursor does not use")
	}
	writeFile(t, filepath.Join(other, ".cursor", "grok-switch.json"), `{"schema":1,"state":"active"}`)
	if !CursorIsGrok(specs, t.TempDir()) {
		t.Error("not switched by the record in the home cursor uses")
	}
}

// A wrapper that picks the CLI by a variable of the config is asked its
// version with that variable, and once for each value.
func TestCursorVersionAskedWithTheAgentsEnvironment(t *testing.T) {
	noCursorSwitch(t)
	path := filepath.Join(t.TempDir(), "pick-cursor")
	writeFile(t, path, "#!/bin/sh\nif [ \"$PICK\" = grok ]; then echo 'grok 2.0.13 [unified]'; else echo 2026.11.19; fi\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, pick := range []string{"cursor", "grok", "cursor"} {
		specs := map[Kind]Spec{Cursor: {Command: []string{path}, Env: map[string]string{"PICK": pick}}}
		if got := CursorIsGrok(specs, t.TempDir()); got != (pick == "grok") {
			t.Errorf("PICK=%s: grok %v", pick, got)
		}
	}
}

// A wrapper is not taken for switched by the record of this machine's
// Cursor CLI: it may run a Cursor CLI of its own, as a sandbox does.
func TestCursorWrapperNotSwitchedByTheHostsRecord(t *testing.T) {
	dir := noCursorSwitch(t)
	writeFile(t, filepath.Join(dir, "grok-switch.json"), `{"schema":1,"state":"active"}`)
	wrapper := fakeCursor(t, "my-sandbox", "2026.11.19-f005e9d")
	specs := map[Kind]Spec{Cursor: {Command: []string{wrapper, "--", "cursor-agent"}}}
	if CursorIsGrok(specs, t.TempDir()) {
		t.Error("a wrapper running the Cursor CLI taken for switched")
	}
}

// The version is asked in the tab's folder, and once for each folder.
func TestCursorVersionAskedInTheTabsFolder(t *testing.T) {
	noCursorSwitch(t)
	path := filepath.Join(t.TempDir(), "pick-cursor")
	writeFile(t, path, "#!/bin/sh\nif [ -e grok ]; then echo 'grok 2.0.13 [unified]'; else echo 2026.11.19; fi\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	cursorDir, grokDir := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(grokDir, "grok"), "")
	specs := map[Kind]Spec{Cursor: {Command: []string{path}}}
	for _, c := range []struct {
		dir  string
		grok bool
	}{{cursorDir, false}, {grokDir, true}, {cursorDir, false}} {
		if got := CursorIsGrok(specs, c.dir); got != c.grok {
			t.Errorf("%s: grok %v, want %v", c.dir, got, c.grok)
		}
	}
}

// A version that could not be asked, as of a sandbox too slow to start,
// is asked again the next time.
func TestCursorVersionAskedAgainAfterAFailure(t *testing.T) {
	noCursorSwitch(t)
	tries := filepath.Join(t.TempDir(), "tried")
	path := filepath.Join(t.TempDir(), "slow-sandbox")
	writeFile(t, path, "#!/bin/sh\nif [ -e '"+tries+"' ]; then echo 'grok 2.0.13 [unified]'; else touch '"+tries+"'; exit 1; fi\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	specs := map[Kind]Spec{Cursor: {Command: []string{path}}}
	dir := t.TempDir()
	if CursorIsGrok(specs, dir) {
		t.Fatal("grok by a version that failed")
	}
	if !CursorIsGrok(specs, dir) {
		t.Error("the version was not asked again after it failed")
	}
}

// A relative CURSOR_CONFIG_DIR is the profile in the tab's folder, where
// cursor-agent starts.
func TestCursorRelativeProfileIsTheTabs(t *testing.T) {
	cursor := fakeCursor(t, "cursor-agent", "2026.11.19-f005e9d")
	noCursorSwitch(t)
	specs := map[Kind]Spec{Cursor: {Command: []string{cursor}, Env: map[string]string{"CURSOR_CONFIG_DIR": ".cursor-profile"}}}
	switched, plain := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(switched, ".cursor-profile", "grok-switch.json"), `{"schema":1,"state":"active"}`)
	writeFile(t, filepath.Join(plain, ".cursor-profile", "grok-switch.json"), `{"schema":1,"state":"reverted"}`)
	if !CursorIsGrok(specs, switched) {
		t.Error("not switched by the profile in its folder")
	}
	if CursorIsGrok(specs, plain) {
		t.Error("switched by another folder's profile")
	}
}
