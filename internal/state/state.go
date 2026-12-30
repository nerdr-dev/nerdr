// Package state saves which tabs are open, so nerdr can be started again
// after a restart and carry on where it was: the same tabs, in the same
// worktrees, each agent resuming its conversation.
package state

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/codereview"
	"github.com/nerdr-dev/nerdr/internal/denied"
	"github.com/nerdr-dev/nerdr/internal/schedule"
	"github.com/nerdr-dev/nerdr/internal/spinoff"
	"github.com/nerdr-dev/nerdr/internal/statedir"
	"github.com/nerdr-dev/nerdr/internal/workspace"
)

// Tab is what is remembered about one tab.
type Tab struct {
	ID    string      `json:"id"`
	Name  string      `json:"name"`
	Dir   string      `json:"dir"`
	Agent agents.Kind `json:"agent"`
	// Model is the model the agent was started with in place of the
	// config's, by the agent that started it (`nerdr agent --model`).
	Model string `json:"model,omitempty"`
	// Effort is the reasoning effort it was started with in place of its
	// own, by a scheduled task or an alias (config.Alias).
	Effort    string `json:"effort,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	// ResumeArgv is the command the agent's herdr integration said
	// reopens its conversation; see agents.ResumeReported.
	ResumeArgv []string `json:"resume_argv,omitempty"`
	// Sessions is the conversation each other agent the tab has run was
	// in, so switching back to one continues where it left off.
	// An empty value records a previous visit by an agent such as Codex
	// that resumes the directory's last conversation without an explicit id.
	Sessions  map[agents.Kind]string `json:"sessions,omitempty"`
	Worktrees []workspace.Worktree   `json:"worktrees"`
	// Group is the name given to the group of a tab spanning several
	// repositories; empty for the default, multi.
	Group string `json:"group,omitempty"`
	// Messages are what the user has written for the agent, in order. An
	// auto one is typed in the next time the agent is idle; the others
	// wait until the user puts them in.
	Messages []Message `json:"messages,omitempty"`
	// Inactive are messages for an agent of the tab whose pane has since
	// been closed, each marked with its number (Message.Gone). They are
	// never typed in: they wait for the user to give them to another
	// agent, or delete them.
	Inactive []Message `json:"inactive,omitempty"`
	// Queue is how sessions from before Messages kept them, all auto. It
	// is only read: TakeQueue moves it into Messages.
	Queue []string `json:"queue,omitempty"`
	// Goal is the first task the tab's agent was given, Last the last
	// thing the user sent it, and Note what the user wrote to themselves
	// about the tab; shown above the agent.
	Goal string `json:"goal,omitempty"`
	Last string `json:"last,omitempty"`
	Note string `json:"note,omitempty"`
	// Prompts are the latest things the user sent the agent, the oldest
	// first, Last among them: for the panel, when Last is only "yes", and
	// the list of them (a h).
	Prompts []Prompt `json:"prompts,omitempty"`
	// Recap is Claude's last summary of where the tab's work stands, from
	// its conversation log, and RecapAt when it wrote it; shown above the
	// agent in Last's place while nothing has been sent since.
	Recap   string    `json:"recap,omitempty"`
	RecapAt time.Time `json:"recap_at,omitempty"`
	// Status is where the tab's work stands, in the agent's own words
	// (`nerdr status`), StatusBy the number of the agent of the tab that
	// set it and StatusAt when; shown above the agent.
	Status   string    `json:"status,omitempty"`
	StatusBy int       `json:"status_by,omitempty"`
	StatusAt time.Time `json:"status_at,omitempty"`
	// LastActive is when the agent last worked, or the tab was made, for
	// marking tabs gone cold.
	LastActive time.Time `json:"last_active,omitempty"`
	// Woken is set when the agent, asleep, is started again because its tab
	// is visited, until it works on something: meanwhile it still shows as
	// asleep while idle, lest passing a tab hide that it has not been used
	// for long.
	Woken bool `json:"woken,omitempty"`
	// Spinoff is the parts of its work the agent has asked to have split
	// off into new tabs, while the user has not been through them all.
	Spinoff *spinoff.Pending `json:"spinoff,omitempty"`
	// SpinoffReport is what became of those parts once the user has been
	// through them all, kept until the agents of the tabs made have taken
	// their prompts up, when the agent that sent them is told.
	SpinoffReport []spinoff.Outcome `json:"spinoff_report,omitempty"`
	// SpinoffAwaits is set on a tab made for a part whose prompt the agent
	// that split it off has not sent yet, until it does.
	SpinoffAwaits *spinoff.Awaited `json:"spinoff_awaits,omitempty"`
	// Reviewed is the worktree as its last code review saw it, so the same
	// work is not reviewed again; ReviewBrief how that review ended, for
	// the panel above the agent.
	Reviewed    string `json:"reviewed,omitempty"`
	ReviewBrief string `json:"review_brief,omitempty"`
	// ReviewApproved is set when that review ended with every reviewer
	// approving.
	ReviewApproved bool `json:"review_approved,omitempty"`
	// FindingsSent is set while the agent works on the findings of a
	// review that has ended; the brief goes when its turn on them does.
	FindingsSent bool `json:"findings_sent,omitempty"`
	// ReviewDone is a review that has ended a round and is still to be told
	// of, the next time the tab is the one shown.
	ReviewDone *ReviewDone `json:"review_done,omitempty"`
	// AskedRounds is how many rounds of reviews the agent asked for have
	// gone by in a row, each ending in findings, with no other prompt
	// taken since, or the rounds of another review that went to its last;
	// see core's startReview, onReady, AfterTurn and NotePrompt.
	AskedRounds int `json:"asked_rounds,omitempty"`
	// RemarksLeft is set once a review has approved with remarks, until
	// another prompt is taken: what the agent changes for them is not
	// reviewed by itself.
	RemarksLeft bool `json:"remarks_left,omitempty"`
	// Draft is the id in the holder of the agent's program while a text
	// nerdr put in to it without enter may still be in its input box; see
	// core's draft.
	Draft string `json:"draft,omitempty"`
	// Keys are the NERDR_TAB values the tab's programs have run with, its
	// agents', reviewers' and terminals', each by its tabprocs.Mark: what
	// tells the programs they left running, after a restart too. The value
	// itself is the agent's secret, and is kept nowhere.
	Keys []string `json:"keys,omitempty"`
	// Agents are the agents working beside the tab's own in its worktree,
	// each in a pane of its own, to be resumed with it.
	Agents []Tab `json:"agents,omitempty"`
	// Review is the code review of the agent's work going on, kept only
	// while nerdr runs over a holder: its reviewers run on there, for a
	// core started after a crash to take up.
	Review *Review `json:"review,omitempty"`
	// Num is the agent's number among the tab's agents, which names it in
	// the row of panes and to the others: `nerdr send 2` reaches number 2.
	Num int `json:"num,omitempty"`
	// StartedBy is the ID of the agent that started this one beside it
	// (`nerdr agent`), told when it is closed or stops; "" for one the
	// user started.
	StartedBy string `json:"started_by,omitempty"`
	// Tester is set on the agent beside the tab's own that has taken over
	// its testing (nerdr tester, or the tester button): the others in the
	// tab leave the tests to it while it runs. At most one in a tab.
	Tester bool `json:"tester,omitempty"`
	// TesterTree is, on the tester, the worktree as it last looked at it
	// (git.WorkTree, one tree for each of the tab's worktrees): what it is
	// told has changed since, when the other agents change it.
	TesterTree string `json:"tester_tree,omitempty"`
	// TesterTold is set, on the tab's first agent, while the tab's agents
	// have been told a tester runs, and not yet that it stopped: told
	// once, across restarts and moves.
	TesterTold bool `json:"tester_told,omitempty"`
	// Sandboxed is set once any agent in the tab's worktree has run in a
	// sandbox, so git commit and push know not to run hooks on its files.
	Sandboxed bool `json:"sandboxed,omitempty"`
	// Linked are the IDs of the tabs this one made, or was made by, with a
	// spinoff or nerdr tab new, in its repositories or others: their agents
	// and this tab's can send each other messages (nerdr send --tab). Kept
	// on the tab's first agent only.
	Linked []string `json:"linked,omitempty"`
	// Ports is the range of ports the tab was given, kept for as long as
	// it is open, on the machine it runs on; see workspace.Ports.
	Ports workspace.Ports `json:"ports,omitzero"`
	// Past are the conversations of the tab's agents that are over: those
	// of agents since closed, reviewers too, and ones left for another
	// (/clear, a fresh start). The bottom bar counts their tokens with the
	// rest. Kept on the tab's first agent only.
	Past []PastSession `json:"past,omitempty"`
}

// PastSession is a conversation an agent of a tab had, and is over.
type PastSession struct {
	Agent     agents.Kind `json:"agent"`
	SessionID string      `json:"session_id,omitempty"`
	// Tokens are what it had used when it ended, when that was known, for
	// when its log cannot be read any more.
	Tokens *agents.Tokens `json:"tokens,omitempty"`
}

// Prompt is one thing the user sent a tab's agent, and when.
type Prompt struct {
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

// Message is one message for a tab's agent.
type Message struct {
	Text string `json:"text"`
	// Auto is set when it is to be typed in by itself, the next time the
	// agent is idle.
	Auto bool `json:"auto,omitempty"`
	// From is the number of the agent of the tab that sent it, 0 for one
	// that came from elsewhere: `nerdr send --wait` takes the answer it
	// waits for out of the list by it.
	From int `json:"from,omitempty"`
	// FromTab is the ID of the linked tab whose agent From sent it, ""
	// for one from an agent of the same tab.
	FromTab string `json:"from_tab,omitempty"`
	// Sandboxed is set on a message an agent in a sandbox wrote. An agent
	// started outside one does not have it typed in: it waits for the user.
	Sandboxed bool `json:"sandboxed,omitempty"`
	// Part is, on the prompt of a part split off that came after the part's
	// tab was made, the part's id: until it is taken up, the tab's agent
	// has not started on the part, whatever else it does.
	Part string `json:"part,omitempty"`
	// Gone is the number of the agent it was for, on one of a tab's
	// Inactive: that agent's pane was closed before it was sent.
	Gone int `json:"gone,omitempty"`
	// Origin says, for a message nerdr wrote by itself for an [auto]
	// event, what it is about ("fix #12's failing CI"); F3 and the tab's
	// panel show it, and the history tells when it is sent.
	Origin string `json:"origin,omitempty"`
	// AutoKey and AutoEvent are the pull request (as PRWatch.Known has it)
	// and the [auto] event of a message nerdr wrote by itself, while it is
	// nerdr's to send: what it replaces, and what is looked at again before
	// it goes. Ticking or editing it in F3 makes it the user's, and clears
	// them.
	AutoKey   string `json:"auto_key,omitempty"`
	AutoEvent string `json:"auto_event,omitempty"`
	// AutoHead is the pull request's head commit it was written for: once
	// that head no longer fails, or conflicts, it is taken back.
	AutoHead string `json:"auto_head,omitempty"`
	// By is who wrote it: ByUser, or the sender as F3 names it, one of the
	// other By constants or such as "agent 2 (codex)". "" on one kept by a
	// nerdr before it was noted; see Sender.
	By string `json:"by,omitempty"`
	// Why is why one not the user's own waits for them, when that is not
	// seen from the rest of it; it means nothing while Auto is set.
	Why string `json:"why,omitempty"`
}

// Who a message is by, in Message.By.
const (
	ByUser    = "user"
	ByReview  = "code review"
	ByNerdr   = "nerdr"
	BySpinoff = "spin-off"
	ByHandoff = "handoff"
	ByAPI     = "the API"
)

// Sender is who wrote the message, as By says it; for one from before By
// was kept, as well as the rest of it tells.
func (msg Message) Sender() string {
	switch {
	case msg.By != "":
		return msg.By
	case codereview.IsFixPrompt(msg.Text):
		return ByReview
	case msg.From != 0:
		return "agent " + strconv.Itoa(msg.From)
	case msg.Part != "":
		return BySpinoff
	case msg.Origin != "", strings.HasPrefix(msg.Text, "nerdr: "):
		return ByNerdr
	}
	if p := oldPlugin.FindStringSubmatch(msg.Text); p != nil {
		return "plugin " + p[1] + p[2]
	}
	switch {
	case strings.Contains(msg.Text, "\n\n---\nThis tab was split off from the tab "):
		return BySpinoff
	case oldNote.MatchString(msg.Text):
		return ByNerdr
	case msg.Sandboxed, strings.HasPrefix(msg.Text, "Task from agent "), strings.HasPrefix(msg.Text, "Message from agent "):
		return "an agent"
	}
	return ByUser
}

// What nerdr wrote for an agent with no "nerdr: " before it, while By was
// not kept: of a plugin, by its name, and of the rest.
var (
	oldPlugin = regexp.MustCompile(`^(?:The plugin (.+?), which you started \(run [^)\n]*\), (?:printed:|no longer watches: )` +
		`|The user (?:said no|has now said yes) to your run of the plugin (.+?)\. (?:Do not run it again|Run it again))`)
	oldNote = regexp.MustCompile(`^(?:Agent \d+ \([^)\n]*\), which you started in this nerdr tab, ` +
		`|nerdr could not (?:add .+ to this tab: |make the tab you asked for: |start the tab you asked for: )` +
		`|The user said no to adding .+ to this tab\. Do not ask for it again)`)
)

// Mine reports whether the user wrote the message.
func (msg Message) Mine() bool { return msg.Sender() == ByUser }

// ReviewDone is a review that has ended a round with its findings in the
// tab's messages, for the user to send, or approved with none: Msg is then
// empty.
type ReviewDone struct {
	Brief string  `json:"brief"`
	Msg   Message `json:"msg,omitzero"`
	// Approved is set when the review ended in approval; Says is what each
	// reviewer said of the work, for the dialog.
	Approved bool         `json:"approved,omitempty"`
	Says     []ReviewSaid `json:"says,omitempty"`
}

// ReviewSaid is a reviewer's conclusion, as the dialog shows it.
type ReviewSaid struct {
	Agent    string `json:"agent"`
	Brief    string `json:"brief"`
	Summary  string `json:"summary,omitempty"`
	Approved bool   `json:"approved,omitempty"`
}

// TakeQueue moves a queue kept the old way into Messages, as auto ones
// after any already there.
func (t *Tab) TakeQueue() {
	for _, q := range t.Queue {
		t.Messages = append(t.Messages, Message{Text: q, Auto: true})
	}
	t.Queue = nil
}

// Session is everything saved for one start folder.
type Session struct {
	Root   string `json:"root"`
	Active int    `json:"active"`
	Tabs   []Tab  `json:"tabs"`
	// Split is the id of the tab shown beside the active one, and
	// SplitLeft whether it is on the left.
	Split     string `json:"split,omitempty"`
	SplitLeft bool   `json:"split_left,omitempty"`
	// PRs is what nerdr last knew of your pull requests, so what happened
	// to them while it was not running is told at the next start.
	PRs *PRWatch `json:"prs,omitempty"`
	// Issues is the same for the issues assigned to you.
	Issues *IssueWatch `json:"issues,omitempty"`
	// Schedules are the tasks nerdr starts by itself at set times.
	Schedules []schedule.Schedule `json:"schedules,omitempty"`
	// ScheduleRuns are the runs of them whose tabs were being made.
	ScheduleRuns []schedule.Run `json:"schedule_runs,omitempty"`
	// GroupNames is the group name given to each folder of worktrees in
	// several repositories, by folder: a tab opened on it again goes in
	// the same group.
	GroupNames map[string]string `json:"group_names,omitempty"`
	// SandboxedDirs are the worktree folders where an agent has run in a
	// sandbox, kept when a tab is closed so reopening the worktree still
	// skips git hooks on its files.
	// SandboxHistoryVersion distinguishes legacy directory-only history from
	// sessions that explicitly track repository history, even when empty.
	SandboxHistoryVersion int             `json:"sandbox_history_version,omitempty"`
	SandboxedDirs         map[string]bool `json:"sandboxed_dirs,omitempty"`
	SandboxedRepos        map[string]bool `json:"sandboxed_repos,omitempty"`
	// SandboxSources is, for a repository of SandboxedRepos, where its
	// history is from, to tell the user: the tab or folder an agent ran in
	// a sandbox in.
	SandboxSources map[string]string `json:"sandbox_sources,omitempty"`
	// SideWidth is the columns the sidebar was dragged to, its frames
	// included; 0 leaves it as wide as its names need.
	SideWidth int `json:"side_width,omitempty"`
}

// PRWatch is how your pull requests stood at the last look, and the news
// of them not seen yet.
type PRWatch struct {
	Known map[string]PRSeen `json:"known,omitempty"` // by repository path and number
	// Repos are the repositories that have answered once: only after that
	// is a change news.
	Repos []string `json:"repos,omitempty"`
	News  []PRNews `json:"news,omitempty"`
	// Auto is what the [auto] settings have done for each pull request,
	// by the key Known has, and event ("ci_failed" and the others).
	Auto map[string]map[string]AutoTry `json:"auto,omitempty"`
}

// AutoTry is how far one [auto] event has got with one pull request.
type AutoTry struct {
	// Want is the head commit the event waits on, for checks that have
	// come to fail on it while others are still running.
	Want string `json:"want,omitempty"`
	// Done is what it was last acted on for: the head commit of the
	// failing checks or the conflict, the time of the latest review. The
	// same is not acted on again.
	Done string `json:"done,omitempty"`
	// Tries is how many times in a row it was sent by itself, without
	// being cleared up between.
	Tries int `json:"tries,omitempty"`
	// Retries is how many times in a row reading the pull request for it
	// failed; it is tried again at the next look, up to a few times.
	Retries int `json:"retries,omitempty"`
	// Job is the reading of the pull request under way for it, if any:
	// the answer of an earlier one, come late, is dropped.
	Job int64 `json:"job,omitempty"`
}

// PRSeen is how one pull request stood.
type PRSeen struct {
	Repo string `json:"repo"`
	// Failing is the checks failing, as "<head commit>/<name>": the same
	// check failing again after a push is news.
	Failing map[string]bool `json:"failing,omitempty"`
	// Reviews is each reviewer's latest review, by reviewer.
	Reviews map[string]ReviewSeen `json:"reviews,omitempty"`
	// Conflicting is set while GitHub says it conflicts with its base.
	Conflicting bool `json:"conflicting,omitempty"`
	// Mergeable is set while GitHub says it does not conflict: neither is
	// while GitHub does not know yet (UNKNOWN).
	Mergeable bool `json:"mergeable,omitempty"`
	// Head is its head commit.
	Head string `json:"head,omitempty"`
}

// ReviewSeen is a review as far as telling of it goes.
type ReviewSeen struct {
	State string    `json:"state"`
	At    time.Time `json:"at"`
}

// PRNews is one thing that happened to a pull request.
type PRNews struct {
	Key    string `json:"key"`  // as in PRWatch.Known
	Repo   string `json:"repo"` // the repository's name
	Number int    `json:"number"`
	What   string `json:"what"`
	// Kind is its service's, as forge.Kind has it: "" for GitHub, as news
	// kept from before there was another has it too.
	Kind string `json:"kind,omitempty"`
	// Tab is the name of the tab working on its branch, if one was.
	Tab string `json:"tab,omitempty"`
	// Checks is the failing checks it tells of, as in PRSeen.Failing: once
	// none of them fails, it is no longer news.
	Checks []string `json:"checks,omitempty"`
}

// IssueWatch is the open issues assigned to you at the last look, and
// those newly assigned not seen yet.
type IssueWatch struct {
	// Known is every issue assigned to you, as "owner/name#number": one
	// not among them at the next look is news.
	Known []string    `json:"known,omitempty"`
	News  []IssueNews `json:"news,omitempty"`
	// Hosts is the hosts Known was learned of: github.com, and GitLab
	// hosts. Kept from before there was another than github.com, it is
	// empty.
	Hosts []string `json:"hosts,omitempty"`
}

// IssueNews is an issue newly assigned to you.
type IssueNews struct {
	Key    string `json:"key"`  // as in IssueWatch.Known
	Repo   string `json:"repo"` // the repository's name
	Number int    `json:"number"`
	Title  string `json:"title"`
}

// Dir is where session files are kept.
func Dir() string {
	return filepath.Join(statedir.Dir(), "sessions")
}

// Path is the session file for a start folder. Each folder has its own, so
// nerdr started in two places keeps two sets of tabs.
func Path(root string) string {
	sum := sha1.Sum([]byte(root))
	name := filepath.Base(root) + "-" + hex.EncodeToString(sum[:4]) + ".json"
	return filepath.Join(Dir(), name)
}

// Load reads the session for root. A missing file gives an empty session.
func Load(root string) (Session, error) {
	s := Session{Root: root}
	data, err := os.ReadFile(Path(root))
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		// The next save would write over the file and lose every tab and
		// conversation in it: keep it beside, for the user to look at.
		kept, kerr := preserve(Path(root), data)
		if kerr != nil {
			return Session{Root: root}, fmt.Errorf("%w (and could not keep a copy: %v)", err, kerr)
		}
		return Session{Root: root}, fmt.Errorf("%w; the file is kept as %s", err, kept)
	}
	return s, nil
}

// preserve writes data, a session file that could not be read, beside it
// under a name of its own.
func preserve(p string, data []byte) (string, error) {
	kept := strings.TrimSuffix(p, ".json") + ".broken-" + time.Now().Format("20060102-150405") + ".json"
	if err := denied.Err(os.WriteFile(kept, data, 0o600)); err != nil {
		return "", err
	}
	return kept, nil
}

// Snapshots of each session are kept as they were before a save, at most
// one every snapshotEvery and the newest keepSnapshots of them, so tabs
// closed by mistake — or a session file broken some other way — can be got
// back by copying one over the session file while nerdr is not running.
const (
	snapshotEvery = 15 * time.Minute
	keepSnapshots = 20
)

// SnapshotDir is where the snapshots are kept.
func SnapshotDir() string { return filepath.Join(Dir(), "snapshots") }

// snapshot copies the session file at p, as it is before being replaced,
// if the newest snapshot of it is old enough.
func snapshot(p string) error {
	data, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	dir := SnapshotDir()
	base := strings.TrimSuffix(filepath.Base(p), ".json")
	old, _ := filepath.Glob(filepath.Join(dir, base+"@*.json"))
	sort.Strings(old) // the names sort by time
	if n := len(old); n > 0 {
		if st, err := os.Stat(old[n-1]); err == nil && time.Since(st.ModTime()) < snapshotEvery {
			return nil
		}
		if last, err := os.ReadFile(old[n-1]); err == nil && string(last) == string(data) {
			return nil
		}
	}
	if err := denied.Err(os.MkdirAll(dir, 0o700)); err != nil {
		return err
	}
	name := filepath.Join(dir, base+"@"+time.Now().Format("20060102-150405")+".json")
	if err := denied.Err(os.WriteFile(name, data, 0o600)); err != nil {
		return err
	}
	old = append(old, name)
	for len(old) > keepSnapshots {
		_ = os.Remove(old[0])
		old = old[1:]
	}
	return nil
}

// Save writes the session atomically, so a crash mid-write cannot leave a
// file that loses every tab.
func Save(s Session) error {
	if err := denied.Err(os.MkdirAll(Dir(), 0o755)); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	p := Path(s.Root)
	// A snapshot that cannot be made must not stop the session being
	// saved: that is what matters now.
	_ = snapshot(p)
	// The session holds the agents' session ids and what was said to
	// them: for this user only, as the snapshots are. A tmp left by a
	// crash is removed first, since WriteFile keeps an existing file's mode.
	tmp := p + ".tmp"
	_ = os.Remove(tmp)
	// Not synced to disk first: that costs ten times the save, on the
	// screen's time, at every tab switched to. A crash that loses it has
	// the snapshots to go back to.
	if err := denied.Err(os.WriteFile(tmp, data, 0o600)); err != nil {
		return err
	}
	return denied.Err(os.Rename(tmp, p))
}

// ErrLocked is returned by Lock when another nerdr has the folder's session.
var ErrLocked = errors.New("locked")

// Lock claims root's session for this process until release is called or
// the process ends. Two nerdrs in one folder would resume the same
// conversations in two places and overwrite each other's session file.
func Lock(root string) (release func(), err error) {
	if err := denied.Err(os.MkdirAll(Dir(), 0o755)); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(Path(root)+".lock", os.O_CREATE|os.O_RDWR, 0o644)
	if denied.Err(err) != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("nerdr is already running in %s: %w", root, ErrLocked)
		}
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}

// Review is a code review going on, as core.ReviewRun has it.
type Review struct {
	ID       string       `json:"id"`
	Phase    int          `json:"phase"`
	Round    int          `json:"round"`
	Rounds   int          `json:"rounds"`
	Asked    bool         `json:"asked,omitempty"`
	Other    bool         `json:"other,omitempty"`
	Base     string       `json:"base,omitempty"`
	Focus    string       `json:"focus,omitempty"`
	Tree     string       `json:"tree,omitempty"`
	FixMsg   Message      `json:"fix_msg,omitempty"`
	Brief    string       `json:"brief,omitempty"`
	Approved []string     `json:"approved,omitempty"`
	Seats    []ReviewSeat `json:"seats"`
}

// ReviewSeat is a reviewer in a Review: the agent, and the review it sent
// this round, if it has.
type ReviewSeat struct {
	Agent  Tab                `json:"agent"`
	Result *codereview.Result `json:"result,omitempty"`
}
