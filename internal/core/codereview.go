package core

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/codereview"
	"github.com/nerdr-dev/nerdr/internal/config"
	"github.com/nerdr-dev/nerdr/internal/git"
	"github.com/nerdr-dev/nerdr/internal/hooks"
	"github.com/nerdr-dev/nerdr/internal/state"
	"github.com/nerdr-dev/nerdr/internal/tester"
)

// Live reports whether t is still an agent nerdr runs: a tab open in the
// tab row, an agent in one of its panes, or the reviewer of one of those.
func (m *Core) Live(t *Tab) bool {
	switch {
	case t.ReviewOf != nil:
		return t.ReviewOf.SeatOf(t) != nil && m.Live(t.ReviewOf)
	case t.PartOf != nil:
		return t.PaneOf() != nil && m.TabIndex(t.PartOf) >= 0
	}
	return m.TabIndex(t) >= 0
}

// ReviewKind is the agent that reviews t's work: the config's, or with
// "other", another kind than t's that is installed — codex for claude and
// claude for the rest, where they are — or t's own when there is no other.
func (m *Core) ReviewKind(t *Tab) agents.Kind {
	return m.otherKind(t, m.Cfg.Review.Agent, m.Confined(hooks.Report{}, t))
}

// otherKind is the agent set for a second look at t's work, as [review]
// and [tester] set it: kind, unless it is "other", or not sandboxed when
// confined; otherwise another kind than t's that is installed, or t's own
// when there is no other.
func (m *Core) otherKind(t *Tab, kind string, confined bool) agents.Kind {
	avail := m.Available()
	if by, err := m.configAgent(kind); err == nil && by.Kind != "" {
		if !confined || m.SandboxedKind(by.Kind) {
			return by.Kind
		}
	}
	prefer := []agents.Kind{agents.Claude, agents.Codex}
	if t.Agent == agents.Claude {
		prefer = []agents.Kind{agents.Codex}
	}
	for _, k := range prefer {
		if k != t.Agent && Contains(avail, k) && (!confined || m.SandboxedKind(k)) {
			return k
		}
	}
	for _, k := range avail {
		if k != t.Agent && (!confined || m.SandboxedKind(k)) {
			return k
		}
	}
	return t.Agent
}

func Contains(ks []agents.Kind, k agents.Kind) bool {
	for _, x := range ks {
		if x == k {
			return true
		}
	}
	return false
}

// TreeMsg is the worktree as it is now, looked at for a review.
type TreeMsg struct {
	T    *Tab
	Tree string
	// Changed is whether the work differs from the branch's base at all.
	Changed bool
	Base    string
	Err     error
	// Why is what the look was for.
	Why TreeWhy
	// By is the reviewer asked for, for a review started by hand.
	By Reviewer
}

type TreeWhy int

const (
	TreeAuto  TreeWhy = iota // a turn ended: start a review if it is due
	TreeHand                 // the user asked for a review
	TreeFixed                // the agent worked on the findings: look again
	TreePane                 // a review pane opened: say if there is nothing to review
)

// ReviewerNames are the agents reviewing t's work, as words.
func (m *Core) ReviewerNames(t *Tab) string {
	var names []string
	for _, s := range t.Review.Seats {
		names = append(names, t.Review.Name(s.R))
	}
	return strings.Join(names, " and ")
}

// Name is reviewer r as words: its kind, with the model it reviews with
// when another reviewer of the kind reviews beside it, to tell them apart.
func (run *ReviewRun) Name(r *Tab) string {
	return seatName(run.Seats, r)
}

func seatName(seats []*Seat, r *Tab) string {
	for _, s := range seats {
		if s.R != r && s.R.Agent == r.Agent {
			return Reviewer{Kind: r.Agent, Model: r.Model, Effort: r.Effort}.String()
		}
	}
	return string(r.Agent)
}

// RoundDone reports whether all of t's reviewers have sent their review.
func (m *Core) RoundDone(t *Tab) bool {
	for _, s := range t.Review.Seats {
		if s.Res == nil {
			return false
		}
	}
	return len(t.Review.Seats) > 0
}

// ReviewSays is what the reviewers at seats said this round.
func ReviewSays(seats []*Seat) []state.ReviewSaid {
	var out []state.ReviewSaid
	for _, s := range seats {
		if s.Res != nil {
			out = append(out, state.ReviewSaid{Agent: seatName(seats, s.R), Brief: s.Res.Brief(), Summary: s.Res.Summary,
				Approved: s.Res.Verdict == codereview.Approve})
		}
	}
	return out
}

// lookAtTree finds out, in the background, how t's worktree stands.
func (m *Core) LookAtTree(t *Tab, why TreeWhy, by Reviewer) Cmd {
	var paths []string
	for _, w := range t.Worktrees {
		paths = append(paths, w.Path)
	}
	if len(paths) == 0 {
		paths = []string{t.Dir}
	}
	name := t.Name
	return func() Event {
		start := time.Now()
		defer func() { Debugf("review %s: worktree looked at in %s", name, time.Since(start).Round(time.Millisecond)) }()
		msg := TreeMsg{T: t, Why: why, By: by}
		var trees []string
		for _, p := range paths {
			tree, err := git.WorkTree(p)
			if err != nil {
				msg.Err = err
				return msg
			}
			trees = append(trees, tree)
			base := git.DetectBase(p)
			if len(paths) == 1 {
				msg.Base = base
			}
			from := "HEAD"
			if base != "" {
				from = git.MergeBase(p, base)
			}
			if git.TreeOf(p, from) != tree {
				msg.Changed = true
			}
		}
		msg.Tree = strings.Join(trees, ",")
		return msg
	}
}

// afterTurn is called when t's agent has finished a turn: a review is
// started if one is due, or one waiting on the agent's fixes goes on.
func (m *Core) AfterTurn(t *Tab) Cmd {
	if t.ReviewOf != nil || t.Handoff != nil || t.Spinoff != nil {
		return nil
	}
	if run := t.Review; run != nil {
		if run.Phase == Fixing && t.FindMessage(run.FixMsg) < 0 {
			t.ReviewLook = true
			return m.LookAtTree(t, TreeFixed, Reviewer{})
		}
		return nil
	}
	if t.NextAuto() >= 0 {
		return nil // more is coming: the review waits for the end of it
	}
	// A tester's tests are reviewed when asked for, not by themselves.
	// Nor are the fixes for a review's last round, or for the remarks of
	// one that approved: reviewed anew from round
	// one, and fixed again, it would never end.
	if t.ReviewAsk == nil && (t.Tester || !m.Cfg.Review.Auto || m.WaitsForReady(t) || m.roundsSpent(t) || t.RemarksLeft) {
		return nil
	}
	t.ReviewLook = true
	return m.LookAtTree(t, TreeAuto, Reviewer{})
}

// waitsForReady reports whether a review of t's work starts by itself only
// once its agent has said the work is ready for one. An agent without the
// skill that tells it how is not waited for: its turns are reviewed as
// with when = "turn".
func (m *Core) WaitsForReady(t *Tab) bool {
	return m.Cfg.Review.When == config.WhenReady && m.SkillOn(t, "nerdr-request-review")
}

// onReady takes an agent's word that its work is ready for a review: one
// starts when its turn ends, with what it asked to have looked at. With
// auto off too: the skill has the agent say so then only when the user
// asked for a review, or said yes to one.
func (m *Core) OnReady(rep hooks.Report) Cmd { return m.onReady(rep, false) }

// readyListed is the models of the kinds a request for a review named
// models for, listed for it: see onReady.
type readyListed struct {
	rep   hooks.Report
	lists []ModelsMsg
}

// ReadyListWait is how long a request for a review waits for the models
// of the kinds it names to be listed, side by side: past it, it goes on
// with those listed, in time to answer the agent before it gives up
// waiting (hooks.ReviewAnswerWait).
var ReadyListWait = hooks.ReviewAnswerWait - 7*time.Second

// readyMargin is how long before the agent stops waiting nerdr stops
// looking for models, to answer it in time.
const readyMargin = 2 * time.Second

// tooLate reports whether the agent that sent rep has stopped waiting
// for nerdr's answer: what it asked for is then not done.
func tooLate(rep hooks.Report) bool {
	return !rep.Deadline.IsZero() && !time.Now().Before(rep.Deadline)
}

// onReady is OnReady; listed is set once the models of the kinds it
// names models for have been asked for, so their names can be resolved
// (ResolveModel). The agent is answered which reviewers review, with
// which models, or why none: a model that could be several.
func (m *Core) onReady(rep hooks.Report, listed bool) Cmd {
	reply := Answerer(rep)
	t := m.AgentByHook(rep.Pane)
	if t == nil || t.ReviewOf != nil {
		reply(hooks.Answer{Err: "this agent is not one nerdr reviews the work of"})
		return nil
	}
	if t.Preparing == hooks.PrepReview {
		t.Preparing = ""
	}
	if tooLate(rep) {
		return nil // the agent was told nerdr did not answer in time
	}
	if t.Review != nil {
		// The review going on looks again when the agent's turn ends.
		reply(hooks.Answer{Text: "A review of your work goes on: it looks again once your turn ends."})
		return nil
	}
	if m.roundsSpent(t) {
		n := t.AskedRoundsNow()
		// Reviewed as many rounds in a row as one review goes: the user
		// decides whether it is looked at again.
		m.Toast(t.Name + ": not reviewed again by itself after " + Plural(n, "round") + " in a row · +review starts another")
		reply(hooks.Answer{Err: "Your work has been reviewed " + Plural(n, "round") +
			" in a row, the most nerdr has it reviewed before the user decides. Do not ask again: " +
			"tell the user what you changed since the last review and what is left, and finish your turn."})
		return nil
	}
	type namedReviewer struct {
		Reviewer
		exact bool
	}
	var named []namedReviewer
	for _, r := range rep.Reviewers {
		by, exact, err := m.reviewerNamed(rep, r)
		if err != nil {
			reply(hooks.Answer{Err: err.Error()})
			return nil
		}
		named = append(named, namedReviewer{by, exact})
	}
	if !listed {
		var kinds []agents.Kind
		for _, r := range named {
			k := r.Kind
			if l := m.AgentModels[k]; r.Model != "" && !r.exact && agents.TakesModel(k) && Contains(m.Available(), k) &&
				(len(l.Models) == 0 || time.Since(l.At) >= ModelsFor) && !slices.Contains(kinds, k) {
				kinds = append(kinds, k)
			}
		}
		if len(kinds) > 0 {
			return m.listModelsFor(rep, kinds, func(rep hooks.Report, lists []ModelsMsg) Event {
				return readyListed{rep: rep, lists: lists}
			})
		}
	}
	ask := &ReadyAsk{Focus: rep.Focus}
	var toasts, said []string
	for _, r := range named {
		k := r.Kind
		switch {
		case k == "":
		case !Contains(m.Available(), k):
			toasts = append(toasts, "there is no agent "+string(k)+" here to review with; those there are: "+m.AgentNames())
		case r.Model != "" && !agents.TakesModel(k):
			if slices.Contains(ask.By, Reviewer{Kind: k}) {
				toasts = append(toasts, string(k)+" is named twice; it reviews once")
				continue
			}
			toasts = append(toasts, "nerdr cannot start "+string(k)+" with a model of its choosing; it reviews with its own")
			ask.By = append(ask.By, Reviewer{Kind: k})
		default:
			// Two of a kind review side by side, with models of their
			// own; the same agent with the same model, only once.
			model := r.Model
			if model != "" && !r.exact {
				id, err := m.ResolveModel(k, model)
				if err != nil {
					reply(hooks.Answer{Err: err.Error()})
					return nil
				}
				model = id
			}
			b := Reviewer{Kind: k, Model: model, Effort: r.Effort}
			if slices.Contains(ask.By, b) {
				toasts = append(toasts, b.String()+" is named twice; it reviews once")
				continue
			}
			with := model
			if r.Effort != "" {
				with = strings.TrimSpace(with + " at effort " + r.Effort)
			}
			if with != "" {
				said = append(said, string(k)+" reviews with "+with)
			}
			ask.By = append(ask.By, b)
		}
	}
	if len(rep.Reviewers) > 0 && len(ask.By) == 0 {
		toasts = append(toasts, "none of the reviewers asked for is here; the configured reviewer reviews")
	}
	for _, s := range toasts {
		m.Toast(t.Name + ": " + s)
	}
	reply(hooks.Answer{Text: strings.Join(append(said, toasts...), "\n")})
	t.ReviewAsk = ask
	Debugf("review %s: ready, agent %s", m.AgentName(t), t.Light.Label())
	if t.Light == StIdle || t.Light == StDone || t.Light == StBackground {
		// Said between turns, if with a command left running: no turn
		// end to wait for.
		return m.AfterTurn(t)
	}
	return nil
}

// onReadyListed keeps the models listed for a request for a review, and
// takes the request up again.
func (m *Core) onReadyListed(ev readyListed) Cmd {
	// onReady does nothing for an agent that has stopped waiting: told
	// nerdr did not answer, it asks again if it wants the review.
	return Batch(m.keepListed(ev.lists), m.onReady(ev.rep, true))
}

// listModelsFor lists the models of kinds, side by side, for request rep,
// which waits for nerdr's answer: past ReadyListWait, or the time it
// waits, it goes on with those listed, as done makes them an event.
func (m *Core) listModelsFor(rep hooks.Report, kinds []agents.Kind, done func(hooks.Report, []ModelsMsg) Event) Cmd {
	specs, wait := m.Cfg.Agents, ReadyListWait
	if !rep.Deadline.IsZero() {
		// It may have waited for core already.
		wait = min(wait, time.Until(rep.Deadline)-readyMargin)
	}
	return func() Event {
		got := make(chan ModelsMsg, len(kinds))
		for _, k := range kinds {
			go func() { got <- ListModels(specs, k, false) }()
		}
		var lists []ModelsMsg
		timeout := time.After(wait)
		for range kinds {
			select {
			case l := <-got:
				lists = append(lists, l)
			case <-timeout:
				return done(rep, lists) // those not listed in time: as if none
			}
		}
		return done(rep, lists)
	}
}

// keepListed keeps the models listed for a request.
func (m *Core) keepListed(lists []ModelsMsg) Cmd {
	var cmds []Cmd
	for _, l := range lists {
		if old := m.AgentModels[l.Kind]; len(l.Models) == 0 && len(old.Models) > 0 {
			continue // listing none now, the list before is better than none
		}
		cmds = append(cmds, m.OnModels(l))
	}
	return Batch(cmds...)
}

// setSession is the conversation t's agent is in. A reviewer's is recorded
// as one, so the tab it reviews never carries it on as its own: it was had
// in the same worktree.
func (m *Core) SetSession(t *Tab, id string) {
	if t.SessionID != id {
		m.endSession(t, t.Agent, t.SessionID)
	}
	t.SessionID = id
	m.SaveSession()
	if t.ReviewOf != nil && id != "" {
		if err := codereview.SaveSession(t.Dir, string(t.Agent), id); err != nil {
			m.Toast("could not save review session: " + err.Error())
		}
	}
}

// onReview takes a reviewer's conclusion.
func (m *Core) OnReview(rep hooks.Report) Cmd {
	r := m.AgentByHook(rep.Pane)
	if r == nil || r.ReviewOf == nil || rep.Review == nil {
		return nil
	}
	t := r.ReviewOf
	run := t.Review
	if run.Phase != Reviewing {
		return nil // sent again after the round ended: the agent has the findings
	}
	res := *rep.Review
	t.SeatOf(r).Res = &res
	m.saveReview()
	Debugf("review %s: %s sent its review", m.AgentName(t), r.Agent)
	branch := ""
	worktree := t.Dir
	if len(t.Worktrees) > 0 {
		worktree, branch = t.Worktrees[0].Path, t.Worktrees[0].Branch
	}
	rec := codereview.Record{Result: res, Worktree: worktree, Branch: branch, Agent: run.Name(r), Reviewer: r.ID,
		Author: string(t.Agent), Round: run.Round, Time: time.Now().Format(time.RFC3339), Run: run.Id}
	if err := codereview.Save(rec); err != nil {
		m.Toast(t.Name + ": could not keep the review: " + err.Error())
	}
	if !m.RoundDone(t) {
		m.Toast(t.Name + ": " + run.Name(r) + ": " + res.Brief() + " · waiting for the other reviewers")
		m.Tell(PanesMsg{})
		return m.Tell(ReviewMsg{})
	}
	return m.EndRound(t)
}

// endRound goes on from a round all of t's reviewers have sent their
// review in: the findings go to the agent, or the review ends.
func (m *Core) EndRound(t *Tab) Cmd {
	run := t.Review
	briefs := append([]string{}, run.Approved...)
	var changes []codereview.Review
	var stay []*Seat
	for _, s := range run.Seats {
		name := run.Name(s.R)
		briefs = append(briefs, name+": "+s.Res.Brief())
		if s.Res.Verdict != codereview.Approve || len(s.Res.Findings) > 0 {
			changes = append(changes, codereview.Review{Agent: name, Result: *s.Res})
		}
		if s.Res.Verdict == codereview.Approve {
			run.Approved = append(run.Approved, name+": approved")
			continue
		}
		stay = append(stay, s)
	}
	brief := strings.Join(briefs, " · ")
	run.Brief = brief
	says := ReviewSays(run.Seats)
	t.Reviewed = run.Tree
	sandboxed := false
	for _, s := range run.Seats {
		if s.R.InSandbox {
			sandboxed = true
			break
		}
	}
	// Findings from a sandboxed reviewer wait for the user before they go
	// to an agent outside a sandbox, asked for or not.
	auto := (run.Asked || m.Cfg.Review.SendFindings == config.FindingsAuto) && (!sandboxed || t.InSandbox)
	fixPrompt := func() string {
		// On the last round, the agent is not to ask for another.
		if run.Asked && run.Round < run.Rounds {
			return codereview.AskedFixPrompt(changes, run.Round, run.Rounds, askAgain(run.Seats))
		}
		return codereview.FixPrompt(changes, run.Round, run.Rounds)
	}
	switch {
	case len(stay) == 0:
		if run.Asked {
			t.AskedRounds = 0
		}
		// Approval ends the review, but does not discard its remarks.
		// Queue them before endReview saves the session. No reviewer stays
		// around waiting for optional remarks to be addressed.
		var remarks state.Message
		if len(changes) > 0 {
			remarks = state.Message{Text: fixPrompt(),
				Auto: auto, Sandboxed: sandboxed, By: state.ByReview}
			// Changed for the remarks, the work is not reviewed anew, for
			// new remarks each time; asked for, it counts as a round.
			t.countAsked(run)
			t.RemarksLeft = !run.Other
			t.Messages = append([]state.Message{remarks}, t.Messages...)
		} else if run.Asked {
			// The agent that asked waits to hear: told the approval, in
			// nerdr's own words, with nothing of the reviewers'.
			var who []string
			for _, s := range run.Seats {
				who = append(who, run.Name(s.R))
			}
			t.Messages = append([]state.Message{{Text: codereview.ApprovedPrompt(who, run.Round, run.Rounds), Auto: true, By: state.ByReview}}, t.Messages...)
		}
		m.EndReview(t, brief, true)
		if !auto {
			// Asked about the remarks; with none, told of the approval,
			// which is otherwise only a line in the panel.
			t.ReviewDone = &state.ReviewDone{Brief: brief, Msg: remarks, Approved: true, Says: says}
		}
	case run.Asked && run.Round < run.Rounds:
		// The agent that asked has all of it, and asks again if it wants
		// another look: first, ahead of what waited for the review.
		t.countAsked(run)
		fix := state.Message{Text: fixPrompt(), Auto: auto, Sandboxed: sandboxed, By: state.ByReview}
		t.Messages = append([]state.Message{fix}, t.Messages...)
		m.EndReview(t, brief, true)
		if !auto {
			t.ReviewDone = &state.ReviewDone{Brief: brief, Msg: fix, Says: says}
		}
	case run.Round >= run.Rounds:
		// The findings go where those of the rounds before went. The
		// rounds are counted whoever started the review, so that what
		// the agent fixes now is not reviewed again by itself: that is
		// for the user to decide (see roundsSpent). Where the findings
		// are is not in the brief, which outlives them there.
		t.countAsked(run)
		fix := state.Message{Text: fixPrompt(), Auto: auto, Sandboxed: sandboxed, By: state.ByReview}
		if auto {
			t.Messages = append([]state.Message{fix}, t.Messages...)
		} else {
			t.Messages = append(t.Messages, fix)
		}
		brief += " after " + Plural(run.Round, "round")
		m.EndReview(t, brief, true)
		if !auto {
			t.ReviewDone = &state.ReviewDone{Brief: brief, Msg: fix, Says: says}
		}
	default:
		// The ones that approved have had their say.
		for _, s := range run.Seats {
			if s.Res.Verdict == codereview.Approve {
				stopAgent(s.R)
				m.DropReviewPane(s.R)
			}
		}
		run.Seats = stay
		run.FixMsg = state.Message{Text: fixPrompt(), Auto: auto, Sandboxed: sandboxed, By: state.ByReview}
		// Ahead of what waited for the review: the fixes are for the
		// work as it was reviewed.
		t.Messages = append([]state.Message{run.FixMsg}, t.Messages...)
		run.Phase = Fixing
		t.ReviewBrief = brief
		m.SaveSession()
		if auto {
			m.Toast(t.Name + ": " + brief + " — sent to " + string(t.Agent))
		} else {
			m.Toast(t.Name + ": " + brief + " — in " + ScreenRef(3) + " for you to send to " + string(t.Agent))
			t.ReviewDone = &state.ReviewDone{Brief: brief, Msg: run.FixMsg, Says: says}
		}
		m.Tell(ReviewNewsMsg{T: m.Ref(t), Text: brief})
	}
	m.SaveSession() // with what is still to be told of
	m.Tell(PanesMsg{})
	return m.Tell(ReviewMsg{}) // the panel shows the findings
}

// sendFindings sets the findings msg in t's messages to go to its agent by
// themselves, as space does in F3, the next time it is idle.
func (m *Core) SendFindings(t *Tab, msg state.Message) {
	i := indexAsSeen(t.Messages, msg)
	if !m.Live(t) || i < 0 {
		return
	}
	old := t.Messages[i]
	t.Messages[i].Auto = true
	t.Messages[i].Sandboxed = false
	t.Messages[i].Why = ""
	if run := t.Review; run != nil && run.FixMsg == old {
		run.FixMsg = t.Messages[i] // still the findings the review waits on
	}
	m.SaveSession()
	m.Tell(PanesMsg{})
	m.Toast(t.Name + ": the findings go to " + string(t.Agent))
}

// endReview stops t's reviewers, with brief as how the review ended.
func (m *Core) EndReview(t *Tab, brief string, notify bool) {
	run := t.Review
	if run == nil {
		return
	}
	if run.Phase == Fixing {
		if i := t.FindMessage(run.FixMsg); i >= 0 && run.FixMsg.Auto {
			// Sent by itself to an agent the review no longer waits on:
			// left for the user instead.
			t.Messages[i].Auto = false
			t.Messages[i].Why = "the review ended before they were sent"
		}
	}
	for _, s := range run.Seats {
		stopAgent(s.R)
		m.DropReviewPane(s.R)
	}
	approved := len(run.Seats) > 0
	for _, s := range run.Seats {
		if s.Res == nil || s.Res.Verdict != codereview.Approve {
			approved = false
		}
	}
	t.Review = nil
	t.ReviewBrief, t.ReviewApproved, t.FindingsSent = brief, approved, false
	m.SaveSession()
	m.Tell(PanesMsg{})
	m.Toast(t.Name + ": review " + brief)
	if notify {
		m.Tell(ReviewNewsMsg{T: m.Ref(t), Text: brief})
	}
}

// dropReviewer stops r, one of t's reviewers, for why; the review goes on
// with the others, or ends with it when it was the last.
func (m *Core) DropReviewer(t, r *Tab, why string, notify bool) Cmd {
	run := t.Review
	if len(run.Seats) <= 1 {
		m.EndReview(t, why, notify)
		return nil
	}
	for i, s := range run.Seats {
		if s.R == r {
			run.Seats = append(run.Seats[:i:i], run.Seats[i+1:]...)
			break
		}
	}
	m.saveReview()
	stopAgent(r)
	m.DropReviewPane(r)
	m.Toast(t.Name + ": " + why + " · the review goes on with " + m.ReviewerNames(t))
	if run.Phase == Reviewing && m.RoundDone(t) {
		return m.EndRound(t)
	}
	m.Tell(PanesMsg{})
	return nil
}

// detectReviewer is detect for t's reviewers.
func (m *Core) DetectReviewer(t *Tab, now time.Time) Cmd {
	if t.Review == nil {
		return nil
	}
	var cmds []Cmd
	for _, s := range append([]*Seat{}, t.Review.Seats...) {
		cmds = append(cmds, m.DetectSeat(t, s, now))
		if t.Review == nil {
			break
		}
	}
	return Batch(cmds...)
}

// detectSeat is detect for s, one of t's reviewers.
func (m *Core) DetectSeat(t *Tab, s *Seat, now time.Time) Cmd {
	r := s.R
	if t.SeatOf(r) == nil {
		return nil // let go by a reviewer before it
	}
	visible := m.Client.AgentVisible(m.Ref(r))
	was := r.Light
	r.Classify(visible, now)
	if r.Light != was && r.Light == StBlocked {
		m.Tell(LightMsg{A: m.Ref(r), Visible: visible, Now: now})
		m.Tell(PanesMsg{}) // the panel says it asks something
	}
	if r.Light == StExited && was != StExited {
		why := ""
		if _, err, _ := r.Pane.Exited(); err != nil {
			why = " (" + err.Error() + ")"
		}
		if r.Model != "" {
			// A model it does not have stops it as it starts.
			why += ", started with model " + r.Model + ": if " + string(r.Agent) + " has none of that name, pick another with its model button in a review pane"
		}
		return m.DropReviewer(t, r, t.Review.Name(r)+" stopped before it sent a review"+why, true)
	}
	if was.AtWork() && (r.Light == StIdle || r.Light == StDone) && t.Review.Phase == Reviewing && s.Res == nil && r.IdleUnasked() {
		// It ended its turn with no review sent: asking the user
		// something in words, it lost the thread, or what it ran to send
		// it never reached nerdr.
		if m.CutOff(r) != "" {
			m.Tell(ReviewNewsMsg{T: m.Ref(t), Text: "waits: " + t.Review.Name(r) + " could not send its review to nerdr"})
			m.TellCutOff(r)
		} else {
			m.Tell(ReviewNewsMsg{T: m.Ref(t), Text: "waits: " + t.Review.Name(r) + " stopped without sending one: see its pane"})
		}
		m.Tell(PanesMsg{})
	}
	m.CheckSent(r, now)
	return m.DeliverQueue(r, now)
}

// findingsDone takes the brief of a review that has ended off the panel
// once t's agent has ended its turn on the findings: it would go on
// counting findings that are fixed.
func (m *Core) FindingsDone(t *Tab) {
	if !t.FindingsSent || t.Review != nil || t.FindingsQueued() {
		return
	}
	t.FindingsSent, t.ReviewBrief, t.ReviewApproved = false, "", false
	m.SaveSession()
	m.Tell(PanesMsg{})
}

// ReviewPhase is where a review stands.
type ReviewPhase int

const (
	// Reviewing: the reviewer is looking.
	Reviewing ReviewPhase = iota
	// Fixing: its findings are with the tab's agent, or waiting in F3 to
	// be sent to it.
	Fixing
)

// ReviewRun is a review going on in a tab.
type ReviewRun struct {
	Seats  []*Seat // the reviewers still at it
	Phase  ReviewPhase
	Round  int
	Rounds int
	// Id is kept with each reviewer's record, to tell this review's apart.
	Id   string
	Base string
	// Focus is what the agent asked to have looked at most, if anything.
	Focus string
	// Tree is the worktree as the reviewers were asked to look at it.
	Tree string
	// FixMsg is the findings in the tab's messages, until they are sent.
	FixMsg state.Message
	// Brief is how the last round came out, all reviewers together;
	// approved, the reviewers that approved in it or before and were let
	// go.
	Brief    string
	Approved []string
	// Asked is set on a review the agent asked for with nerdr
	// request-review: its findings always go to the agent, and the agent
	// asks for another round when it wants one, up to Rounds.
	Asked bool
	// Other is set when the agent has taken another prompt since the
	// review started (see NotePrompt): the round counts for nothing.
	Other bool
}

// Seat is a reviewer in a review.
type Seat struct {
	R *Tab
	// Res is its review this round, nil until it is sent.
	Res *codereview.Result
}

// SeatOf is r's seat in t's review, or nil.
func (t *Tab) SeatOf(r *Tab) *Seat {
	if t == nil || t.Review == nil {
		return nil
	}
	for _, s := range t.Review.Seats {
		if s.R == r {
			return s
		}
	}
	return nil
}

// Lit is the light t shows in the bars: of its agent and the others in its
// panes, each raised by its reviewers', the one inTabRank puts first. One
// agent asking something is red over all; past that, one still working
// is yellow over the others' green, as with a reviewer: the tab's work is
// not over while any of its agents is at it, as when agents done with
// their part hand it back to one that carries on.
//
// A tab whose agents are all done or idle, with work handed on that none
// is seen at yet, shows yellow too: see HandedOn. Its green would last a
// moment only, and take the eye for work that is not over.
func (t *Tab) Lit() Status {
	s := t.AgentLit()
	for _, a := range t.ExtraAgents() {
		if x := a.AgentLit(); inTabRank(x) > inTabRank(s) {
			s = x
		}
	}
	// An agent woken by a visit shows as asleep while it is idle: with
	// something on its way to it, it is not. Nor is the tab's light that
	// of an agent that has exited, then: HandedOn counts none of those.
	if (s == StDone || s == StIdle || s == StAsleep || s == StExited) && t.HandedOn() {
		return StWorking
	}
	return s
}

// HandedOn reports whether work in tab t is on its way to one of its
// agents or reviewers that is not seen at it yet: the look at the
// worktree after a turn, which may start a review or go on with one; a
// reviewer starting, or about to be asked for another round; an agent
// starting with something to do; or a message waiting to be typed in to
// one, or typed in and not yet taken up. These are the moments between
// one agent's turn and the next one's, in which the tab is not done.
//
// It is narrower than WorkGoesOn, which holds news back for as long as a
// review is under way: the light must not stay yellow over a tab that
// waits for the user, as one whose reviewer stopped without sending a
// review, or whose queue a stall paused.
func (t *Tab) HandedOn() bool {
	for _, a := range append([]*Tab{t}, t.ExtraAgents()...) {
		// One woken by a visit counts too: shown as asleep while it has
		// nothing to do, it is about to have.
		if a.Light == StExited || a.Light == StAsleep {
			continue
		}
		if a.ReviewLook || a.Light == StStarting && a.Tasked || a.firstToCome() || a.toCome() {
			return true
		}
		if a.Review == nil || a.Review.Phase != Reviewing {
			continue
		}
		for _, seat := range a.Review.Seats {
			if r := seat.R; seat.Res == nil && (r.Light == StStarting || r.firstToCome() || r.toCome()) {
				return true
			}
		}
	}
	return false
}

// toCome reports whether a message is on its way to agent t: sent to the
// program it runs now and not yet taken up, or waiting to be typed in
// with nothing but the agent's next idle moment to wait for. One held for
// the agent's reviewer, in a queue a stall paused, or behind a text the
// user is to send or clear first, is not; nor is one typed in to a
// program since replaced, which the enter after it never reached.
func (t *Tab) toCome() bool {
	if t.AwaitWork {
		// The queue waits for this one to be taken up, whatever is
		// behind it.
		return t.SentGen == t.Gen
	}
	return t.NextAuto() >= 0 && !t.QueuePaused && !t.ReviewHolds() && !t.DraftHolds
}

// FirstTaskWait is how long an agent started with its first task on the
// command line is taken to be about to take it up, for the tab's light:
// one that starts up slower than that, or never does, is not held yellow
// for good.
const FirstTaskWait = 30 * time.Second

// firstToCome reports whether agent t was started with a task it has not
// been seen taking up yet, a short while ago. Started, it may say it is
// idle, or show an empty screen, before it says it works: codex reports
// idle as its session starts. Unlike one that worked and stopped, it is
// about to work.
func (t *Tab) firstToCome() bool {
	return t.FirstToCome && time.Since(t.StartedAt) < FirstTaskWait
}

// WorkGoesOn reports whether the work in agent t's tab is not over: one
// of its agents, or a reviewer of one, still at it or starting; a review
// under way, or the look at the worktree that may start one; or a
// message on its way to one of them, waiting to be typed in or typed in
// and not yet taken up. An agent done then has handed its part on, as to
// a reviewer or another agent in the tab, and its being done is not yet
// news. A queue the user paused, or an agent that has exited, carries
// nothing on.
func (t *Tab) WorkGoesOn() bool {
	o := t.Owner()
	for _, a := range append([]*Tab{o}, o.ExtraAgents()...) {
		switch {
		case a.Review != nil || a.ReviewLook:
			return true
		case a.AgentLit().AtWork() || a.Light == StStarting:
			return true
		case a.Light == StExited || a.Light == StAsleep:
		case a.AwaitWork || a.NextAuto() >= 0 && !a.QueuePaused:
			return true
		}
	}
	return false
}

// inTabRank ranks the lights of the agents in one tab for Lit: as
// StatusRank does, but with work going on over work done, which
// StatusRank puts first only between tabs, where a done one is another
// piece of work waiting for the user.
func inTabRank(s Status) int {
	switch s {
	case StBlocked:
		return StatusRank(StBlocked)
	case StWorking:
		return StatusRank(StBlocked) - 1
	case StBackground:
		return StatusRank(StBlocked) - 2
	case StDone:
		return StatusRank(StBlocked) - 3
	}
	return StatusRank(s) - 3
}

// AgentLit is agent t's light, unless a reviewer of its work wants more
// of a look. A reviewer asking something is red over anything, one
// working yellow over a finished agent's green, one with only a process
// left running cyan over it: the review is not over. A review done whose
// findings wait for the user to say whether they go to the agent is red
// too: it is asking something of them. An agent woken by a visit and not
// given anything to do since still shows as asleep.
func (t *Tab) AgentLit() Status {
	s := t.Light
	if t.Woken && (s == StIdle || s == StStarting) {
		s = StAsleep
	}
	if s == StBlocked || t.FindingsToDecide() {
		return StBlocked
	}
	if t.Review == nil {
		return s
	}
	for _, seat := range t.Review.Seats {
		switch seat.R.Light {
		case StBlocked:
			return StBlocked
		case StWorking:
			s = StWorking
		case StBackground:
			if s != StWorking {
				s = StBackground
			}
		}
	}
	return s
}

// ReviewHolds reports whether t's messages wait for its reviewer.
func (t *Tab) ReviewHolds() bool {
	return t.Review != nil && t.Review.Phase == Reviewing
}

// Reviewer is who is to review: an agent of kind, started with model, or
// the model the config gives it when that is "".
type Reviewer struct {
	Kind  agents.Kind
	Model string
	// Effort is its reasoning effort, "" for its own; an alias's.
	Effort string `json:",omitempty"`
}

// String is b as words: its kind, and its model and effort when it has them.
func (b Reviewer) String() string {
	with := b.Model
	if b.Effort != "" {
		if with != "" {
			with += ", "
		}
		with += "effort " + b.Effort
	}
	if with == "" {
		return string(b.Kind)
	}
	return string(b.Kind) + " (" + with + ")"
}

// reviewerNamed is the agent r, of request rep for a review, names, and
// whether its model is the agent's own name for it, not one to look for:
// an alias's, or any in a request that is exact, as askAgain's is, in which
// no name is an alias either.
func (m *Core) reviewerNamed(rep hooks.Report, r hooks.Reviewer) (by Reviewer, exact bool, err error) {
	if rep.Exact {
		by, exact = Reviewer{Kind: agents.Kind(r.Kind), Model: r.Model}, true
	} else if by, exact, err = m.agentNamed(r.Kind, r.Model); err != nil {
		return by, false, err
	}
	switch {
	case r.Effort == agents.OwnEffort:
		by.Effort = ""
	case r.Effort != "" && !agents.TakesEffort(by.Kind):
		return by, false, fmt.Errorf("nerdr does not know how to give %s an effort: leave --effort out", by.Kind)
	case r.Effort != "" && agents.EffortNeedsModel(by.Kind) && by.Model == "" && m.Cfg.Review.Models[by.Kind] == "":
		return by, false, fmt.Errorf("%s takes an effort only with a model: give --model too", by.Kind)
	case r.Effort != "":
		by.Effort = r.Effort
	}
	return by, exact, nil
}

// shellWord is s as one word of a shell command, quoted when it must be.
func shellWord(s string) string {
	if strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._:/@+=-", r))
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// askAgain is the command that asks for another review by the same
// reviewers, with the same models and efforts, whatever has become of an
// alias they were named by.
func askAgain(seats []*Seat) string {
	exact := false
	cmd := `"${NERDR_BIN:-nerdr}" request-review`
	for _, s := range seats {
		cmd += " --agent " + string(s.R.Agent)
		if s.R.Model != "" {
			cmd += " --model " + shellWord(s.R.Model)
		}
		if s.R.Effort != "" {
			cmd += " --effort " + s.R.Effort
		}
		exact = exact || s.R.Model != "" || s.R.Effort != ""
	}
	if exact {
		cmd += " --exact"
	}
	return cmd
}

// ReadyAsk is an agent's word that its work is ready for a review: what
// it wants looked at most, and who it asked to review it, if it said:
// one agent or more, to review together.
type ReadyAsk struct {
	Focus string
	By    []Reviewer
}

// ReviewToTell is the review done in cur, or one of its agents, that is
// still worth telling of — by askReviewDone, a peek while the tabs are
// walked and a mark on cur's entry — and the tab it is of; nil if there
// is none.
// One whose findings have gone does not hide another agent's that wait.
func (cur *Tab) ReviewToTell() (*Tab, *state.ReviewDone) {
	for _, a := range append([]*Tab{cur}, cur.ExtraAgents()...) {
		if a.ReviewDone != nil && !a.ReviewDoneStale() {
			return a, a.ReviewDone
		}
	}
	return nil, nil
}

// ReviewDoneStale reports whether the findings t.ReviewDone asks about are
// no longer t's to send: sent, dropped or set to go from F3 already.
func (t *Tab) ReviewDoneStale() bool {
	msg := t.ReviewDone.Msg
	if msg.Text == "" {
		return false
	}
	i := t.FindMessage(msg)
	return i < 0 || t.Messages[i].Auto
}

// FindingsToDecide reports whether a review done in t has findings, or
// remarks, that wait for the user to say whether they go to t's agent.
func (t *Tab) FindingsToDecide() bool {
	return t.ReviewDone != nil && t.ReviewDone.Msg.Text != "" && !t.ReviewDoneStale()
}

// FindingsWait reports whether a review's findings wait in t's messages
// for the user to send.
func (t *Tab) FindingsWait() bool {
	for _, msg := range t.Messages {
		if !msg.Auto && codereview.IsFixPrompt(msg.Text) {
			return true
		}
	}
	return false
}

// FindingsQueued reports whether t has a review's findings set to go to
// its agent by themselves.
func (t *Tab) FindingsQueued() bool {
	for _, msg := range t.Messages {
		if msg.Auto && codereview.IsFixPrompt(msg.Text) {
			return true
		}
	}
	return false
}

// IdleUnasked reports whether t has nothing more on its way to it: no
// message waiting to be typed in, none just sent.
func (t *Tab) IdleUnasked() bool {
	return t.NextAuto() < 0 && !t.AwaitWork
}

// OnTree goes on from a look at a tab's worktree.
func (m *Core) OnTree(msg TreeMsg) Cmd {
	t := msg.T
	if msg.Why == TreeAuto || msg.Why == TreeFixed {
		t.ReviewLook = false // what comes of it is settled here
	}
	if !m.Live(t) {
		return nil
	}
	if msg.Err != nil {
		if msg.Why == TreeHand || msg.Why == TreeFixed {
			m.Toast(t.Name + ": could not look at the worktree for a review: " + msg.Err.Error())
		}
		return nil
	}
	switch msg.Why {
	case TreePane:
		m.markUnchanged(t, !msg.Changed)
		return nil
	case TreeAuto, TreeHand:
		if t.Review != nil {
			if msg.Why == TreeHand && msg.By.Kind != "" {
				// Picked while the look for another reviewer was on its
				// way: it joins that one.
				return m.AddReviewer(t, msg.By)
			}
			return nil
		}
		// Asked for by the agent, rather than started by hand.
		asked := t.ReviewAsk != nil && msg.Why == TreeAuto
		// A command left running (StBackground) holds up only a review
		// that starts by itself: one asked for goes on beside it.
		busy := t.Light == StWorking || t.Light == StBackground && !asked
		if msg.Why == TreeAuto && (busy || t.NextAuto() >= 0) {
			// The agent was given more to do while the worktree was
			// looked at: the end of that turn is the time.
			return nil
		}
		var focus string
		var by []Reviewer
		if msg.By.Kind != "" {
			by = []Reviewer{msg.By}
		}
		if a := t.ReviewAsk; a != nil {
			focus = a.Focus
			if len(by) == 0 {
				by = a.By
			}
		}
		t.ReviewAsk = nil
		if !msg.Changed {
			m.markUnchanged(t, true)
			if msg.Why == TreeHand || asked {
				m.Toast(t.Name + ": nothing to review — the worktree is as its base")
			}
			if asked {
				// It was told to wait for the findings.
				m.AddMessage(t, state.ByNerdr, codereview.NothingPrompt, true)
			}
			return nil
		}
		if msg.Why == TreeAuto && !asked && msg.Tree == t.Reviewed {
			return nil // reviewed as it is
		}
		// Asked for, it is reviewed even as it was last reviewed: the
		// agent was told findings would come, and the user may have asked
		// for another reviewer. Dropped, it would wait for them in vain.
		if len(by) == 0 {
			by = []Reviewer{m.ReviewPick(t)}
			m.noteBadConfigAgent(t, "review", m.Cfg.Review.Agent, by[0].Kind)
		}
		return m.startReview(t, by, msg.Base, msg.Tree, focus, asked)
	case TreeFixed:
		run := t.Review
		if run == nil || run.Phase != Fixing {
			return nil
		}
		if msg.Tree == run.Tree {
			m.EndReview(t, run.Brief+" · "+string(t.Agent)+" changed nothing", true)
			return nil
		}
		run.Round++
		run.Tree = msg.Tree
		run.Phase = Reviewing
		for _, s := range run.Seats {
			s.Res = nil
			m.AddMessage(s.R, state.ByNerdr, codereview.Again(string(t.Agent), run.Round, run.Rounds), true)
		}
		m.saveReview()
		m.Tell(PanesMsg{})
		m.Toast(t.Name + ": " + m.ReviewerNames(t) + " review again (round " + strconv.Itoa(run.Round) + ")")
		return nil
	}
	return nil
}

// markUnchanged notes whether there is nothing of t's to review in the
// panes where a reviewer of its work is being picked.
func (m *Core) markUnchanged(t *Tab, unchanged bool) {
	for _, p := range t.Owner().Panes() {
		if p.Kind == PaneReview && p.Of == t && p.A == nil && !p.Tester {
			p.Unchanged = unchanged
		}
	}
	m.Tell(LayoutMsg{})
}

// AskedRoundsLimit is the most rounds a review goes, and the most rounds
// of reviews an agent asks for in a row, before the user decides.
func (m *Core) AskedRoundsLimit() int { return max(m.Cfg.Review.Rounds, 1) }

// AskedRoundsNow is how many rounds of reviews agent t asked for have
// gone by in a row, each ending in findings, with no other prompt taken
// since; or those of a review it did not ask for that went to its last
// round.
func (t *Tab) AskedRoundsNow() int { return t.AskedRounds }

// roundsSpent reports whether t's work has been reviewed as many rounds in
// a row as nerdr has it reviewed before the user decides.
func (m *Core) roundsSpent(t *Tab) bool { return t.AskedRoundsNow() >= m.AskedRoundsLimit() }

// NotePrompt notes prompt msg as taken by agent t. One that is more
// work, from the user or another agent, counts the reviews t asks for
// afresh; a review's findings, and a note of nerdr's with nothing to
// answer, do not. msg "" is a prompt too short to keep, a word of answer.
func (t *Tab) NotePrompt(msg string) {
	msg = codereview.Unpasted(msg)
	if codereview.IsFixPrompt(msg) {
		return
	}
	if _, _, _, note := tester.NoteOf(msg); note {
		return
	}
	t.AskedRounds, t.RemarksLeft = 0, false
	if t.Review != nil {
		t.Review.Other = true
	}
}

// countAsked counts the round of run, a review t's agent asked for or one
// that is over, as the last of those in a row; or none, when the agent
// took another prompt since it started: its findings are for work it has
// since been given more of.
func (t *Tab) countAsked(run *ReviewRun) {
	t.AskedRounds = 0
	if !run.Other {
		t.AskedRounds = run.Round
	}
}

// StartReview starts by reviewing t's work, looking most at focus.
func (m *Core) StartReview(t *Tab, by Reviewer, base, tree, focus string) Cmd {
	return m.startReview(t, []Reviewer{by}, base, tree, focus, false)
}

// startReview starts by reviewing t's work together, in one round. One
// the agent asked for (asked) has a round only: its findings go to the
// agent, which asks for another when it wants one.
func (m *Core) startReview(t *Tab, by []Reviewer, base, tree, focus string, asked bool) Cmd {
	rounds := m.AskedRoundsLimit()
	round := 1
	if asked {
		// Counted on from the reviews asked for before it in a row.
		round = t.AskedRoundsNow() + 1
	} else {
		t.AskedRounds = 0 // the user's own review starts afresh
	}
	t.RemarksLeft = false
	t.Review = &ReviewRun{Round: round, Rounds: max(rounds, round), Base: base, Tree: tree, Focus: focus, Asked: asked,
		Id: time.Now().Format(time.RFC3339Nano)}
	var cmd Cmd
	for _, b := range by {
		cmd = Batch(cmd, m.AddReviewer(t, b))
	}
	if len(t.Review.Seats) == 0 {
		t.Review = nil
	}
	return cmd
}

// reviewArgs are [review.args] for by, without a model or an effort of
// theirs where by has its own: they come last on the command line.
func (m *Core) reviewArgs(by Reviewer) []string {
	args := slices.Clone(m.Cfg.Review.Args[by.Kind])
	if by.Model != "" {
		args = agents.WithoutModel(by.Kind, args)
	}
	if by.Effort != "" {
		args = agents.WithoutEffort(by.Kind, args)
	}
	return args
}

// AddReviewer starts by reviewing t's work, beside the reviewers at it
// already, in the round they are in.
func (m *Core) AddReviewer(t *Tab, by Reviewer) Cmd {
	k, model, effort := by.Kind, by.Model, by.Effort
	if model == "" {
		model = m.Cfg.Review.Models[k]
	}
	if !agents.TakesModel(k) {
		model = ""
	}
	if !agents.TakesEffort(k) {
		effort = ""
	}
	by = Reviewer{Kind: k, Model: model, Effort: effort}
	// The review prompt contains the author's text and the reviewer reads
	// its worktree. Keep that work inside a sandbox too, including when
	// the config changed while the worktree was being inspected.
	if m.Confined(hooks.Report{}, t) && !m.SandboxedKind(k) {
		m.Toast(t.Name + ": a sandboxed agent's work needs a sandboxed reviewer")
		return nil
	}
	run := t.Review
	if run.Phase != Reviewing {
		m.Toast(t.Name + ": " + string(t.Agent) + " is on the findings · another reviewer can join when the work is reviewed again")
		return nil
	}
	// Another of the kind can join with a model or an effort of its own.
	for _, s := range run.Seats {
		if s.R.Agent == k && s.R.Model == model && s.R.Effort == effort {
			m.Toast(t.Name + ": " + by.String() + " is reviewing already")
			return nil
		}
	}
	id := t.ID + "-review-" + string(k)
	for n := 2; slices.ContainsFunc(run.Seats, func(s *Seat) bool { return s.R.ID == id }); n++ {
		id = t.ID + "-review-" + string(k) + "-" + strconv.Itoa(n)
	}
	r := &Tab{AgentState: Agent{Tab: state.Tab{
		ID: id, Name: t.Owner().Name + " · review", Dir: t.Dir, Agent: k, Worktrees: t.Worktrees,
		Model: model, Effort: effort,
	}, Light: StStarting}, ReviewOf: t}
	req := codereview.Request(string(t.Agent), string(k), run.Base, run.Focus, run.Round, run.Rounds)
	args := m.reviewArgs(by)
	first := agents.StartPrompt(k, req)
	if first == nil {
		r.Messages = []state.Message{{Text: req, Auto: true, By: state.ByNerdr}}
	}
	add := func(l agents.Launch) agents.Launch {
		l.Argv = slices.Concat(l.Argv, args, first)
		l.Task = first != nil
		return l
	}
	p := m.ReviewPaneFor(t, r)
	cmd := m.SpawnNew(r, m.SpecsFor(r), add)
	if r.Pane == nil && r.Light == StExited {
		m.Toast(t.Name + ": " + r.Err)
		p.A = nil
		return cmd
	}
	// Started, or to start once its CLI has answered (see SpawnNew and
	// Spawn).
	run.Seats = append(run.Seats, &Seat{R: r})
	m.saveReview()
	m.Tell(TermsMsg{T: m.Ref(t.Owner())})
	m.Tell(PanesMsg{}) // the panes say so
	with := by.String()
	Debugf("review %s: %s started", m.AgentName(t), with)
	m.Toast(m.AgentName(t) + ": " + with + " reviews " + string(t.Agent) + "'s work, in a pane beside it")
	return cmd
}

// ReviewPaneFor is the pane reviewer r of of's work is shown in: the
// pane it was picked in, or, for a review that started by itself, a new
// one beside of's that leaves the keyboard where it is.
func (m *Core) ReviewPaneFor(of, r *Tab) *PaneTab {
	o := of.Owner()
	for _, p := range o.Panes() {
		if p.Kind == PaneReview && p.Of == of && p.A == nil && !p.Tester {
			p.A = r
			return p
		}
	}
	p := &PaneTab{Kind: PaneReview, A: r, Of: of}
	ps := o.Panes()
	at := len(ps) - 1
	if op := of.PaneOf(); op != nil {
		at = slices.Index(ps, op)
	}
	o.PaneList = slices.Insert(ps, at+1, p)
	return p
}

// ReviewerNotStarted takes reviewer r, whose agent could not be started
// after its seat was taken (see OnSpawnReady), out of its review.
func (m *Core) ReviewerNotStarted(r *Tab) {
	t := r.ReviewOf
	m.Toast(t.Name + ": " + r.Err)
	for _, p := range t.Owner().Panes() {
		if p.A == r {
			p.A = nil
		}
	}
	if run := t.Review; run != nil {
		run.Seats = slices.DeleteFunc(run.Seats, func(s *Seat) bool { return s.R == r })
		if len(run.Seats) == 0 {
			t.Review = nil
		}
	}
	m.saveReview()
	m.Tell(PanesMsg{})
}
