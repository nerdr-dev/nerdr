// Package hooks lets herdr's agent integrations report to nerdr.
//
// herdr's official integrations (`herdr integration install claude`,
// opencode, copilot, …) are hooks and plugins inside the agents. They say
// exactly which conversation the agent is in, and some (opencode among
// them) also say whether it is working, blocked or idle — better than
// reading it off the screen. They talk to whatever socket HERDR_SOCKET_PATH
// names, in herdr's protocol: one JSON request per line, answered by one
// JSON line.
//
// nerdr listens on sockets of its own, one for the agents it starts in a
// sandbox and one for the rest (see SocketPath and HostSocketPath), and
// gives each agent HERDR_SOCKET_PATH pointing at its own, with
// HERDR_PANE_ID a secret standing for the tab (see app's hookKey). Both
// pass on what they get alike. The reports come to nerdr, not to herdr (whose pane is nerdr's as a whole),
// and are passed on as Reports. The integrations that report through the
// herdr CLI instead find nerdr as HERDR_BIN_PATH: see Command.
package hooks

import (
	"bufio"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/clean"
	"github.com/nerdr-dev/nerdr/internal/codereview"
	"github.com/nerdr-dev/nerdr/internal/denied"
	"github.com/nerdr-dev/nerdr/internal/handoff"
	"github.com/nerdr-dev/nerdr/internal/rundir"
	"github.com/nerdr-dev/nerdr/internal/spinoff"
	"github.com/nerdr-dev/nerdr/internal/statedir"
	"github.com/nerdr-dev/nerdr/internal/usage"
	"github.com/nerdr-dev/nerdr/internal/workspace"
)

// ReportsPrompt says whether source, nerdr's own integration in an agent,
// reports work as soon as the agent takes a prompt (claude's
// UserPromptSubmit, opencode's execution start, agy's model call): until it
// has, a prompt typed in has not been sent. An integration of anyone
// else's is not known to.
func ReportsPrompt(source string) bool {
	switch source {
	case ClaudeSource, CodexSource, CopilotSource, GrokSource, OpenCodeSource, AgySource:
		return true
	}
	return false
}

// Report is one report from an integration.
type Report struct {
	Method string // pane.report_agent, pane.report_agent_session, pane.release_agent
	Pane   string // HERDR_PANE_ID, which nerdr sets to the tab's secret
	Source string // e.g. herdr:opencode
	Agent  string // e.g. opencode
	// State is idle, working, blocked or unknown; empty when the report is
	// only about the session.
	State       string
	Message     string
	SessionID   string
	SessionPath string
	// SessionSource is why the session started, on a report made as it
	// did: startup, resume, clear, compact, … (herdr's
	// session_start_source).
	SessionSource string
	// ResumeArgv is the command the agent said reopens its conversation,
	// herdr's resume_argv: `my-agent --resume ID`.
	ResumeArgv []string
	Seq        int64
	// Background says a working agent's turn is over, but it waits on
	// work it started in the background: subagents (see subagents.go), or
	// for claude commands and monitors (see waitsInBackground).
	Background bool
	// Processes is how many commands and monitors Background waits on,
	// when nothing else is going: see backgroundProcesses.
	Processes int
	// Preparing is, on a report that the agent is working, the nerdr skill
	// it has just taken up (PrepSpinoff, PrepReview): what it is about to
	// send nerdr, for the user to see it coming.
	Preparing string
	// Spinoff is the parts an agent hands to new tabs; see Spinoff.
	Spinoff []spinoff.Part
	// Handoff is what an agent wrote for the one taking over its tab; see
	// Handoff.
	Handoff string
	// Review is a reviewer's conclusion; see Review.
	Review *codereview.Result
	// Focus is what an agent asking for a review of its work wants looked
	// at most; see RequestReview.
	Focus string
	// To and Text are a message for another agent of the tab, by its
	// number (0 asks only which there are); see Send. Reply takes nerdr's
	// answer for the agent that sent it.
	To    int
	Text  string
	Reply chan Answer
	// Tab is the linked tab, by name or ID, whose agent To a Message, or a
	// Query for a reply, is for; "" for the sender's own tab.
	Tab string
	// Kind is the agent a NewAgent report asks for, "" for the sender's
	// own kind; Text is its task.
	Kind string
	// Model is the model a NewAgent report asks for, "" for the config's.
	Model string
	// Effort is the reasoning effort a ScheduleAdd report asks for, "" for
	// the agent's own.
	Effort string
	// Reviewers are the agents a RequestReview report asks to review
	// with, together, each with its model or ""; none for the one set up.
	Reviewers []Reviewer
	// Exact is set when Reviewers are just as they are to be started, with
	// no alias or loose name of a model among them.
	Exact bool
	// Limits is what a Usage report says.
	Limits *usage.Report
	// What is what a Query asks for; Name a terminal's ("terminal 2"),
	// Lines how many lines of a pane to read.
	What  string
	Name  string
	Lines int
	// Restart is set on a Terminal report for the terminal Name, not a
	// new one; Text is the command to run in it, "" for the one before.
	Restart bool
	// Clear is set when `nerdr status --clear` clears the tab's status.
	Clear bool
	// Stop is set on a Tester report that stops the tab's tester rather
	// than starting one.
	Stop bool
	// Part is the id nerdr gave the part a SpinoffPrompt's Text is the
	// prompt of.
	Part string
	// Branch and Repo are a NewTab's branch and repository ("" for the
	// asking tab's).
	Branch string
	Repo   string
	// When is when the task of a Schedule report is to run, as
	// schedule.Parse reads it.
	When string
	// Repos are the repositories a Repos report asks to have added to the
	// tab, by name; NoAsk, that the user said not to be asked about it.
	Repos []string
	NoAsk bool
	// Run, Values, Dir and Offset are of an agent's run of a plugin: which
	// run, the parameters it is given, the folder it runs in and how much
	// of its output has been read; see PluginRun.
	Run    string
	Values map[string]any
	Dir    string
	Offset int
	// Peer is the process the report came from. nerdr sets Unvouched
	// when it is not the agent of the tab the report names, nor runs
	// under it (see app's vouch).
	Peer      Peer
	Unvouched bool
	// Deadline is when the agent that sent the report stops waiting for
	// nerdr's answer, for one it waits for: what it asked is not to be
	// done after, as it was told nerdr did not answer.
	Deadline time.Time
}

// Answer is nerdr's answer to a report that waits for one: Err when it
// was refused, else Text to tell the agent.
type Answer struct {
	Err, Text string
}

// Methods nerdr takes. Anything else is answered with an error, so an agent
// trying to drive herdr through nerdr's socket learns it cannot.
const (
	ReportAgent        = "pane.report_agent"
	ReportAgentSession = "pane.report_agent_session"
	ReleaseAgent       = "pane.release_agent"
	ReportMetadata     = "pane.report_metadata"
	// Spinoff is nerdr's own: `nerdr spinoff` sends the parts of its
	// agent's work the user asked to have split off into new tabs.
	Spinoff = "nerdr.spinoff"
	// SpinoffPrompt is nerdr's own as well: `nerdr spinoff --prompt`
	// sends the prompt of a part sent before without one, for the agent
	// of the tab made for it.
	SpinoffPrompt = "nerdr.spinoff_prompt"
	// Handoff is nerdr's own too: `nerdr handoff` sends what an agent
	// wrote for the agent its tab is switched to.
	Handoff = "nerdr.handoff"
	// Review is nerdr's own as well: `nerdr post-review` sends a reviewer
	// agent's conclusion.
	Review = "nerdr.review"
	// RequestReview is nerdr's own: `nerdr request-review` says the
	// agent's work is ready for a review, with what to look at most, if
	// anything.
	RequestReview = "nerdr.request_review"
	// Tester is nerdr's own: `nerdr tester` starts an agent beside the
	// tab's that takes over its testing, with the agent and model the user
	// named, if any, or stops it; and waits for nerdr's answer.
	Tester = "nerdr.tester"
	// Message is nerdr's own: `nerdr send` sends a message to another
	// agent in the same tab, and waits for nerdr's answer.
	Message = "nerdr.send"
	// NewAgent is nerdr's own: `nerdr agent` starts another agent in the
	// same tab with a task, and waits for nerdr's answer.
	NewAgent = "nerdr.agent"
	// Usage is nerdr's own: `nerdr hook statusline` reports what claude
	// tells its status line of the account's rate limits and the agent's
	// context window.
	Usage = "nerdr.usage"
	// Query is nerdr's own: `nerdr agents`, `read`, `wait`, `tabs` and
	// `search` ask what nerdr knows — the tab's agents, what a pane shows,
	// every tab, where conversations are searched — and wait for it.
	Query = "nerdr.query"
	// Terminal is nerdr's own: `nerdr terminal` runs a command in a new
	// terminal pane of the tab, where the user sees it, or with --restart
	// stops what runs in one and runs it, or another command, again.
	Terminal = "nerdr.terminal"
	// Close is nerdr's own: `nerdr close` closes another agent's pane or a
	// terminal of the tab, when the user asked for it.
	Close = "nerdr.close"
	// NewTab is nerdr's own: `nerdr tab new` makes a tab on a new branch,
	// with an agent given a task.
	NewTab = "nerdr.tab"
	// Repos is nerdr's own: `nerdr repo add` asks to have repositories
	// added to the agent's tab, each a worktree on the tab's branch.
	Repos = "nerdr.repo"
	// Schedule is nerdr's own: `nerdr schedule` lists the tasks nerdr
	// starts by itself at set times, adds one, or changes one: see the
	// Schedule* below.
	Schedule = "nerdr.schedule"
	// Status is nerdr's own: `nerdr status` sets the line saying where
	// the tab's work stands, shown above the agent and in nerdr tabs, or
	// clears it, or asks what it says.
	Status = "nerdr.status"
	// Plugin is nerdr's own: `nerdr plugin list`, `run` and `stop` run
	// the user's plugins through nerdr, which runs them as the user,
	// outside every sandbox: see the Plugin* below.
	Plugin = "nerdr.plugin"
)

// What a Plugin report asks.
const (
	// PluginCheck asks whether the user allowed the plugin whose key is
	// Text, in folder Name.
	PluginCheck = "check"
	// PluginRun asks nerdr to run the plugin called Name with Values, in
	// Dir: it answers "started RUN" once it has, or why it has not — "not
	// allowed", "declined", "busy" or "unanswered" — perhaps after asking
	// the user.
	PluginRun = "run"
	// PluginRead asks for what run Run printed from byte Offset on, and
	// whether it has ended, waiting a little for more: the answer is a
	// RunOutput as JSON.
	PluginRead = "read"
	// PluginStop asks nerdr to stop the agent's run Run, or its runs of the
	// plugin called Name; it answers what it stopped.
	PluginStop = "stop"
)

// What a Schedule report asks. All but the first two are for the schedule
// whose ID is Name.
const (
	ScheduleList   = "list"   // every schedule, as JSON
	ScheduleAdd    = "add"    // a new one, called Name, of task Text at When in Repos
	ScheduleRemove = "remove" // take it away
	SchedulePause  = "pause"  // keep it from running
	ScheduleResume = "resume" // let it run again
	ScheduleRun    = "run"    // run it now too
)

// RunOutput is nerdr's answer to a PluginRead: what the run printed from
// the offset asked for to Offset, and its exit status once it has Ended.
// Lost is set when some of what was asked for is no longer kept.
type RunOutput struct {
	Text   string `json:"text"`
	Offset int    `json:"offset"`
	Ended  bool   `json:"ended"`
	Exit   int    `json:"exit"`
	Lost   bool   `json:"lost,omitempty"`
}

// PluginAskWait is how long a PluginRun waits for nerdr's answer: the
// user may be asked to say yes to the run first. It is short of the two
// minutes an agent's command may take.
const PluginAskWait = 100 * time.Second

// MaxPluginOutput is the most of a run's output one PluginRead answers
// with, in bytes.
const MaxPluginOutput = 32 << 10

// MaxSource bounds an integration identifier retained by the core.
const MaxSource = 128

// MaxStatus is the longest status line an agent can set.
const MaxStatus = 300

// What a Query asks for.
const (
	QueryAgents = "agents" // the tab's agents and their state, as JSON
	QueryRead   = "read"   // what agent To, or terminal Name, shows
	QueryTabs   = "tabs"   // every tab, as JSON
	QueryRoots  = "roots"  // the folders whose conversations are searched, one a line
	QueryPorts  = "ports"  // the first and last of the tab's ports
	QueryRepos  = "repos"  // the tab's repositories and those it can ask for, as JSON
	// QueryReply takes the message agent To sent the one asking, if one
	// waits, out of its list: `nerdr send --wait` asks it until one is
	// there.
	QueryReply = "reply"
)

// MaxText is the longest message one agent sends another, in bytes.
const MaxText = 32 << 10

// answerWait is how long a report that waits for nerdr's answer waits.
// nerdr answers at once when it is not busy; what an agent asked is done
// when nerdr gets to it, whether or not the answer was waited for.
const answerWait = 10 * time.Second

type request struct {
	ID     string          `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type params struct {
	PaneID           string             `json:"pane_id"`
	Source           string             `json:"source"`
	Agent            string             `json:"agent"`
	State            string             `json:"state"`
	Message          string             `json:"message"`
	AgentSessionID   string             `json:"agent_session_id"`
	AgentSessionPath string             `json:"agent_session_path"`
	SessionSource    string             `json:"session_start_source"`
	ResumeArgv       []string           `json:"resume_argv"`
	Seq              *int64             `json:"seq"`
	Background       bool               `json:"background"`
	Preparing        string             `json:"preparing"`
	Processes        int                `json:"background_processes"`
	Parts            []spinoff.Part     `json:"parts"`
	Summary          string             `json:"summary"`
	Review           *codereview.Result `json:"review"`
	Focus            string             `json:"focus"`
	To               int                `json:"to"`
	Text             string             `json:"text"`
	Kind             string             `json:"kind"`
	Model            string             `json:"model"`
	Effort           string             `json:"effort"`
	Reviewers        []Reviewer         `json:"reviewers"`
	Exact            bool               `json:"exact"`
	What             string             `json:"what"`
	Name             string             `json:"name"`
	Lines            int                `json:"lines"`
	Restart          bool               `json:"restart"`
	Clear            bool               `json:"clear"`
	Stop             bool               `json:"stop"`
	Branch           string             `json:"branch"`
	Part             string             `json:"part"`
	Repo             string             `json:"repo"`
	Repos            []string           `json:"repos"`
	When             string             `json:"when"`
	NoAsk            bool               `json:"no_ask"`
	Limits           *usage.Report      `json:"limits"`
	Run              string             `json:"run"`
	Values           map[string]any     `json:"values"`
	Dir              string             `json:"dir"`
	Offset           int                `json:"offset"`
	Tab              string             `json:"tab"`
}

// Server is nerdr's end of the socket.
type Server struct {
	lock *os.File // held while the socket is this nerdr's
	path string
	send func(Report)

	wg   sync.WaitGroup
	mu   sync.Mutex
	ln   net.Listener
	made os.FileInfo // the socket file ln listens on, as made
	conn map[net.Conn]bool
	shut bool
	stop chan struct{}
	// big holds a place for each request being read or handled that is
	// longer than smallRequest; see readRequest.
	big chan struct{}
}

// SocketPath is the socket nerdr listens on for agents in a sandbox:
// nerdr.sock in $XDG_STATE_HOME/nerdr, or ~/.local/state/nerdr without
// it. It is the same whatever folder nerdr starts in and whatever the
// temporary folder is, so a sandbox around an agent can be told once to
// allow connecting to it. One nerdr has it at a time: see Listen. Agents
// outside a sandbox get HostSocketPath's instead.
func SocketPath() string {
	return filepath.Join(statedir.Dir(), "nerdr.sock")
}

// HostSocketPath is the socket the agents nerdr starts outside a sandbox
// report to: one for the folder root, in the folder of the client
// sockets (see rundir), which a sandbox must deny and the sandbox check
// tries. An agent in a sandbox may be let replace SocketPath's socket
// with one of its own (a sandbox that allows connecting to a socket may
// allow writing it too); it would then answer the nerdr commands of
// every agent that connects there. Kept apart, those are only other
// agents in a sandbox, never one that can do all the user can. Its name
// is as short as the client socket's, for macOS's limit on a socket's
// path.
func HostSocketPath(root string) (string, error) {
	dir, err := rundir.Dir()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(root))
	return filepath.Join(dir, "hooks-"+hex.EncodeToString(sum[:8])+".sock"), nil
}

// ForRoot is socket path made the folder root's own, for a nerdr that
// finds path taken by another started elsewhere: beside it, with a name
// of its own.
func ForRoot(path, root string) string {
	sum := sha1.Sum([]byte(root))
	return filepath.Join(filepath.Dir(path), "nerdr-"+hex.EncodeToString(sum[:4])+".sock")
}

// ErrTaken is returned by Listen when another nerdr has the socket.
var ErrTaken = errors.New("another nerdr has the socket")

// Listen opens the socket at path and passes every report to send, from
// the server's own goroutines. The socket is claimed with a lock beside
// it, held until Close, so a second nerdr gets ErrTaken, naming the folder
// the first started in, rather than taking the socket from it. A stale
// socket left by a nerdr that died is removed first; the lock makes sure
// no live one owns it.
func Listen(path string, send func(Report)) (*Server, error) {
	if err := denied.Err(os.MkdirAll(filepath.Dir(path), 0o700)); err != nil {
		return nil, err
	}
	// The folder is another's to write only when it is another's: what is
	// in it would then be theirs to put there, a socket to answer the
	// agents among it.
	if err := ownDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	// Not through a link left where the lock is: it is written to below.
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if denied.Err(err) != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		owner, _ := io.ReadAll(io.LimitReader(lock, 4<<10))
		_ = lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			if o := strings.TrimSpace(string(owner)); o != "" {
				return nil, fmt.Errorf("%w (%s, started in %s)", ErrTaken, path, o)
			}
			return nil, fmt.Errorf("%w (%s)", ErrTaken, path)
		}
		return nil, err
	}
	if cwd, err := os.Getwd(); err == nil {
		_ = lock.Truncate(0)
		_, _ = lock.WriteAt([]byte(cwd+"\n"), 0)
	}
	_ = os.Remove(path)
	ln, made, err := listenAt(path)
	if err != nil {
		_ = lock.Close()
		return nil, err
	}
	s := &Server{ln: ln, made: made, lock: lock, path: path, send: send, conn: map[net.Conn]bool{}, stop: make(chan struct{}), big: make(chan struct{}, maxBigRequests)}
	s.wg.Add(1)
	go s.accept(ln)
	return s, nil
}

// ownDir is why dir, the folder of a socket, cannot hold one: it is not
// this user's, or others may write in it and it cannot be made theirs
// alone to. Whoever can write in the folder can put a socket of their own
// where nerdr's is, and answer the agents that connect, each giving its
// tab's secret. A folder of this user's that others may write in has
// that taken away, as rundir tightens its own; reading it is left, as it
// was made. A link to a folder of theirs is theirs.
func ownDir(dir string) error {
	fi, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != os.Getuid() {
		return fmt.Errorf("%s belongs to another user", dir)
	}
	if perm := fi.Mode().Perm(); perm&0o022 != 0 {
		if err := os.Chmod(dir, fi.Mode()&^0o022); err != nil {
			return fmt.Errorf("%s can be written by other users (mode %o): %w", dir, perm, err)
		}
	}
	return nil
}

// ListenHost is Listen at HostSocketPath(root), its folder made and
// checked as the client sockets' is first.
func ListenHost(root string, send func(Report)) (*Server, error) {
	path, err := HostSocketPath(root)
	if err != nil {
		return nil, err
	}
	if err := rundir.Ensure(filepath.Dir(path)); err != nil {
		return nil, err
	}
	return Listen(path, send)
}

// listenAt listens on a new socket at path, which only the user may
// connect to, and is the file it made. Closing the listener leaves the
// path alone: by then it may be another socket's (see Reclaim).
func listenAt(path string) (net.Listener, os.FileInfo, error) {
	ln, err := net.Listen("unix", path)
	if denied.Err(err) != nil {
		return nil, nil, err
	}
	if u, ok := ln.(*net.UnixListener); ok {
		u.SetUnlinkOnClose(false)
	}
	// Only the user may connect: a report can change which conversation a
	// tab resumes.
	if err := denied.Err(os.Chmod(path, 0o600)); err != nil {
		_ = ln.Close()
		_ = os.Remove(path)
		return nil, nil, err
	}
	fi, err := os.Lstat(path)
	if err != nil {
		_ = ln.Close()
		return nil, nil, err
	}
	return ln, fi, nil
}

// Path is the socket's path, for NERDR_SOCKET and HERDR_SOCKET_PATH.
func (s *Server) Path() string { return s.path }

// Close stops listening, drops open connections and removes the socket.
func (s *Server) Close() {
	s.mu.Lock()
	if s.shut {
		s.mu.Unlock()
		return
	}
	s.shut = true
	close(s.stop)
	_ = s.ln.Close()
	for c := range s.conn {
		_ = c.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
	_ = os.Remove(s.path)
	_ = s.lock.Close()
}

// Reclaim listens at the path again when what is there is no longer the
// socket this server made: it was removed, or replaced, perhaps by an
// agent its sandbox lets write the path, to answer other agents in
// nerdr's place. replaced says that was so; err that listening again
// failed. Connections already made are kept.
func (s *Server) Reclaim() (replaced bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shut {
		return false, nil
	}
	if fi, err := os.Lstat(s.path); err == nil && os.SameFile(fi, s.made) {
		return false, nil
	}
	_ = os.Remove(s.path)
	ln, made, err := listenAt(s.path)
	if err != nil {
		return true, err
	}
	old := s.ln
	s.ln, s.made = ln, made
	s.wg.Add(1)
	go s.accept(ln)
	_ = old.Close()
	return true, nil
}

// Guard has Reclaim look every interval until Close, telling told when it
// found the socket replaced, with why it could not listen again, if so.
// It does not keep one agent in a sandbox from answering another between
// two looks; it keeps that short, and tells the user.
func (s *Server) Guard(every time.Duration, told func(err error)) {
	s.mu.Lock()
	if s.shut {
		s.mu.Unlock()
		return
	}
	// Added under mu, as Close, which waits for the group, sets shut
	// under it.
	s.wg.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-tick.C:
				if replaced, err := s.Reclaim(); replaced {
					told(err)
				}
			}
		}
	}()
}

func (s *Server) accept(ln net.Listener) {
	defer s.wg.Done()
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.shut {
			s.mu.Unlock()
			_ = c.Close()
			return
		}
		if len(s.conn) >= maxHookConns {
			// An agent in a sandbox can connect here: it must not have
			// nerdr hold a goroutine, a descriptor and a buffer for as
			// many connections as it cares to open. One over the limit is
			// closed at once, and the hooks of every agent, which connect
			// for a request and leave, find a place again in a moment.
			s.mu.Unlock()
			_ = c.Close()
			continue
		}
		s.conn[c] = true
		// Added under mu, as Close, which waits for the group, sets shut
		// under it: none is added once it waits.
		s.wg.Add(1)
		s.mu.Unlock()
		go s.serve(c)
	}
}

func (s *Server) serve(c net.Conn) {
	defer s.wg.Done()
	defer func() {
		s.mu.Lock()
		delete(s.conn, c)
		s.mu.Unlock()
		_ = c.Close()
	}()
	cl := &client{s: s, peer: PeerOf(c)}
	r := bufio.NewReaderSize(c, 4<<10)
	for {
		// A hook sends its request at once; one that holds a connection
		// open doing nothing is dropped.
		_ = c.SetReadDeadline(time.Now().Add(hookIdle))
		line, release, err := s.readRequest(r)
		if errors.Is(err, errBusy) {
			_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
			_, _ = c.Write(append(errorResponse("", "busy", "nerdr is reading too many long requests: try again"), '\n'))
			return
		}
		if err != nil {
			return
		}
		resp := s.handle(cl, line)
		release()
		_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := c.Write(append(resp, '\n')); err != nil {
			return
		}
	}
}

// maxRequest is the longest request line taken. A spinoff carries the
// prompts for the new agents, which may be long.
const maxRequest = 8 << 20

// A connection holds only a small buffer between requests, and a request
// only as much as it is long, let go once answered. One longer than
// smallRequest needs one of maxBigRequests places, taken without waiting,
// so connections that each send a request of nearly maxRequest hold
// maxBigRequests*maxRequest at most, not maxHookConns times it.
const (
	smallRequest   = 64 << 10
	maxBigRequests = 4
)

// maxHookConns is how many connections are served at once, and hookIdle
// how long one may wait between requests before it is dropped.
var (
	maxHookConns = 64
	hookIdle     = time.Minute
)

// errBusy is readRequest's when a long request finds no place.
var errBusy = errors.New("too many long requests")

// readRequest reads one request line from r, without its line end, as
// bufio.ScanLines would, the last one with no line end included. release
// gives back the place a long one took, once it is handled.
func (s *Server) readRequest(r *bufio.Reader) (line []byte, release func(), err error) {
	held := false
	release = func() {
		if held {
			held = false
			<-s.big
		}
	}
	var buf []byte
	for {
		part, err := r.ReadSlice('\n')
		if len(buf)+len(part) > maxRequest {
			release()
			return nil, nil, bufio.ErrTooLong
		}
		if !held && s.big != nil && len(buf)+len(part) > smallRequest {
			select {
			case s.big <- struct{}{}:
				held = true
			default:
				return nil, nil, errBusy
			}
		}
		buf = append(buf, part...)
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
			continue // the rest of the line is still to come
		case err == nil:
			buf = buf[:len(buf)-1]
		case errors.Is(err, io.EOF) && len(buf) > 0:
			// The last line, with no line end.
		default:
			release()
			return nil, nil, err
		}
		if n := len(buf); n > 0 && buf[n-1] == '\r' {
			buf = buf[:n-1]
		}
		return buf, release, nil
	}
}

// maxMessage is the longest message of a report kept, in bytes: it is
// shown as what the agent last said.
const maxMessage = 4 << 10

// handle answers one request line from cl.
func (s *Server) handle(cl *client, line []byte) []byte {
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		return errorResponse("", "invalid_request", "invalid JSON")
	}
	if req.Method == "ping" {
		return result(req.ID, map[string]any{"type": "pong", "server": "nerdr"})
	}
	h, ok := handlers[req.Method]
	if !ok {
		return errorResponse(req.ID, "method_not_found",
			"nerdr takes agent reports only; "+req.Method+" is herdr's")
	}
	var p params
	if len(req.Params) > 0 {
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return errorResponse(req.ID, "invalid_params", err.Error())
		}
	}
	if p.PaneID == "" {
		return errorResponse(req.ID, "invalid_params", "pane_id is required")
	}
	// What the handler is given comes from the agent, or from whatever it
	// ran, so each checks it as `nerdr spinoff` and `nerdr handoff` check
	// it: an agent can write to this socket without them.
	return h(cl, req.ID, p)
}

// client is one connection's end of the server: what it reports goes to
// nerdr with the process it came from.
type client struct {
	s    *Server
	peer Peer
}

func (c *client) send(r Report) {
	r.Peer = c.peer
	c.s.send(r)
}

// handler checks a request's params and passes the report they make on,
// returning the response.
type handler func(c *client, id string, p params) []byte

// handlers are the methods nerdr takes, each with its handler: one method
// is taken exactly when it has one. Anything else is herdr's.
var handlers map[string]handler

func init() {
	handlers = map[string]handler{
		ReportAgent:        handleReport(ReportAgent),
		ReportAgentSession: handleReport(ReportAgentSession),
		ReleaseAgent:       handleReport(ReleaseAgent),
		ReportMetadata:     handleReport(ReportMetadata),
		Spinoff:            handleSpinoff,
		SpinoffPrompt:      handleSpinoffPrompt,
		Handoff:            handleHandoff,
		Review:             handleReview,
		RequestReview:      handleRequestReview,
		Tester:             handleTester,
		Message:            handleMessage,
		NewAgent:           handleNewAgent,
		Query:              handleQuery,
		Terminal:           handleTerminal,
		Close:              handleClose,
		NewTab:             handleNewTab,
		Repos:              handleRepos,
		Schedule:           handleSchedule,
		Status:             handleStatus,
		Plugin:             handlePlugin,
		Usage:              handleUsage,
	}
}

func okResponse(id string) []byte { return result(id, map[string]any{"type": "ok"}) }

func invalid(id, msg string) []byte { return errorResponse(id, "invalid_params", msg) }

func handleSpinoff(c *client, id string, p params) []byte {
	if err := spinoff.Check(p.Parts, workspace.ValidBranch); err != nil {
		return invalid(id, err.Error())
	}
	for _, pt := range p.Parts {
		for _, c := range pt.Commits {
			if !spinoff.FullCommit(c) {
				return invalid(id, c+" is not a full commit id")
			}
		}
	}
	return c.answered(id, Report{Method: Spinoff, Pane: p.PaneID, Spinoff: p.Parts})
}

func handleSpinoffPrompt(c *client, id string, p params) []byte {
	prompt := strings.TrimSpace(clean.Text(p.Text))
	part := strings.TrimSpace(p.Part)
	switch err := spinoff.CheckPrompt(prompt); {
	case part == "" || len(part) > 64 || part != clean.Line(part):
		return invalid(id, "part is the id nerdr gave the part when it took the plan")
	case prompt == "":
		return invalid(id, "the prompt is empty")
	case err != nil:
		return invalid(id, err.Error())
	}
	return c.answered(id, Report{Method: SpinoffPrompt, Pane: p.PaneID, Part: part, Text: prompt})
}

func handleHandoff(c *client, id string, p params) []byte {
	text := strings.TrimSpace(clean.Text(p.Summary))
	switch {
	case text == "":
		return invalid(id, "summary is empty")
	case len(text) > handoff.MaxSummary:
		return invalid(id, "summary is too long")
	}
	c.send(Report{Method: Handoff, Pane: p.PaneID, Handoff: text})
	return okResponse(id)
}

func handleReview(c *client, id string, p params) []byte {
	if p.Review == nil {
		return invalid(id, "review is missing")
	}
	if err := codereview.Check(p.Review); err != nil {
		return invalid(id, err.Error())
	}
	c.send(Report{Method: Review, Pane: p.PaneID, Review: p.Review})
	return okResponse(id)
}

// Reviewer is an agent a request for a review names, with its model and
// its reasoning effort: agents.OwnEffort for the one it has by itself.
type Reviewer struct {
	Kind   string `json:"kind"`
	Model  string `json:"model"`
	Effort string `json:"effort,omitempty"`
}

// The nerdr skills an agent can be seen taking up, for Report.Preparing:
// it is about to send the parts to split off, or ask for a review.
const (
	PrepSpinoff = "nerdr-spinoff"
	PrepReview  = "nerdr-request-review"
)

// MaxReviewers is how many agents one request for a review may name.
const MaxReviewers = 4

func handleRequestReview(c *client, id string, p params) []byte {
	focus := strings.TrimSpace(clean.Text(p.Focus))
	if len(focus) > codereview.MaxFocus {
		return invalid(id, "focus is too long")
	}
	asked := p.Reviewers
	if len(asked) == 0 && (p.Kind != "" || p.Model != "") {
		asked = []Reviewer{{Kind: p.Kind, Model: p.Model}}
	}
	if len(asked) > MaxReviewers {
		return invalid(id, fmt.Sprintf("name at most %d reviewers", MaxReviewers))
	}
	var by []Reviewer
	for _, r := range asked {
		kind, model, effort := strings.ToLower(clean.Line(r.Kind)), clean.Line(r.Model), strings.ToLower(clean.Line(r.Effort))
		switch {
		case len(kind) > 40:
			return invalid(id, "kind is not an agent")
		case model != "" && kind == "":
			return invalid(id, "a model is the model of an agent: give the agent too")
		case badNamedModel(model) != "":
			return invalid(id, badNamedModel(model))
		case effort != "" && (kind == "" || !agents.ValidEffort(effort)):
			return invalid(id, "effort is an agent's reasoning effort, a word such as high")
		}
		by = append(by, Reviewer{Kind: kind, Model: model, Effort: effort})
	}
	return c.answeredWithin(id, Report{Method: RequestReview, Pane: p.PaneID, Focus: focus, Reviewers: by, Exact: p.Exact}, ReviewAnswerWait)
}

// handleTester takes `nerdr tester`: the agent and model to test with, as
// the user named them, and what to look at most; or a stop.
func handleTester(c *client, id string, p params) []byte {
	focus := strings.TrimSpace(clean.Text(p.Focus))
	kind, model := strings.ToLower(clean.Line(p.Kind)), clean.Line(p.Model)
	switch {
	case len(focus) > codereview.MaxFocus:
		return invalid(id, "focus is too long")
	case len(kind) > 40:
		return invalid(id, "kind is not an agent")
	case model != "" && kind == "":
		return invalid(id, "a model is the model of an agent: give the agent too")
	case badNamedModel(model) != "":
		return invalid(id, badNamedModel(model))
	case p.Stop && (kind != "" || focus != ""):
		return invalid(id, "--stop takes nothing else")
	}
	return c.answeredWithin(id, Report{Method: Tester, Pane: p.PaneID, Kind: kind, Model: model, Focus: focus, Stop: p.Stop}, ReviewAnswerWait)
}

// ReviewAnswerWait is how long a request for a review waits for nerdr's
// answer: nerdr may have to ask an agent for its models first, to find the
// one the user named.
const ReviewAnswerWait = 25 * time.Second

// badNamedModel is why model, a model as the user named it for a review
// ("astra 6.2"), cannot be one, or "": nerdr turns it into the agent's
// own name for it (core's ResolveModel), which goes on the command line.
func badNamedModel(model string) string {
	if len(model) > 100 || strings.HasPrefix(model, "-") {
		return "model is not a model's name"
	}
	return ""
}

func handleMessage(c *client, id string, p params) []byte {
	text := strings.TrimSpace(clean.Text(p.Text))
	switch {
	case p.To < 0:
		return invalid(id, "to is an agent's number, from 1")
	case p.To > 0 && text == "":
		return invalid(id, "the message is empty")
	case len(text) > MaxText:
		return invalid(id, "the message is too long")
	case len(p.Tab) > 200:
		return invalid(id, "tab is not a tab's name")
	}
	return c.answered(id, Report{Method: Message, Pane: p.PaneID, To: p.To, Text: text, Tab: clean.Line(p.Tab)})
}

// badModel is why model, which goes on an agent's command line, is not a
// model's name, or "".
func badModel(model string) string {
	if len(model) > 100 || strings.HasPrefix(model, "-") || strings.ContainsAny(model, " \t") {
		return "model is not a model's name"
	}
	return ""
}

func handleNewAgent(c *client, id string, p params) []byte {
	text, kind, model := strings.TrimSpace(clean.Text(p.Text)), clean.Line(p.Kind), clean.Line(p.Model)
	switch {
	case text == "":
		return invalid(id, "the task is empty")
	case len(text) > MaxText:
		return invalid(id, "the task is too long")
	case len(kind) > 40:
		return invalid(id, "kind is not an agent")
	case badModel(model) != "":
		return invalid(id, badModel(model))
	}
	return c.answered(id, Report{Method: NewAgent, Pane: p.PaneID, Kind: kind, Model: model, Text: text})
}

func handleQuery(c *client, id string, p params) []byte {
	switch p.What {
	case QueryAgents, QueryTabs, QueryRoots, QueryPorts, QueryRepos:
	case QueryReply:
		if p.To < 1 || len(p.Tab) > 200 {
			return invalid(id, "reply takes an agent's number")
		}
	case QueryRead:
		if p.To < 0 || p.Lines < 0 || len(p.Name) > 40 {
			return invalid(id, "read takes an agent's number or a terminal's name")
		}
	default:
		return invalid(id, "what is agents, ports, read, reply, repos, tabs or roots")
	}
	return c.answered(id, Report{Method: Query, Pane: p.PaneID, What: p.What, To: p.To,
		Name: clean.Line(p.Name), Lines: min(p.Lines, 5000), Tab: clean.Line(p.Tab)})
}

func handleTerminal(c *client, id string, p params) []byte {
	cmd := strings.TrimSpace(clean.Text(p.Text))
	switch {
	case cmd == "" && !p.Restart:
		return invalid(id, "the command is empty")
	case len(cmd) > 4<<10:
		return invalid(id, "the command is too long")
	}
	return c.answered(id, Report{Method: Terminal, Pane: p.PaneID, Text: cmd, Name: cut(clean.Line(p.Name), 40), Restart: p.Restart})
}

func handleClose(c *client, id string, p params) []byte {
	if p.To < 0 || (p.To == 0) == (p.Name == "") || len(p.Name) > 40 {
		return invalid(id, "close takes an agent's number or a terminal's name")
	}
	return c.answered(id, Report{Method: Close, Pane: p.PaneID, To: p.To, Name: clean.Line(p.Name)})
}

func handleNewTab(c *client, id string, p params) []byte {
	text := strings.TrimSpace(clean.Text(p.Text))
	branch, kind, model, repo := clean.Line(p.Branch), clean.Line(p.Kind), clean.Line(p.Model), clean.Line(p.Repo)
	switch {
	case text == "":
		return invalid(id, "the task is empty")
	case len(text) > MaxText:
		return invalid(id, "the task is too long")
	case branch == "" || len(branch) > 200:
		return invalid(id, "a branch is needed")
	case len(kind) > 40 || len(repo) > 200:
		return invalid(id, "kind or repo is too long")
	case badModel(model) != "":
		return invalid(id, badModel(model))
	}
	return c.answered(id, Report{Method: NewTab, Pane: p.PaneID, Text: text, Branch: branch,
		Kind: kind, Model: model, Repo: repo})
}

// MaxRepos is the most repositories one Repos report asks for.
const MaxRepos = 8

// repoNames are names, each once, or why they are not the names of one to
// MaxRepos repositories as nerdr lists them: never paths.
func repoNames(names []string) (out []string, why string) {
	if len(names) == 0 || len(names) > MaxRepos {
		return nil, fmt.Sprintf("repos is one to %d repositories, by name", MaxRepos)
	}
	for _, r := range names {
		name := clean.Line(r)
		if name == "" || name != r || len(name) > 200 || strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
			return nil, "a repository is named as nerdr repo list names it, not by its path"
		}
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out, ""
}

// handleRepos takes the names of the repositories to add.
func handleRepos(c *client, id string, p params) []byte {
	names, why := repoNames(p.Repos)
	if why != "" {
		return invalid(id, why)
	}
	return c.answered(id, Report{Method: Repos, Pane: p.PaneID, Repos: names, NoAsk: p.NoAsk})
}

func handleSchedule(c *client, id string, p params) []byte {
	r := Report{Method: Schedule, Pane: p.PaneID, What: p.What, Name: clean.Line(p.Name)}
	if len(r.Name) > 200 {
		return invalid(id, "the name is too long")
	}
	switch p.What {
	case ScheduleList:
	case ScheduleRemove, SchedulePause, ScheduleResume, ScheduleRun:
		if r.Name == "" {
			return invalid(id, "name is the schedule's id")
		}
	case ScheduleAdd:
		r.Text, r.When = strings.TrimSpace(clean.Text(p.Text)), clean.Line(p.When)
		r.Kind, r.Model, r.Effort = clean.Line(p.Kind), clean.Line(p.Model), strings.ToLower(clean.Line(p.Effort))
		switch {
		case r.Text == "":
			return invalid(id, "the task is empty")
		case len(r.Text) > MaxText:
			return invalid(id, "the task is too long")
		case r.When == "" || len(r.When) > 200:
			return invalid(id, "when is the days and the time to run at")
		case len(r.Kind) > 40:
			return invalid(id, "kind is not an agent")
		case badModel(r.Model) != "":
			return invalid(id, badModel(r.Model))
		case r.Effort != "" && !agents.ValidEffort(r.Effort):
			return invalid(id, "effort is not a reasoning effort, such as high")
		}
		if len(p.Repos) > 0 {
			names, why := repoNames(p.Repos)
			if why != "" {
				return invalid(id, why)
			}
			r.Repos = names
		}
	default:
		return invalid(id, "what is add, list, pause, remove, resume or run")
	}
	return c.answered(id, r)
}

func handleStatus(c *client, id string, p params) []byte {
	text := strings.Join(strings.Fields(clean.Text(p.Text)), " ")
	switch {
	case len(text) > MaxStatus:
		return invalid(id, fmt.Sprintf("the status is %d bytes; keep it under %d, a line saying where the work stands", len(text), MaxStatus))
	case p.Clear && text != "":
		return invalid(id, "clear takes no text")
	}
	return c.answered(id, Report{Method: Status, Pane: p.PaneID, Text: text, Clear: p.Clear})
}

func handlePlugin(c *client, id string, p params) []byte {
	r := Report{Method: Plugin, Pane: p.PaneID, What: p.What}
	switch p.What {
	case PluginCheck:
		switch {
		case len(p.Text) != 64 || strings.Trim(p.Text, "0123456789abcdef") != "":
			return invalid(id, "text is the plugin's key")
		case p.Name == "" || len(p.Name) > 4<<10:
			return invalid(id, "name is the plugin's folder")
		}
		r.Name, r.Text = clean.Line(p.Name), p.Text
	case PluginRun:
		if p.Name == "" || len(p.Name) > 200 || len(p.Dir) > 4<<10 {
			return invalid(id, "name is the plugin's, dir the folder to run it in")
		}
		r.Name, r.Values, r.Dir = p.Name, p.Values, p.Dir
		return c.answeredWithin(id, r, PluginAskWait)
	case PluginRead:
		if len(p.Run) != 16 || strings.Trim(p.Run, "0123456789abcdef") != "" || p.Offset < 0 {
			return invalid(id, "run is the run's id, offset how much of it was read")
		}
		r.Run, r.Offset = p.Run, p.Offset
	case PluginStop:
		if p.Run == "" && p.Name == "" || len(p.Run) > 64 || len(p.Name) > 200 {
			return invalid(id, "run is the run's id, or name the plugin's")
		}
		r.Run, r.Name = p.Run, clean.Line(p.Name)
	default:
		return invalid(id, "what is check, run, read or stop")
	}
	return c.answered(id, r)
}

func handleUsage(c *client, id string, p params) []byte {
	if p.Limits == nil {
		return invalid(id, "limits are missing")
	}
	c.send(Report{Method: Usage, Pane: p.PaneID, Limits: p.Limits.Checked()})
	return okResponse(id)
}

// handleReport is for herdr's own reports: the agent's state, its
// conversation, its release, and metadata, which is taken but not passed
// on (presentation only; nerdr draws its own).
func handleReport(method string) handler {
	return func(c *client, id string, p params) []byte {
		if len(p.Source) > MaxSource {
			return invalid(id, "source is too long")
		}
		if method == ReportAgent {
			switch p.State {
			case "idle", "working", "blocked", "unknown":
			default:
				return invalid(id, "state must be idle, working, blocked or unknown")
			}
		}
		if p.AgentSessionID != "" && !agents.ValidSessionID(p.AgentSessionID) {
			// It goes on the agent's command line when the tab is restarted.
			return invalid(id, "agent_session_id is not a conversation id")
		}
		if p.ResumeArgv != nil {
			// The words go on the agent's command line when the tab is
			// resumed, after its own command: see agents.ResumeReported.
			if err := agents.ValidResumeArgv(p.ResumeArgv); err != nil {
				return errorResponse(id, "invalid_resume_argv", err.Error())
			}
		}
		if method == ReportMetadata {
			return okResponse(id)
		}
		if len(p.Message) > maxMessage {
			p.Message = p.Message[:maxMessage]
		}
		r := Report{
			Method: method, Pane: p.PaneID, Source: clean.Line(p.Source), Agent: clean.Line(p.Agent),
			State: p.State, Message: clean.Text(p.Message),
			SessionID: p.AgentSessionID, SessionPath: p.AgentSessionPath,
			SessionSource: p.SessionSource, ResumeArgv: p.ResumeArgv,
			Background: p.Background && p.State == "working",
		}
		if r.Background && p.Processes > 0 {
			r.Processes = p.Processes
		}
		if p.State == "working" && (p.Preparing == PrepSpinoff || p.Preparing == PrepReview) {
			r.Preparing = p.Preparing
		}
		if p.Seq != nil {
			r.Seq = *p.Seq
		}
		c.send(r)
		return okResponse(id)
	}
}

func cut(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// answered sends r to nerdr and waits for its answer, which is the
// response to request id.
func (c *client) answered(id string, r Report) []byte {
	return c.answeredWithin(id, r, answerWait)
}

// answeredWithin is answered, waiting as long as wait.
func (c *client) answeredWithin(id string, r Report, wait time.Duration) []byte {
	reply := make(chan Answer, 1)
	r.Reply, r.Deadline = reply, time.Now().Add(wait)
	c.send(r)
	select {
	case a := <-reply:
		if a.Err != "" {
			return errorResponse(id, "refused", a.Err)
		}
		return result(id, map[string]any{"type": "ok", "text": a.Text})
	case <-time.After(wait):
		return errorResponse(id, "no_answer", "nerdr did not answer in time, being busy: what you asked may still be done. "+
			"Check with nerdr agents or nerdr tabs before asking again")
	}
}

func result(id string, v any) []byte {
	b, _ := json.Marshal(map[string]any{"id": id, "result": v})
	return b
}

func errorResponse(id, code, msg string) []byte {
	b, _ := json.Marshal(map[string]any{"id": id, "error": map[string]string{"code": code, "message": msg}})
	return b
}

// Send makes one request on the socket at path and returns the error the
// other end answered with, if any.
func Send(path, method string, p map[string]any) error {
	_, err := Request(path, method, p)
	return err
}

// Request is Send, also returning the text the answer had for the agent,
// if any.
func Request(path, method string, p map[string]any) (string, error) {
	return RequestWithin(path, method, p, answerWait)
}

// RequestWithin is Request for an answer nerdr may take as long as wait
// to give.
func RequestWithin(path, method string, p map[string]any, wait time.Duration) (string, error) {
	return roundTrip(path, method, p, 2*time.Second, wait+5*time.Second)
}

// RequestBefore is Request giving up at deadline, which bounds connecting
// as well as the answer: a timeout error once it has passed.
func RequestBefore(path, method string, p map[string]any, deadline time.Time) (string, error) {
	left := time.Until(deadline)
	if left <= 0 {
		return "", os.ErrDeadlineExceeded
	}
	return roundTrip(path, method, p, min(2*time.Second, left), min(answerWait+5*time.Second, left))
}

// SendReport is Send for what an agent's hook reports: what it is doing, its
// conversation. nerdr answers those at once, with nothing the hook uses,
// and takes the report as soon as it is written; a hook waits only
// reportDial to connect and reportWait in all. An agent waits for its
// hooks, and one waiting longer for a core that hangs would hang too.
func SendReport(path, method string, p map[string]any) error {
	_, err := roundTrip(path, method, p, reportDial, reportWait)
	return err
}

// reportDial and reportWait are how long SendReport waits, to connect and in
// all.
var (
	reportDial = time.Second
	reportWait = 2 * time.Second
)

// roundTrip makes one request on the socket at path, waiting dial to
// connect and wait in all.
func roundTrip(path, method string, p map[string]any, dial, wait time.Duration) (string, error) {
	start := time.Now()
	c, err := net.DialTimeout("unix", path, dial)
	if err != nil {
		return "", err
	}
	defer c.Close()
	_ = c.SetDeadline(start.Add(wait))
	line, _ := json.Marshal(map[string]any{
		"id": "nerdr:" + strconv.FormatInt(time.Now().UnixNano(), 10), "method": method, "params": p,
	})
	if _, err := c.Write(append(line, '\n')); err != nil {
		return "", err
	}
	resp, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil {
		return "", err
	}
	var r struct {
		Result struct {
			Text string `json:"text"`
		} `json:"result"`
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(resp, &r); err != nil {
		return "", errors.New("could not read the answer")
	}
	if r.Error != nil {
		return "", fmt.Errorf("%s: %s", r.Error.Code, r.Error.Message)
	}
	return r.Result.Text, nil
}
