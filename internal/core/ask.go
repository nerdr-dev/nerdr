package core

import (
	"math/rand/v2"
	"slices"
	"sort"
	"time"

	"github.com/nerdr-dev/nerdr/internal/plugin"
	"github.com/nerdr-dev/nerdr/internal/workspace"
)

// Asked is what only the user can answer, waiting in core until a client
// does. The client is told of it with AskMsg, shows it, and answers with
// Answer; core goes on from there.

// AskKind is what a Question is about.
type AskKind int

const (
	// AskRepoSetup is whether the .nerdr.toml of Repos may be done in a new
	// worktree: Setup is what each asks for. AnswerAllowed allows it until it
	// changes; any other answer goes on without it.
	AskRepoSetup AskKind = iota + 1
	// AskPluginRun is whether agent A may run plugin P with Vals, in the
	// folder Dir; Confined, that A is in a sandbox and P runs outside it.
	// AnswerAllowed runs it; any other answer does not. Unanswered by Until,
	// the agent's command is told so and ends, and the question goes on
	// waiting: see pluginask.go.
	AskPluginRun
	// AskRepoAdd is whether agent A may have the repositories of Change
	// added to its tab, each a worktree on the tab's branch; Confined, that
	// A is in a sandbox, which then reaches them. AnswerAllowed adds them;
	// any other answer does not. The agent is told either way: see
	// repoadd.go.
	AskRepoAdd
)

// AnswerAllowed is yes, to any Question.
const AnswerAllowed = "allowed"

// Question is one thing asked of the user; see Asked.
type Question struct {
	ID   int
	Kind AskKind

	Repos []string
	Setup map[string]workspace.RepoConfig

	A        TabRef
	P        plugin.Plugin
	Vals     map[string]any
	Dir      string
	Confined bool
	Until    time.Time
	// Change is what an AskRepoAdd would do.
	Change *RepoChange

	then func(answer string) Cmd
	// run is what an AskPluginRun is about, core's alone.
	run *runAsk
	// add is what an AskRepoAdd is about, core's alone.
	add *repoAsk
}

// AskMsg tells the client of Q, a copy, to show and answer by its ID;
// AnsweredMsg, that the question of ID is answered, by the client or by its
// time running out, and is to be shown no more.
type (
	AskMsg      struct{ Q Question }
	AnsweredMsg struct{ ID int }
)

// newAskID is an ID for a question: random, not counted, so that an answer
// to a question of the core before this one, which crashed, is none to one
// of this core's. It is one a JSON number holds exactly.
func newAskID() int { return int(rand.Int64N(1<<53-1)) + 1 }

// Ask puts q to the user, then goes on with its answer.
func (m *Core) Ask(q *Question, then func(answer string) Cmd) Cmd {
	q.ID, q.then = newAskID(), then
	m.Asking = append(m.Asking, q)
	return m.Tell(AskMsg{Q: *q})
}

// Answer answers the question of id, once: a second answer, or one to a
// question gone, is nothing.
func (m *Core) Answer(id int, answer string) Cmd {
	i := slices.IndexFunc(m.Asking, func(q *Question) bool { return q.ID == id })
	if i < 0 {
		return nil
	}
	q := m.Asking[i]
	m.Asking = slices.Delete(m.Asking, i, i+1)
	m.Tell(AnsweredMsg{ID: id})
	if q.Kind == AskRepoSetup && answer == AnswerAllowed {
		file := SetupAllowedFile()
		for _, r := range q.Repos {
			if err := workspace.Allow(file, r, q.Setup[r]); err != nil {
				m.Toast("could not keep that it is allowed: " + err.Error())
			}
		}
	}
	return q.then(answer)
}

// Asked reports whether a question of kind is waiting.
func (m *Core) Asked(kind AskKind) bool {
	return slices.ContainsFunc(m.Asking, func(q *Question) bool { return q.Kind == kind })
}

// AskSetup goes on with then once the user has said whether the .nerdr.toml
// of each of repos may be done, asking only about those not yet allowed as
// they are now. With no client the question waits for one.
func (m *Core) AskSetup(repos []string, then func() Cmd) Cmd {
	ask := workspace.ToAllow(SetupAllowedFile(), repos)
	if len(ask) == 0 {
		return then()
	}
	var names []string
	for r := range ask {
		names = append(names, r)
	}
	sort.Strings(names)
	return m.Ask(&Question{Kind: AskRepoSetup, Repos: names, Setup: ask}, func(string) Cmd { return then() })
}
