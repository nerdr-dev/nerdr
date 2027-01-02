// Package agents knows the coding-agent CLIs nerdr can run in a tab:
// which are installed, how to start one, and how to pick its conversation
// up again after the machine has been restarted.
package agents

import (
	"bufio"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/nerdr-dev/nerdr/internal/proc"
)

// Kind names an agent CLI. It doubles as the herdr detection manifest id
// and the agent name herdr's integrations report.
type Kind string

const (
	Claude      Kind = "claude"
	OpenCode    Kind = "opencode"
	Copilot     Kind = "copilot"
	Codex       Kind = "codex"
	Cursor      Kind = "cursor"
	Gemini      Kind = "gemini"
	Antigravity Kind = "agy"
	Grok        Kind = "grok"
)

// All is every kind nerdr knows, in the order the picker offers them. Any
// other agent can be added in the config as a kind of its own; see Spec.
var All = []Kind{Claude, OpenCode, Copilot, Codex, Cursor, Gemini, Antigravity, Grok}

// Spec is how one kind is launched. Command is the program and any fixed
// leading arguments (a wrapper such as `my-sandbox -- copilot`); Args are appended
// to every launch, new or resumed; an agent's model flag goes there too.
// Env is set in the agent's environment. ConfigModel is opencode's model,
// which it takes only through its config (see configModelEnv). Sandboxed
// says the command runs the agent in a sandbox, so nerdr does nothing
// outside it for the agent: see app's confined. CheckCommand, when set,
// is what nerdr's check of that sandbox runs through, with nerdr's own
// command line added, in place of what Command has before the agent's
// program: for a wrapper that picks the agent some other way.
//
// A kind nerdr does not know (`[agents.amp]` in the config) is run from its
// Command as well, with ResumeArgs added when its tab is resumed, and its
// screen read with herdr's rules for Detect, or for its own name.
type Spec struct {
	Command     []string          `toml:"command"`
	Args        []string          `toml:"args"`
	ResumeArgs  []string          `toml:"resume_args"`
	Detect      string            `toml:"detect"`
	Env         map[string]string `toml:"env"`
	ConfigModel string            `toml:"config_model"`
	// ConfigEffort is the reasoning effort opencode runs ConfigModel with;
	// see WithEffort. Not a setting of the file's.
	ConfigEffort string `toml:"-"`
	Sandboxed    bool   `toml:"sandboxed"`
	// CheckCommand is set for a wrapper that does not take the agent's
	// program as a word of its own; see core's CheckSandbox.
	CheckCommand []string `toml:"check_command"`
	// SandboxCheck is how often the sandbox is checked: CheckOnce, or
	// before every launch, as anything else is taken to mean.
	SandboxCheck string `toml:"sandbox_check"`
	// Wrapped is whether config's Load put one of its [wrappers] in place
	// of Command's first word: then the first WrapperWords words of
	// Command are the wrapper's, its shell, -c, script and name, and none
	// of them is a program of the agent's. Not a setting of the file's.
	Wrapped bool `toml:"-"`
}

// WrapperWords is how many words of a Spec's Command a wrapper from the
// config puts in place of its name.
const WrapperWords = 4

// Unwrapped is s's Command split into the words a wrapper from the
// config put there, nil when it has none, and the rest: what to look for
// the agent's program in. The script and the name it has as $0 are no
// program the command runs.
func (s Spec) Unwrapped() (prefix, rest []string) {
	if s.Wrapped && len(s.Command) >= WrapperWords {
		return s.Command[:WrapperWords:WrapperWords], s.Command[WrapperWords:]
	}
	return nil, s.Command
}

// SandboxCheck values. CheckAlways is the default: any other value than
// CheckOnce is taken as it.
const (
	CheckAlways = "always"
	// CheckOnce checks the sandbox until a check passes, and not again
	// for as long as the core runs, unless what the check depends on
	// changes; see core's CheckSandbox.
	CheckOnce = "once"
)

// openCodeConfigEnv is the variable opencode reads inline config from.
const openCodeConfigEnv = "OPENCODE_CONFIG_CONTENT"

// configModelEnv puts opencode's ConfigModel in its environment. opencode
// 2 dropped --model and takes the model from its config, which
// OPENCODE_CONFIG_CONTENT overrides as inline JSON; only its own server
// reads that, which startArgs sees to (--standalone). The model is merged
// over the value already set, in s.Env or inherited. The effort is a
// variant of the model's, which opencode takes from the agent it runs, for
// the agent's own model only: so its two of its own are given both.
func configModelEnv(k Kind, s Spec) []string {
	if k != OpenCode || s.ConfigModel == "" {
		return nil
	}
	base := s.Env[openCodeConfigEnv]
	if base == "" {
		base = os.Getenv(openCodeConfigEnv)
	}
	var m map[string]any
	if base != "" {
		_ = json.Unmarshal([]byte(base), &m)
	}
	if m == nil {
		m = map[string]any{}
	}
	m["model"] = s.ConfigModel
	if s.ConfigEffort != "" {
		all, _ := m["agent"].(map[string]any)
		if all == nil {
			all = map[string]any{}
		}
		for _, name := range []string{"build", "plan"} {
			a, _ := all[name].(map[string]any)
			if a == nil {
				a = map[string]any{}
			}
			a["model"], a["variant"] = s.ConfigModel, s.ConfigEffort
			all[name] = a
		}
		m["agent"] = all
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	return []string{openCodeConfigEnv + "=" + string(b)}
}

// startArgs is the command line every launch of k begins with: the
// command and Args.
func startArgs(s Spec, k Kind) []string {
	argv := append(append([]string{}, s.Command...), s.Args...)
	if k == OpenCode && (askStandalone.of(s) || s.ConfigModel != "" && !askModel.of(s)) {
		// opencode runs its own server instead of the shared background
		// service: only its own reads the model in the environment, and
		// only its own runs nerdr's plugin with the tab's environment
		// (see hooks.OpenCodePlugin); the service has none of it. An
		// opencode 1, which still has --model, always runs its own, and
		// does not start with a flag it does not know.
		argv = append(argv, "--standalone")
	}
	return argv
}

// envList is k's environment as NAME=value, sorted: s's Env, and for
// opencode the variable that carries its ConfigModel.
func envList(k Kind, s Spec) []string {
	var out []string
	for name, v := range s.Env {
		if name == openCodeConfigEnv && k == OpenCode && s.ConfigModel != "" {
			continue // merged into the model's entry below
		}
		out = append(out, name+"="+v)
	}
	out = append(out, configModelEnv(k, s)...)
	sort.Strings(out)
	return out
}

// DefaultSpec is what a kind runs when the config says nothing about it;
// nothing for a kind nerdr does not know.
func DefaultSpec(k Kind) Spec {
	switch k {
	case Cursor:
		// Its installer puts it on the PATH as both `agent` and
		// `cursor-agent`; the first is too generic a name to look for.
		return Spec{Command: []string{"cursor-agent"}}
	}
	if !Known(k) {
		return Spec{}
	}
	return Spec{Command: []string{string(k)}}
}

// Command is how k is run, and the variables it is run with, from the
// config: for running it for something else than a tab, such as asking
// it about its settings.
func Command(specs map[Kind]Spec, k Kind) (argv, env []string) {
	s := specFor(specs, k)
	return s.Command, envList(k, s)
}

// HasFlag reports whether k, as the config runs it, knows flag: one an
// older version does not know would stop it starting.
func HasFlag(specs map[Kind]Spec, k Kind, flag string) bool {
	return helpHas(specFor(specs, k), []string{"--help"}, flag)
}

// Known is whether k is one of the kinds nerdr has support of its own for.
func Known(k Kind) bool {
	return slices.Contains(All, k)
}

// Available reports which kinds have their command on PATH: the ones in
// All, in that order, then those only the config names, by name.
func Available(specs map[Kind]Spec) []Kind {
	return AvailableIn(specs, os.Getenv("PATH"))
}

// AvailableIn is Available with path for PATH: a client's, whose agents
// core starts.
func AvailableIn(specs map[Kind]Spec, path string) []Kind {
	kinds := append([]Kind{}, All...)
	var custom []Kind
	for k := range specs {
		if !Known(k) {
			custom = append(custom, k)
		}
	}
	slices.Sort(custom)
	var out []Kind
	for _, k := range append(kinds, custom...) {
		s := specFor(specs, k)
		if len(s.Command) == 0 {
			continue
		}
		if onPath(s.Command[0], path) {
			out = append(out, k)
		}
	}
	return out
}

// DetectID is the herdr manifest k's screen is read with, and the agent
// name its herdr integration reports: the config's Detect, or k itself.
func DetectID(specs map[Kind]Spec, k Kind) string {
	if s, ok := specs[k]; ok && s.Detect != "" {
		return s.Detect
	}
	return string(k)
}

// specFor is how k is started: its section in the config, with the
// default command where the section only adds arguments or variables.
func specFor(specs map[Kind]Spec, k Kind) Spec {
	s, ok := specs[k]
	if !ok {
		return DefaultSpec(k)
	}
	if len(s.Command) == 0 {
		s.Command = DefaultSpec(k).Command
	}
	return s
}

// Launch is a resolved command line for one tab.
type Launch struct {
	Argv []string
	// SessionID is what the tab should remember so the conversation can be
	// resumed later; empty when the agent assigns its own and it is looked
	// up at resume time instead.
	SessionID string
	// Env is added to the agent's environment, as NAME=value.
	Env []string
	// New is set when Resume was asked for but starts a fresh
	// conversation instead (see Resume).
	New bool
	// Unsure is set when SessionID is one nerdr gave an agent that may not
	// have taken it: looked for once the agent has said something (see
	// HasSession).
	Unsure bool
	// Note is something to tell the user as the agent starts, such as
	// CursorGrokNote.
	Note string
	// Task is set when Argv ends in the agent's first task, put there by
	// the caller rather than taken from the tab's messages: it starts
	// with something to do.
	Task bool
}

// StartPrompt is the arguments that start k with prompt as its first
// message, or nil when k is to be typed it like any other. nerdr types a
// message in once the agent's screen looks idle, but copilot's has no
// screen herdr's rules know as idle: any still screen is taken for one,
// and the message was typed into it while copilot was starting, or asking
// whether to trust the folder, and was lost. Its -i runs the prompt once
// it is ready. Codex's screen looks idle while it is still starting, or
// updating itself, and a message typed in then was left unsent in its
// prompt; it takes the prompt as its last argument, after "--" so a task
// such as "review" is not taken for a command of its. opencode's rules
// have no idle screen either, and the reviewer's request typed into it
// while it started was lost: the review never began. Its --prompt sends
// the prompt once it is up.
//
// A prompt longer than maxArg is typed in after all: Linux takes no single
// argument of 128 KB or more, and the agent would not start.
func StartPrompt(k Kind, prompt string) []string {
	if len(prompt) >= maxArg {
		return nil
	}
	switch k {
	case Copilot:
		return []string{"-i", prompt}
	case Codex, Grok:
		return []string{"--", prompt}
	case OpenCode:
		return []string{"--prompt", prompt}
	}
	return nil
}

// maxArg is the longest prompt StartPrompt puts on the command line.
const maxArg = 120 << 10

// NewSession is the command that starts a fresh conversation.
func NewSession(specs map[Kind]Spec, k Kind) Launch {
	l := newSession(specs, k)
	l.Env = envList(k, specFor(specs, k))
	return l
}

func newSession(specs map[Kind]Spec, k Kind) Launch {
	s := specFor(specs, k)
	argv := startArgs(s, k)
	switch k {
	case Claude:
		// Claude takes the id from us, so resuming never has to guess
		// which of the worktree's conversations was this tab's.
		id := newUUID()
		return Launch{Argv: append(argv, "--session-id", id), SessionID: id}
	case Gemini:
		// Gemini takes the id from us as well, so its log is found by it.
		id := newUUID()
		return Launch{Argv: append(argv, "--session-id", id), SessionID: id}
	case Grok:
		// Grok takes the id from us as well, so resuming need not guess.
		id := newUUID()
		return Launch{Argv: append(argv, "--session-id", id), SessionID: id}
	case Copilot:
		// Copilot takes the id from us too, where it knows --session-id.
		// Without it a reviewer's conversation, had in the tab's worktree,
		// was never known as one, and the tab carried it on as its own.
		if askSessionID.of(s) {
			id := newUUID()
			return Launch{Argv: append(argv, "--session-id", id), SessionID: id}
		}
	case Codex:
		return Launch{Argv: append(argv, codexNoDaemon(s)...)}
	case OpenCode:
		// opencode makes the session it is given when there is none by
		// that id, in the form of its own; whether it did is looked at
		// once something has been said in it.
		if askCreates.of(s) {
			id := openCodeID()
			return Launch{Argv: append(argv, "--session", id), SessionID: id, Unsure: true}
		}
	}
	return Launch{Argv: argv}
}

// helpQ is a question NewSession asks the help of an agent's command:
// whether that printed for args mentions flag.
type helpQ struct {
	args []string
	flag string
}

var (
	askStandalone = helpQ{[]string{"--help"}, "--standalone"}                      // opencode
	askModel      = helpQ{[]string{"--help"}, "--model"}                           // opencode 1
	askSessionID  = helpQ{[]string{"--help"}, "--session-id"}                      // copilot
	askCreates    = helpQ{[]string{"--help"}, "or to create if it does not exist"} // opencode
	askNoDaemon   = helpQ{[]string{"resume", "--help"}, "--no-daemon"}             // codex
)

func (q helpQ) of(s Spec) bool { return helpHas(s, q.args, q.flag) }

// newSessionAsks is what NewSession for k asks its command's help.
func newSessionAsks(s Spec, k Kind) []helpQ {
	switch k {
	case Copilot:
		return []helpQ{askSessionID}
	case Codex:
		return []helpQ{askNoDaemon}
	case OpenCode:
		if s.ConfigModel != "" {
			// As startArgs asks: of --model only without --standalone.
			if helpAsked(s, askStandalone.args, askStandalone.flag) && !askStandalone.of(s) {
				return []helpQ{askModel, askCreates}
			}
			return []helpQ{askStandalone, askCreates}
		}
		return []helpQ{askStandalone, askCreates}
	}
	return nil
}

// NewSessionKnown reports whether NewSession for k runs nothing: whether
// all it asks k's command has been asked already. The first asking can
// take seconds, so is not for where nothing must wait.
func NewSessionKnown(specs map[Kind]Spec, k Kind) bool {
	s := specFor(specs, k)
	for _, q := range newSessionAsks(s, k) {
		if !helpAsked(s, q.args, q.flag) {
			return false
		}
	}
	return true
}

// NewSessionIn is NewSession for a conversation in dir, with an id nerdr
// knows for each agent that can be given one: cursor-agent makes its chat
// first (create-chat), which runs it, so this is not for the screen's
// goroutine.
func NewSessionIn(specs map[Kind]Spec, k Kind, dir string) Launch {
	l := NewSession(specs, k)
	if k == Cursor {
		if CursorIsGrok(specs, dir) {
			l.Note = CursorGrokNote
		}
		if id := cursorCreateChat(specFor(specs, k), dir); id != "" {
			l.Argv = append(l.Argv, "--resume", id)
			l.SessionID = id
		}
	}
	return l
}

// cursorCreateChat makes a new, empty chat in dir and returns its id.
func cursorCreateChat(s Spec, dir string) string {
	if len(s.Command) == 0 {
		return ""
	}
	out, err := runFor(15*time.Second, dir, s.Command[0], append(s.Command[1:], "create-chat")...)
	if err != nil {
		return ""
	}
	return checked(strings.TrimSpace(string(out)))
}

// openCodeID is a new session id in opencode's form: ses_, the time
// counting down in 12 hex digits, and 14 random letters and digits.
func openCodeID() string {
	const letters = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	n := ^(uint64(time.Now().UnixMilli()) * 0x1000) & (1<<48 - 1)
	var b [14]byte
	_, _ = rand.Read(b[:])
	tail := make([]byte, len(b))
	for i, c := range b {
		tail[i] = letters[int(c)%len(letters)]
	}
	return fmt.Sprintf("ses_%012x%s", n, tail)
}

// codexNoDaemon is codex's --no-daemon, when the codex run has it.
//
// codex runs its sessions in one app-server shared by every codex of the
// user, started by the first; the commands its agent runs get that
// server's environment, not the tab's. So a codex in a tab ran its
// commands with the variables of whatever started the server — another
// tab's NERDR_TAB, or none, and "nerdr post-review" found no nerdr to send to.
// --no-daemon keeps the server in the tab's own codex. An older codex
// knows no such flag and would not start with it.
func codexNoDaemon(s Spec) []string {
	if !askNoDaemon.of(s) {
		return nil
	}
	return []string{"--no-daemon"}
}

// helpHas reports whether the help s's command prints for args mentions
// flag, asked once per command: a flag an older version does not know
// would stop it starting.
func helpHas(s Spec, args []string, flag string) bool {
	if len(s.Command) == 0 {
		return false
	}
	key := helpKey(s, args, flag)
	helpMu.Lock()
	has, ok := helpSeen[key]
	helpMu.Unlock()
	if ok {
		return has
	}
	// Run with the lock let go: one asked already is answered while
	// another command runs. Two asking at once both run it.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	cmd := proc.Detach(exec.CommandContext(ctx, s.Command[0], append(append([]string{}, s.Command[1:]...), args...)...))
	cmd.WaitDelay = time.Second // for what it started and left with its output
	// Both: opencode 1 and agy write their help on stderr.
	out, _ := proc.CombinedOutput(cmd)
	cancel()
	has = strings.Contains(string(out), flag)
	helpMu.Lock()
	helpSeen[key] = has
	helpMu.Unlock()
	return has
}

func helpKey(s Spec, args []string, flag string) string {
	return strings.Join(append(append(append([]string{}, s.Command...), args...), flag), "\x00")
}

// FlagKnown reports whether HasFlag for k and flag has been asked
// already, and so answers without running anything.
func FlagKnown(specs map[Kind]Spec, k Kind, flag string) bool {
	return helpAsked(specFor(specs, k), []string{"--help"}, flag)
}

// helpAsked reports whether helpHas for s, args and flag answers without
// running anything.
func helpAsked(s Spec, args []string, flag string) bool {
	if len(s.Command) == 0 {
		return true
	}
	helpMu.Lock()
	defer helpMu.Unlock()
	_, ok := helpSeen[helpKey(s, args, flag)]
	return ok
}

var (
	helpMu   sync.Mutex
	helpSeen = map[string]bool{} // by command, arguments and flag; see helpHas
)

// sessionIDOK is what a conversation id looks like: the uuids and
// prefixed ids (ses_…) the agents use.
var sessionIDOK = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,199}$`)

// ValidSessionID reports whether id can be put on an agent's command line
// as a conversation to resume. The tab's id comes from the agent's own
// integration, so the agent can name anything: "--dangerously-skip-
// permissions" after --resume would be read as that flag, and the tab
// would be restarted with the agent's permissions off.
func ValidSessionID(id string) bool { return sessionIDOK.MatchString(id) }

// checked is id, or "" when it is not a valid one: the ids found in the
// agents' own files are as much the agent's to write as those it reports.
func checked(id string) string {
	if !ValidSessionID(id) {
		return ""
	}
	return id
}

// Resume is the command that continues the tab's conversation in dir. When
// the conversation cannot be found it falls back to the agent's own
// "continue the latest here", and failing that the caller can start fresh
// with NewSession.
//
// The conversations in skip are not the tab's, though they were had in dir:
// those of the agents that reviewed its work. Looking for the latest passes
// them over, and when one of them may be all there is, the agent's own
// "continue the latest" is not risked: a fresh conversation is started.
func Resume(specs map[Kind]Spec, k Kind, sessionID, dir string, skip map[string]bool) Launch {
	l := resume(specs, k, sessionID, dir, skip)
	if l.SessionID == "" && len(skip) > 0 && k != Codex && slices.Contains(All, k) {
		// codex's --last is left to it: it reports no id to look for, so
		// a tab with codex would never carry on.
		l = NewSession(specs, k)
		l.New = true
		return l
	}
	l.Env = envList(k, specFor(specs, k))
	return l
}

func resume(specs map[Kind]Spec, k Kind, sessionID, dir string, skip map[string]bool) Launch {
	if !ValidSessionID(sessionID) {
		sessionID = ""
	}
	s := specFor(specs, k)
	argv := startArgs(s, k)
	switch k {
	case Claude:
		// A conversation claude never saved, as when the tab was closed
		// before anything was said, cannot be resumed: the one before it
		// in the worktree is carried on instead.
		if sessionID == "" || len(claudeLogs(Claude, sessionID)) == 0 {
			if id := checked(latestClaudeSession(dir, skip)); id != "" {
				sessionID = id
			}
		}
		if sessionID != "" {
			return Launch{Argv: append(argv, "--resume", sessionID), SessionID: sessionID}
		}
		return Launch{Argv: append(argv, "--continue")}
	case OpenCode:
		if sessionID == "" {
			sessionID = checked(latestOpenCodeSession(s, dir, skip))
		}
		if sessionID != "" {
			return Launch{Argv: append(argv, "--session", sessionID), SessionID: sessionID}
		}
		return Launch{Argv: append(argv, "--continue")}
	case Copilot:
		// Copilot keeps a session it was started on even when nothing was
		// said in it: the newest with something said is carried on instead.
		if sessionID == "" || !copilotSaid(sessionID) {
			if id := checked(latestCopilotSession(dir, skip)); id != "" {
				sessionID = id
			}
		}
		if sessionID != "" {
			return Launch{Argv: append(argv, "--resume="+sessionID), SessionID: sessionID}
		}
		// Copilot's --continue takes the newest session of any folder: as
		// nerdr starts every tab at once, another tab's, just begun.
		l := newSession(specs, k)
		l.New = true
		return l
	case Codex:
		// codex's --last only looks at sessions started in the directory
		// it runs in, so it needs no help to stay out of sibling worktrees.
		argv = append(append(argv, "resume"), codexNoDaemon(s)...)
		if sessionID != "" {
			return Launch{Argv: append(argv, sessionID), SessionID: sessionID}
		}
		return Launch{Argv: append(argv, "--last")}
	case Cursor:
		// cursor-agent keeps its chats in a folder per working
		// directory, so its --continue stays in this worktree too; the
		// newest is looked up anyway, for the id the tab remembers.
		if sessionID == "" {
			sessionID = checked(latestCursorChat(dir, skip))
		}
		if sessionID != "" {
			return Launch{Argv: append(argv, "--resume", sessionID), SessionID: sessionID}
		}
		return Launch{Argv: append(argv, "--continue")}
	case Gemini:
		if sessionID == "" {
			id, _ := latestGeminiSession(dir, skip)
			sessionID = checked(id)
		}
		if sessionID != "" {
			return Launch{Argv: append(argv, "--resume", sessionID), SessionID: sessionID}
		}
		return Launch{Argv: append(argv, "--resume", "latest")}
	case Antigravity:
		if sessionID == "" {
			sessionID = checked(latestAntigravityConversation(dir, skip))
		}
		if sessionID != "" {
			return Launch{Argv: append(argv, "--conversation", sessionID), SessionID: sessionID}
		}
		return Launch{Argv: append(argv, "--continue")}
	case Grok:
		// Told of an id it never saved, as when the tab was closed before
		// it was up, grok looks for it on its servers and gives up. Its
		// --continue and bare --resume are not used: it also lists the
		// conversations of claude, codex and cursor as its own.
		if sessionID == "" || !grokHasSession(sessionID, dir) {
			sessionID = checked(latestGrokSession(dir, skip))
		}
		if sessionID != "" {
			return Launch{Argv: append(argv, "--resume", sessionID), SessionID: sessionID}
		}
		l := newSession(specs, k)
		l.New = true
		return l
	}
	return Launch{Argv: append(argv, s.ResumeArgs...)}
}

// ResumeReported is how k carries on the conversation its herdr
// integration said reopens with reported (herdr's resume_argv, such as
// `my-agent --resume ID --model m`), for an agent nerdr does not know:
// nerdr has its own ways for the others. Only the arguments are taken,
// after k's own command and arguments, so a wrapper or sandbox in the
// command stays around the agent; and only when the reported command is
// k's program, one of the words of its command. ok is false otherwise,
// and ResumeArgs are used.
func ResumeReported(specs map[Kind]Spec, k Kind, reported []string) (l Launch, ok bool) {
	if len(reported) == 0 || slices.Contains(All, k) || ValidResumeArgv(reported) != nil {
		return Launch{}, false
	}
	s := specFor(specs, k)
	if _, rest := s.Unwrapped(); !slices.ContainsFunc(rest, func(w string) bool { return filepath.Base(w) == reported[0] }) {
		return Launch{}, false
	}
	return Launch{Argv: append(startArgs(s, k), reported[1:]...), Env: envList(k, s)}, true
}

// ValidResumeArgv says what is wrong with a resume command an agent
// reported, as herdr checks it: one to a few dozen words of no more than
// 8 KiB, without control characters, starting with a plain command name.
func ValidResumeArgv(argv []string) error {
	if len(argv) == 0 {
		return errors.New("resume_argv must not be empty")
	}
	if len(argv) > 64 {
		return errors.New("resume_argv allows at most 64 arguments")
	}
	n := 0
	for _, a := range argv {
		n += len(a)
		if strings.ContainsFunc(a, unicode.IsControl) {
			return errors.New("resume_argv must not contain control characters")
		}
	}
	if n > 8<<10 {
		return errors.New("resume_argv allows at most 8192 bytes")
	}
	if !plainCommand.MatchString(argv[0]) {
		return errors.New("resume_argv must start with a plain command name, not a path")
	}
	return nil
}

var plainCommand = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_.-]*$`)

// latestOpenCodeSession asks opencode for its sessions and picks the newest
// one started in dir. opencode groups sessions by project, and every
// worktree of a repository is the same project to it, so its own
// --continue could pick up a conversation from a sibling worktree.
func latestOpenCodeSession(s Spec, dir string, skip map[string]bool) string {
	best, bestAt := "", int64(-1)
	for _, ses := range openCodeSessions(s, dir) {
		if ses.Updated > bestAt && !skip[ses.ID] {
			best, bestAt = ses.ID, ses.Updated
		}
	}
	return best
}

// openCodeSession is one of opencode's sessions, as it lists them.
type openCodeSession struct {
	ID        string `json:"id"`
	Updated   int64  `json:"updated"`
	Directory string `json:"directory"`
}

// openCodeListTime is how long opencode is given to list its sessions.
var openCodeListTime = 15 * time.Second

// openCodeSessions asks opencode for its sessions started in dir.
func openCodeSessions(s Spec, dir string) []openCodeSession {
	if len(s.Command) == 0 {
		return nil
	}
	out, _ := runFor(openCodeListTime, dir, s.Command[0], append(s.Command[1:], "session", "list", "--format", "json", "-n", "50")...)
	var sessions []openCodeSession
	if json.Unmarshal(out, &sessions) != nil {
		return nil
	}
	var here []openCodeSession
	for _, ses := range sessions {
		if samePath(ses.Directory, dir) {
			here = append(here, ses)
		}
	}
	return here
}

// HasConversation reports whether k has had a conversation in dir that a
// tab opened on it can carry on: one an agent had in a worktree before
// nerdr opened it, or in a tab since closed.
func HasConversation(specs map[Kind]Spec, k Kind, dir string, skip map[string]bool) bool {
	switch k {
	case Claude:
		return latestClaudeSession(dir, skip) != ""
	case OpenCode:
		return latestOpenCodeSession(specFor(specs, k), dir, skip) != ""
	case Copilot:
		return latestCopilotSession(dir, skip) != ""
	case Codex:
		_, err := codexLog("", dir)
		return err == nil
	case Cursor:
		return latestCursorChat(dir, skip) != ""
	case Gemini:
		id, _ := latestGeminiSession(dir, skip)
		return id != ""
	case Antigravity:
		return latestAntigravityConversation(dir, skip) != ""
	case Grok:
		return latestGrokSession(dir, skip) != ""
	}
	return false
}

// claudeHome is where claude keeps its conversations.
func claudeHome() string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".claude")
}

// claudeProject is the folder claude keeps dir's conversations in, named
// after the path with every character but letters and digits made a dash.
func claudeProject(dir string) string {
	home := claudeHome()
	if home == "" || dir == "" {
		return ""
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	name := strings.Map(func(r rune) rune {
		if r < 128 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return r
		}
		return '-'
	}, dir)
	return filepath.Join(home, "projects", name)
}

// latestClaudeSession is the id of the conversation last written to in
// dir that has something the user said in it.
func latestClaudeSession(dir string, skip map[string]bool) string {
	root := claudeProject(dir)
	if root == "" {
		return ""
	}
	files, _ := filepath.Glob(filepath.Join(root, "*.jsonl"))
	sort.Slice(files, func(i, j int) bool { return modTime(files[i]).After(modTime(files[j])) })
	for _, f := range files {
		if id := strings.TrimSuffix(filepath.Base(f), ".jsonl"); !skip[id] && fileHas(f, `"type":"user"`) {
			return id
		}
	}
	return ""
}

func modTime(path string) time.Time {
	st, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return st.ModTime()
}

// fileHas reports whether the file at path has s in it, reading it a
// piece at a time rather than whole: a log can be large.
func fileHas(path, s string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	return readerHas(f, s, 64<<10)
}

// readerHas reports whether r has s in it, reading size bytes at a time
// and keeping the tail of each piece, so s is found across two.
func readerHas(r io.Reader, s string, size int) bool {
	if s == "" {
		return true
	}
	keep := len(s) - 1
	buf := make([]byte, keep+max(size, len(s)))
	n := 0
	for {
		m, err := r.Read(buf[n:])
		n += m
		if bytes.Contains(buf[:n], []byte(s)) {
			return true
		}
		if err != nil {
			return false
		}
		if n > keep {
			n = copy(buf, buf[n-keep:n])
		}
	}
}

// copilotSaid reports whether anything was said in Copilot CLI's session
// id: it keeps one for every start, used or not.
func copilotSaid(id string) bool {
	home, err := os.UserHomeDir()
	if err != nil || strings.ContainsAny(id, `/\`) {
		return false
	}
	return fileHas(filepath.Join(home, ".copilot", "session-state", id, "events.jsonl"), `"user.message"`)
}

// latestCopilotSession finds the newest Copilot CLI session whose working
// directory is dir and that has something said in it, from the
// session-state folders the CLI keeps.
func latestCopilotSession(dir string, skip map[string]bool) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	root := filepath.Join(home, ".copilot", "session-state")
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	// Newest first, by when its workspace was last written, so the
	// content of only as many sessions is read as it takes to find one.
	type cand struct {
		id string
		at time.Time
	}
	var cands []cand
	for _, e := range entries {
		if !e.IsDir() || skip[e.Name()] {
			continue
		}
		if st, err := os.Stat(filepath.Join(root, e.Name(), "workspace.yaml")); err == nil {
			cands = append(cands, cand{e.Name(), st.ModTime()})
		}
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].at.After(cands[j].at) })
	for _, c := range cands {
		if copilotCwdIs(filepath.Join(root, c.id, "workspace.yaml"), dir) && copilotSaid(c.id) {
			return c.id
		}
	}
	return ""
}

// copilotCwdIs reports whether the Copilot CLI workspace file at ws has
// dir for its working directory.
func copilotCwdIs(ws, dir string) bool {
	data, err := os.ReadFile(ws)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "cwd:"); ok {
			return samePath(strings.Trim(strings.TrimSpace(v), `"'`), dir)
		}
	}
	return false
}

// cursorChats is where cursor-agent keeps the chats started in dir: a
// folder per chat, named by its id, under the MD5 of the directory's path.
func cursorChats(dir string) string {
	root := os.Getenv("CURSOR_CONFIG_DIR")
	if root == "" {
		if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
			root = filepath.Join(x, "cursor")
		} else {
			home, err := os.UserHomeDir()
			if err != nil {
				return ""
			}
			root = filepath.Join(home, ".cursor")
		}
	}
	// The path as the agent's process.cwd() has it: absolute, with no
	// symbolic links.
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	sum := md5.Sum([]byte(abs))
	return filepath.Join(root, "chats", hex.EncodeToString(sum[:]))
}

// latestCursorChat is the id of the chat last written to in dir.
func latestCursorChat(dir string, skip map[string]bool) string {
	root := cursorChats(dir)
	if root == "" {
		return ""
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	best, bestAt := "", time.Time{}
	for _, e := range entries {
		st, err := os.Stat(filepath.Join(root, e.Name(), "store.db"))
		if err == nil && e.IsDir() && !skip[e.Name()] && st.ModTime().After(bestAt) {
			best, bestAt = e.Name(), st.ModTime()
		}
	}
	return best
}

// geminiHome is Gemini CLI's folder, where it keeps its conversations.
func geminiHome() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".gemini")
}

// geminiChats is the folder Gemini CLI keeps dir's conversations in:
// ~/.gemini/tmp/<id>/chats, the id from the projects.json that maps each
// folder to one.
func geminiChats(dir string) string {
	g := geminiHome()
	if g == "" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(g, "projects.json"))
	if err != nil {
		return ""
	}
	var reg struct {
		Projects map[string]string `json:"projects"`
	}
	if json.Unmarshal(data, &reg) != nil {
		return ""
	}
	for path, id := range reg.Projects {
		if samePath(path, dir) && id != "" && !strings.ContainsAny(id, `/\`) {
			return filepath.Join(g, "tmp", id, "chats")
		}
	}
	return ""
}

// latestGeminiSession is the id and log of the conversation last written
// to in dir.
func latestGeminiSession(dir string, skip map[string]bool) (id, path string) {
	root := geminiChats(dir)
	if root == "" {
		return "", ""
	}
	files, _ := filepath.Glob(filepath.Join(root, "session-*.json*"))
	var bestAt time.Time
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil || !st.ModTime().After(bestAt) {
			continue
		}
		if sid := geminiSessionID(f); sid != "" && !skip[sid] {
			id, path, bestAt = sid, f, st.ModTime()
		}
	}
	return id, path
}

// geminiSessionID reads the conversation's id from the start of its log:
// the first line of a .jsonl one, the object of an older .json one.
func geminiSessionID(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	r := bufio.NewReader(f)
	var head struct {
		SessionID string `json:"sessionId"`
	}
	if strings.HasSuffix(path, ".jsonl") {
		line, _ := r.ReadBytes('\n')
		_ = json.Unmarshal(line, &head)
	} else {
		_ = json.NewDecoder(r).Decode(&head)
	}
	return head.SessionID
}

// grokHome is Grok Build's folder, where it keeps its conversations.
func grokHome() string {
	if dir := os.Getenv("GROK_HOME"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".grok")
}

// grokSession is one conversation grok keeps, in a folder of its own.
type grokSession struct {
	id, path string
	at       time.Time
}

// grokSessions are the conversations had in dir, the newest first. Their
// folders are grouped by working directory under a name grok makes from it,
// which is another for a long path: each conversation's summary.json says
// the directory itself.
func grokSessions(dir string) []grokSession {
	g := grokHome()
	if g == "" {
		return nil
	}
	files, _ := filepath.Glob(filepath.Join(g, "sessions", "*", "*", "summary.json"))
	var out []grokSession
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var s struct {
			Info struct {
				ID  string `json:"id"`
				Cwd string `json:"cwd"`
			} `json:"info"`
			UpdatedAt time.Time `json:"updated_at"`
		}
		if json.Unmarshal(data, &s) != nil || s.Info.ID == "" || !samePath(s.Info.Cwd, dir) {
			continue
		}
		out = append(out, grokSession{s.Info.ID, filepath.Dir(f), s.UpdatedAt})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].at.After(out[j].at) })
	return out
}

// grokHasSession reports whether grok has saved conversation id in dir, so
// that it can be resumed; one where nothing was said yet can.
func grokHasSession(id, dir string) bool {
	return slices.ContainsFunc(grokSessions(dir), func(s grokSession) bool { return s.id == id })
}

// latestGrokSession is the conversation last written to in dir where the
// user said something. grok saves one as soon as it is up.
func latestGrokSession(dir string, skip map[string]bool) string {
	for _, s := range grokSessions(dir) {
		if !skip[s.id] && grokSaid(s.path) {
			return s.id
		}
	}
	return ""
}

// grokSaid reports whether the user said anything in the conversation in
// folder: the log numbers what they said, and nothing else that it has
// under the user's name, such as what grok tells the model about the
// machine.
func grokSaid(folder string) bool {
	f, err := os.Open(filepath.Join(folder, "chat_history.jsonl"))
	if err != nil {
		return false
	}
	defer f.Close()
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadBytes('\n')
		var entry struct {
			PromptIndex *int `json:"prompt_index"`
		}
		if json.Unmarshal(line, &entry) == nil && entry.PromptIndex != nil {
			return true
		}
		if err != nil {
			return false
		}
	}
}

// latestAntigravityConversation is the conversation last started in dir,
// from the history of prompts the Antigravity CLI keeps, each with its
// workspace and conversation.
func latestAntigravityConversation(dir string, skip map[string]bool) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	best, bestAt := "", int64(-1)
	_ = eachLine(filepath.Join(home, ".gemini", "antigravity-cli", "history.jsonl"), func(b []byte) {
		var e struct {
			Timestamp      int64  `json:"timestamp"`
			Workspace      string `json:"workspace"`
			ConversationID string `json:"conversationId"`
		}
		if json.Unmarshal(b, &e) == nil && e.ConversationID != "" && !skip[e.ConversationID] && e.Timestamp >= bestAt && samePath(e.Workspace, dir) {
			best, bestAt = e.ConversationID, e.Timestamp
		}
	})
	return best
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ca, errA := filepath.EvalSymlinks(a)
	cb, errB := filepath.EvalSymlinks(b)
	if errA == nil && errB == nil {
		return ca == cb
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Claim is the id of the conversation an agent of kind k started in dir
// since since, for one nerdr could not give an id and that has not
// reported it, or "" while that is not certain. It is looked for each
// time the agent finishes a turn, until it is found.
//
// The conversations there since since that are not in skip, the other
// agents', are the candidates. One alone is the agent's. Of several, the
// one in which the user said one of the things in said — what nerdr typed
// in to this agent — is, when only one has; none is taken while more than
// one could be, as when two agents of the kind started at once and were
// told the same: a later turn tells them apart.
func Claim(specs map[Kind]Spec, k Kind, dir string, skip map[string]bool, since time.Time, said []string) string {
	var cands []string
	switch k {
	case Codex:
		cands = codexSessionsSince(dir, skip, since)
	case Antigravity:
		cands = antigravitySince(dir, skip, since)
	default:
		// nerdr gives these an id at start; this is for when it could not
		// make sure of it, and the newest is all there is to go by.
		var id string
		switch k {
		case Claude:
			id = latestClaudeSession(dir, skip)
		case Copilot:
			id = latestCopilotSession(dir, skip)
		case Gemini:
			id, _ = latestGeminiSession(dir, skip)
		case OpenCode:
			id = latestOpenCodeSession(specFor(specs, k), dir, skip)
		case Cursor:
			id = latestCursorChat(dir, skip)
		case Grok:
			id = latestGrokSession(dir, skip)
		}
		if id != "" {
			cands = []string{id}
		}
	}
	if len(cands) == 1 && len(said) == 0 {
		return checked(cands[0])
	}
	var match []string
	for _, id := range cands {
		if saidIn(userSaid(specs, k, id, dir), said) {
			match = append(match, id)
		}
	}
	switch {
	case len(match) == 1:
		return checked(match[0])
	case len(match) == 0 && len(cands) == 1:
		// What it was told is not in it as nerdr typed it (an agent may
		// tidy a pasted message): the only one there is still its own.
		return checked(cands[0])
	}
	return ""
}

// HasSession reports whether conversation id of kind k was had in dir:
// for an id nerdr gave an agent that may not have taken it.
func HasSession(specs map[Kind]Spec, k Kind, id, dir string) bool {
	switch k {
	case OpenCode:
		return slices.ContainsFunc(openCodeSessions(specFor(specs, k), dir), func(s openCodeSession) bool { return s.ID == id })
	case Cursor:
		root := cursorChats(dir)
		if root == "" || strings.ContainsAny(id, `/\`) {
			return false
		}
		_, err := os.Stat(filepath.Join(root, id))
		return err == nil
	}
	return true
}

// userSaid is what the user said in conversation id of kind k, as its
// log has it.
func userSaid(specs map[Kind]Spec, k Kind, id, dir string) []string {
	if k == Antigravity {
		return antigravitySaid(id)
	}
	turns, err := turnsOf(specs, k, id, dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, t := range turns {
		if t.who == "user" {
			out = append(out, t.text)
		}
	}
	return out
}

// saidIn reports whether any of said is among what the log has the user
// say, compared by their words, a long message by its start.
func saidIn(logged, said []string) bool {
	norm := func(s string) string {
		s = strings.Join(strings.Fields(s), " ")
		if r := []rune(s); len(r) > 200 {
			s = string(r[:200])
		}
		return s
	}
	for _, s := range said {
		want := norm(s)
		if want == "" {
			continue
		}
		for _, l := range logged {
			if got := norm(l); got != "" && (strings.Contains(got, want) || strings.Contains(want, got)) {
				return true
			}
		}
	}
	return false
}

// codexRollout is the id at the end of a codex log's name,
// rollout-<when>-<id>.jsonl.
var codexRollout = regexp.MustCompile(`-([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})\.jsonl$`)

// codexSessionsSince are the ids of the codex conversations started in
// dir and written to since since, not in skip.
func codexSessionsSince(dir string, skip map[string]bool, since time.Time) []string {
	files, _ := filepath.Glob(filepath.Join(codexHome(), "sessions", "*", "*", "*", "rollout-*.jsonl"))
	var out []string
	for _, f := range files {
		m := codexRollout.FindStringSubmatch(f)
		if m == nil || skip[m[1]] || modTime(f).Before(since) {
			continue
		}
		var cwd string
		_ = eachFirstLine(f, func(b []byte) {
			var e struct {
				Payload struct {
					Cwd string `json:"cwd"`
				} `json:"payload"`
			}
			if json.Unmarshal(b, &e) == nil {
				cwd = e.Payload.Cwd
			}
		})
		if samePath(cwd, dir) {
			out = append(out, m[1])
		}
	}
	return out
}

// antigravityHistory is the Antigravity CLI's history of prompts, each
// with its workspace and conversation.
func antigravityHistory(each func(display, workspace, conversation, kind string, at int64)) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	_ = eachLine(filepath.Join(home, ".gemini", "antigravity-cli", "history.jsonl"), func(b []byte) {
		var e struct {
			Display        string `json:"display"`
			Timestamp      int64  `json:"timestamp"`
			Workspace      string `json:"workspace"`
			ConversationID string `json:"conversationId"`
			Type           string `json:"type"`
		}
		if json.Unmarshal(b, &e) == nil && e.ConversationID != "" {
			each(e.Display, e.Workspace, e.ConversationID, e.Type, e.Timestamp)
		}
	})
}

// antigravitySince are the conversations prompted in dir since since, not
// in skip.
func antigravitySince(dir string, skip map[string]bool, since time.Time) []string {
	var out []string
	antigravityHistory(func(_, ws, id, _ string, at int64) {
		if !skip[id] && at >= since.UnixMilli() && samePath(ws, dir) && !slices.Contains(out, id) {
			out = append(out, id)
		}
	})
	return out
}

// antigravitySaid is what was typed in Antigravity's conversation id,
// its commands left out.
func antigravitySaid(id string) []string {
	var out []string
	antigravityHistory(func(display, _, conv, kind string, _ int64) {
		if conv == id && kind != "slash_command" {
			out = append(out, display)
		}
	})
	return out
}

// modelFlags are the flags a kind's model is given with on its command
// line; the first is the one nerdr gives.
var modelFlags = map[Kind][]string{
	Claude: {"--model"}, Codex: {"--model", "-m"}, Copilot: {"--model"},
	Cursor: {"--model"}, Gemini: {"--model", "-m"}, Antigravity: {"--model"},
	Grok: {"--model", "-m"},
}

// TakesModel reports whether nerdr can start k with a model of its
// choosing: a kind it knows the model flag of, or opencode.
func TakesModel(k Kind) bool {
	_, ok := modelFlags[k]
	return ok || k == OpenCode
}

// WithModel is specs with k started with model in place of the model
// the config gives it, if any; specs itself when model is "" or nerdr
// does not know how k is given one.
func WithModel(specs map[Kind]Spec, k Kind, model string) map[Kind]Spec {
	if model == "" || !TakesModel(k) {
		return specs
	}
	out := make(map[Kind]Spec, len(specs)+1)
	for kind, s := range specs {
		out[kind] = s
	}
	s := specFor(specs, k)
	if k == OpenCode {
		s.ConfigModel = model
		out[k] = s
		return out
	}
	s.Args = append(WithoutModel(k, s.Args), modelFlags[k][0], model)
	out[k] = s
	return out
}

// effortFlags are the flags a kind's reasoning effort is given with on its
// command line; the first is the one nerdr gives.
var effortFlags = map[Kind][]string{
	Claude: {"--effort"}, Copilot: {"--reasoning-effort", "--effort"}, Antigravity: {"--effort"},
}

// codexEffort is codex's setting for its reasoning effort, which has no
// flag of its own.
const codexEffort = "model_reasoning_effort"

// TakesEffort reports whether nerdr can start k with a reasoning effort of
// its choosing. Cursor has none to give: its models are listed once for
// each effort, which is in their names.
func TakesEffort(k Kind) bool {
	_, ok := effortFlags[k]
	return ok || k == Codex || k == OpenCode
}

// EffortNeedsModel reports whether k takes an effort only along with a
// model.
func EffortNeedsModel(k Kind) bool { return k == OpenCode }

// WithEffort is specs with k started with effort in place of the one the
// config gives it, if any; specs itself when effort is "" or nerdr does
// not know how k is given one. It goes after WithModel, whose model
// opencode's effort is for.
func WithEffort(specs map[Kind]Spec, k Kind, effort string) map[Kind]Spec {
	if effort == "" || !TakesEffort(k) {
		return specs
	}
	out := maps.Clone(specs)
	if out == nil {
		out = map[Kind]Spec{}
	}
	s := specFor(specs, k)
	switch k {
	case OpenCode:
		s.ConfigEffort = effort
	case Codex:
		s.Args = append(WithoutEffort(k, s.Args), "-c", codexEffort+"="+effort)
	default:
		s.Args = append(WithoutEffort(k, s.Args), effortFlags[k][0], effort)
	}
	out[k] = s
	return out
}

// withoutFlags is args without flags and their values.
func withoutFlags(args, flags []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case slices.Contains(flags, a):
			i++ // and its value
		case slices.ContainsFunc(flags, func(f string) bool { return strings.HasPrefix(a, f+"=") }):
		default:
			out = append(out, a)
		}
	}
	return out
}

// onPath reports whether command is an executable file, found in path as
// exec.LookPath would in PATH: a name with a slash is taken as it is, and
// a relative folder in path, as the current one, is not looked in.
func onPath(command, path string) bool {
	if strings.Contains(command, "/") {
		return executable(command)
	}
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			continue
		}
		if executable(filepath.Join(dir, command)) {
			return true
		}
	}
	return false
}

func executable(file string) bool {
	fi, err := os.Stat(file)
	return err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0
}
