package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/nerdr-dev/nerdr/internal/proc"
)

// Cursor became Grok Build on 30 November 2026, and its CLI went into
// grok's: `cursor-agent update --channel grok` switches the Cursor CLI
// over, and the unified build's installer takes the name cursor-agent
// where it is free. Started as cursor-agent, that build is not the CLI
// nerdr knows as cursor: its chats, create-chat and models are grok's, so
// a tab is better started with grok, which nerdr follows in full.

// CursorGrokNote is what a tab of cursor's says when cursor-agent is Grok
// Build now.
const CursorGrokNote = "Cursor is Grok Build now, and cursor-agent runs it: switch the tab to grok, which nerdr follows in full"

// CursorIsGrok reports whether cursor, as the config runs it in dir, is
// Grok Build's unified CLI, or the Cursor CLI switched over to it. It may
// run the command's --version, once per command, environment and folder:
// not for the screen's goroutine.
func CursorIsGrok(specs map[Kind]Spec, dir string) bool {
	s := specFor(specs, Cursor)
	if len(s.Command) == 0 {
		return false
	}
	// The record of a switch is the Cursor CLI's in this machine's
	// profile: only cursor-agent run as it is uses that. A wrapper, such
	// as a sandbox with a home of its own, is asked its version instead.
	if filepath.Base(s.Command[0]) == "cursor-agent" && cursorSwitched(cursorConfigDir(s.Env, dir)) {
		return true
	}
	if path, err := exec.LookPath(s.Command[0]); err == nil {
		if real, err := filepath.EvalSymlinks(path); err == nil && isAgentHost(real) {
			return true
		}
	}
	// The unified build says so in its version: "grok 2.0.7 (…) [unified]".
	return versionUnified(s, dir)
}

var (
	versionMu   sync.Mutex
	versionSeen = map[string]bool{} // by folder, command and environment; see versionUnified
)

// versionUnified reports whether s's command, run in dir with the
// environment the agent gets, says it is the unified build, asked once per
// command, environment and folder: a wrapper can pick the CLI by a
// variable of the config, or by the project.
func versionUnified(s Spec, dir string) bool {
	env := envList(Cursor, s)
	key := strings.Join(append(append([]string{dir}, s.Command...), env...), "\x00")
	versionMu.Lock()
	has, ok := versionSeen[key]
	versionMu.Unlock()
	if ok {
		return has
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	cmd := proc.Detach(exec.CommandContext(ctx, s.Command[0], append(append([]string{}, s.Command[1:]...), "--version")...))
	cmd.Env = append(os.Environ(), env...)
	cmd.Dir = dir
	out, err := proc.Output(cmd)
	cancel()
	has = strings.Contains(string(out), "[unified]")
	if err != nil && !has {
		return false // asked again next time: it may only have been slow
	}
	versionMu.Lock()
	versionSeen[key] = has
	versionMu.Unlock()
	return has
}

// isAgentHost reports whether path is the unified build's binary, which
// its installer keeps as agent-host-<version>-<platform> behind a link
// named agent-host. Another name, such as a wrapper's, is left to its
// version to tell.
func isAgentHost(path string) bool {
	return agentHostName.MatchString(filepath.Base(path))
}

var agentHostName = regexp.MustCompile(`^agent-host(-[0-9][0-9A-Za-z.+]*-(linux|macos)-(x86_64|aarch64))?$`)

// cursorConfigDir is the Cursor CLI's folder of settings, where it keeps
// its record of a switch to Grok Build: CURSOR_CONFIG_DIR, else
// $XDG_CONFIG_HOME/cursor, else $HOME/.cursor, each as the config's env
// for it sets it, else as nerdr's own environment does. A relative one is
// from dir, where cursor-agent starts.
func cursorConfigDir(env map[string]string, dir string) string {
	get := func(name string) string {
		v, ok := env[name]
		if !ok {
			v = os.Getenv(name)
		}
		if v != "" && !filepath.IsAbs(v) {
			v = filepath.Join(dir, v)
		}
		return v
	}
	if dir := get("CURSOR_CONFIG_DIR"); dir != "" {
		return dir
	}
	if xdg := get("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "cursor")
	}
	if home := get("HOME"); home != "" {
		return filepath.Join(home, ".cursor")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".cursor")
}

// cursorSwitched reports whether the Cursor CLI's grok-switch.json in dir
// records a switch to Grok Build: read as Grok's installer reads it, an
// object whose schema is the number 1, written 1, and whose state is
// "pending" or "active".
func cursorSwitched(dir string) bool {
	if dir == "" {
		return false
	}
	data, err := os.ReadFile(filepath.Join(dir, "grok-switch.json"))
	if err != nil {
		return false
	}
	var rec map[string]json.RawMessage
	if json.Unmarshal(data, &rec) != nil {
		return false
	}
	if !bytes.Equal(bytes.TrimSpace(rec["schema"]), []byte("1")) {
		return false
	}
	var state string
	if json.Unmarshal(rec["state"], &state) != nil {
		return false
	}
	return state == "pending" || state == "active"
}
