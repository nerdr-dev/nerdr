package core

import (
	"slices"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/state"
	"github.com/nerdr-dev/nerdr/internal/usage"
)

// The tokens a tab has used, for the bottom bar: those of the
// conversations of all the agents that have worked in it, the tab's own,
// those beside it and its reviewers, closed ones too (state.Tab.Past),
// each read from its log by agents.SessionTokens. That reads the logs in
// the background, only what was added since the last look, and core keeps
// the sum on the tab, where a client, on this machine or another, reads it
// with the rest. Codex's logs also carry its account's limits, which the
// same look keeps as CodexLimits.

// TokensEvery is how often the tabs' agents' logs are read again.
const TokensEvery = 30 * time.Second

// maxPast is how many ended conversations a tab keeps.
const maxPast = 500

// TabTokens are the tokens a tab's agents have used. Known is how many of
// them nerdr could count, Kinds of which agents; Unknown how many it could
// not: an agent that keeps no token counts, or a log not found.
type TabTokens struct {
	agents.Tokens
	Known   int           `json:",omitempty"`
	Unknown int           `json:",omitempty"`
	Kinds   []agents.Kind `json:",omitempty"`
}

// tokenSession is one conversation to count.
type tokenSession struct {
	Agent     agents.Kind
	SessionID string
	// Was is what it was last known to have used, for when its log cannot
	// be read: an ended conversation's, as saved.
	Was *agents.Tokens
}

func (s tokenSession) key() string { return string(s.Agent) + ":" + s.SessionID }

// tokenSessions are the conversations of t's agents, its ended ones as
// well, each once.
func tokenSessions(t *Tab) []tokenSession {
	var out []tokenSession
	seen := map[string]bool{}
	add := func(s tokenSession) {
		if s.SessionID != "" && seen[s.key()] {
			return
		}
		seen[s.key()] = true
		out = append(out, s)
	}
	for _, p := range t.Panes() {
		a := p.A
		if a == nil {
			continue
		}
		// One with no conversation yet has used nothing, unless it was
		// given work: then it is one nerdr cannot count.
		if a.SessionID != "" || a.Tasked || a.Begun || a.Last != "" || len(a.Prompts) > 0 {
			add(tokenSession{Agent: a.Agent, SessionID: a.SessionID})
		}
		for k, id := range a.Sessions {
			if k != a.Agent || id != a.SessionID {
				add(tokenSession{Agent: k, SessionID: id})
			}
		}
	}
	for _, ps := range t.Past {
		add(tokenSession{Agent: ps.Agent, SessionID: ps.SessionID, Was: ps.Tokens})
	}
	return out
}

// sessionTokens counts one conversation, falling back on what it was last
// known to have used. ok is false when it cannot be counted at all.
func sessionTokens(s tokenSession) (agents.Tokens, bool) {
	if s.SessionID != "" {
		if n, err := agents.SessionTokens(s.Agent, s.SessionID); err == nil {
			return n, true
		}
	}
	if s.Was != nil {
		return *s.Was, true
	}
	return agents.Tokens{}, false
}

// sumTokens adds up the tokens of each conversation, of the agents kinds.
func sumTokens(kinds []agents.Kind, tokens []agents.Tokens, counted []bool) TabTokens {
	var c TabTokens
	for i, n := range tokens {
		if !counted[i] {
			c.Unknown++
			continue
		}
		c.Known++
		c.Tokens = c.Tokens.Add(n)
		if !slices.Contains(c.Kinds, kinds[i]) {
			c.Kinds = append(c.Kinds, kinds[i])
		}
	}
	slices.Sort(c.Kinds)
	return c
}

// tokensMsg is what the tabs' agents have used, by the tab's id, each
// conversation counted, by tokenSession.key, and the newest of codex's
// limits in their logs.
type tokensMsg struct {
	tabs        map[string]TabTokens
	counted     map[string]agents.Tokens
	models      map[string]string // by tokenSession.key
	codex       *usage.Report
	codexAt, at time.Time
}

// lookAtTokens reads what the tabs' agents have used, and their models,
// every TokensEvery and once an agent's turn is over, one look at a time.
func (m *Core) lookAtTokens(now time.Time) Cmd {
	if m.tokensBusy || !m.tokensSoon && now.Sub(m.tokensAt) < TokensEvery {
		return nil
	}
	m.tokensBusy, m.tokensSoon = true, false
	byTab := map[string][]tokenSession{}
	for _, t := range m.Tabs {
		byTab[t.ID] = tokenSessions(t)
	}
	running := m.modelSessions()
	return func() Event {
		ev := tokensMsg{tabs: map[string]TabTokens{}, counted: map[string]agents.Tokens{}, models: map[string]string{}, at: now}
		for id, ss := range byTab {
			kinds := make([]agents.Kind, len(ss))
			tokens, counted := make([]agents.Tokens, len(ss)), make([]bool, len(ss))
			for i, s := range ss {
				kinds[i] = s.Agent
				tokens[i], counted[i] = sessionTokens(s)
				if counted[i] && s.SessionID != "" {
					ev.counted[s.key()] = tokens[i]
				}
				if s.Agent != agents.Codex || s.SessionID == "" {
					continue
				}
				if r, at, ok := agents.CodexLimitsIn(s.SessionID); ok && at.After(ev.codexAt) {
					ev.codex, ev.codexAt = &r, at
				}
			}
			ev.tabs[id] = sumTokens(kinds, tokens, counted)
		}
		for _, s := range running {
			if name := agents.SessionModel(s.Agent, s.SessionID); name != "" {
				ev.models[s.key()] = name
			}
		}
		return ev
	}
}

func (m *Core) onTokens(ev tokensMsg) {
	m.tokensBusy, m.tokensAt = false, ev.at
	if m.counted == nil {
		m.counted = map[string]agents.Tokens{}
	}
	for k, n := range ev.counted {
		m.counted[k] = n
	}
	for id, c := range ev.tabs {
		if t := m.TabByID(id); t != nil {
			t.Tokens = c
		}
	}
	for _, t := range m.Tabs {
		for _, p := range t.Panes() {
			if p.A == nil {
				continue
			}
			s := tokenSession{Agent: p.A.Agent, SessionID: p.A.SessionID}
			if name := ev.models[s.key()]; name != "" {
				p.A.LogModel = LogModel{Agent: s.Agent, SessionID: s.SessionID, Name: name}
			}
		}
	}
	if ev.codex != nil && ev.codexAt.After(m.CodexAt) {
		m.CodexLimits, m.CodexAt = ev.codex, ev.codexAt
	}
}

// endSession keeps a's conversation of kind k, sessionID, among those of
// its tab that are over, with what it was last known to have used.
func (m *Core) endSession(a *Tab, k agents.Kind, sessionID string) {
	if sessionID == "" {
		return
	}
	o := a.Owner()
	for _, p := range o.Past {
		if p.Agent == k && p.SessionID == sessionID {
			return
		}
	}
	ps := state.PastSession{Agent: k, SessionID: sessionID}
	if n, ok := m.counted[tokenSession{Agent: k, SessionID: sessionID}.key()]; ok {
		ps.Tokens = &n
	}
	o.Past = append(o.Past, ps)
	if n := len(o.Past); n > maxPast {
		o.Past = o.Past[n-maxPast:]
	}
}

// endSessions keeps all of a's conversations among its tab's that are
// over, as a leaves it.
func (m *Core) endSessions(a *Tab) {
	m.endSession(a, a.Agent, a.SessionID)
	for k, id := range a.Sessions {
		m.endSession(a, k, id)
	}
}
