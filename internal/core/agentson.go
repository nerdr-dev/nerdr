package core

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/config"
)

// The agents whose commands are on the PATH, looked for on the client's
// PATH (BaseEnv), as the agents core starts get it, and kept in core's
// state for the client to read: it may be on another machine. They are
// looked for as core starts (FindAgents), and then away from the loop
// every AgentsEvery, at once when a client connects or the agents'
// config changes.

// AgentsEvery is how often the agents are looked for again: one installed
// meanwhile is then offered.
const AgentsEvery = 30 * time.Second

// agentsFoundMsg is the agents found on the PATH.
type agentsFoundMsg struct {
	kinds []agents.Kind
	at    time.Time
}

// Available is the agents whose commands are on the PATH, the ones nerdr
// knows first; see agents.Available. A core never looked for them yet
// looks now, keeping nothing: a program looks as it starts, and a client
// gets them with core's state, so this is a test's core.
func (m *Core) Available() []agents.Kind {
	if m.AgentsAt.IsZero() {
		return agents.AvailableIn(m.Cfg.Agents, envPath(m.BaseEnv()))
	}
	return m.Agents
}

// NewTabAgent is the agent a new tab starts with when no other is picked:
// the config's new_tab_agent, or the first one found, "" when there is
// none. missing is the one the config names when it is not found, and the
// first stands in for it.
func (m *Core) NewTabAgent() (k, missing agents.Kind) {
	avail := m.Available()
	// "first" is never an agent's name here, even where one is called so.
	if want := agents.Kind(m.Cfg.NewTabAgent); want != "" && want != config.FirstAgent {
		if slices.Contains(avail, want) {
			return want, ""
		}
		missing = want
	}
	if len(avail) > 0 {
		k = avail[0]
	}
	return k, missing
}

// ConfirmNewTabAgent is whether the user is asked which agent a new tab
// starts with: as the config says, and always when the agent it names is
// not found, so that another is never started in its place unasked.
func (m *Core) ConfirmNewTabAgent() bool {
	_, missing := m.NewTabAgent()
	return missing != "" || m.Cfg.ConfirmNewTabAgent == nil || *m.Cfg.ConfirmNewTabAgent
}

// FindAgents looks for the agents now: as core starts, before its loop
// runs, without Mu. A client may connect meanwhile and set ClientEnv, so
// what to look for, and on which PATH, is read under Mu, the PATH then
// searched without it.
func (m *Core) FindAgents() {
	m.Mu.Lock()
	specs, path := maps.Clone(m.Cfg.Agents), envPath(m.BaseEnv())
	m.Mu.Unlock()
	kinds := agents.AvailableIn(specs, path)
	m.Mu.Lock()
	m.Agents, m.AgentsAt = kinds, time.Now()
	m.Mu.Unlock()
}

// LookForAgentsSoon has the agents looked for at the next InfoTick: a
// client with another PATH has come, or the config changed.
func (m *Core) LookForAgentsSoon() { m.agentsSoon = true }

// lookForAgents looks for the agents away from the loop, when it is time
// to; see AgentsEvery.
func (m *Core) lookForAgents(now time.Time) Cmd {
	if !m.agentsSoon && !m.AgentsAt.IsZero() && now.Sub(m.AgentsAt) < AgentsEvery {
		return nil
	}
	m.agentsSoon = false
	specs, path := maps.Clone(m.Cfg.Agents), envPath(m.BaseEnv())
	return func() Event { return agentsFoundMsg{agents.AvailableIn(specs, path), now} }
}

func (m *Core) onAgentsFound(ev agentsFoundMsg) {
	m.AgentsAt = ev.at
	if !slices.Equal(m.Agents, ev.kinds) {
		m.Agents = ev.kinds
	}
}

// envPath is PATH in env.
func envPath(env []string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(env[i], "PATH="); ok {
			return v
		}
	}
	return ""
}
