package core

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/config"
)

// AgentNamed is the agent someone named as name, with model when that is
// not "": a kind, or an alias of the user's ([aliases]), which has a model
// and an effort with it. A model named beside an alias goes in place of the
// alias's. An alias named as the model of its own kind ("codex" with the
// model "chatgpt") is the alias too: an agent passing on what the user said
// can take it for either. A name that is neither is given back as a kind,
// for the caller to refuse as it does others.
func (m *Core) AgentNamed(name, model string) (Reviewer, error) {
	by, _, err := m.agentNamed(name, model)
	return by, err
}

// agentNamed is AgentNamed; exact is set when the model is the alias's: the
// agent's own name for it, not one to look for (ResolveModel).
func (m *Core) agentNamed(name, model string) (by Reviewer, exact bool, err error) {
	by = Reviewer{Kind: agents.Kind(strings.ToLower(strings.TrimSpace(name))), Model: model}
	n, a, ok := m.Cfg.FindAlias(name)
	if !ok {
		if n, a, ok = m.Cfg.FindAlias(model); !ok || a.Agent != by.Kind {
			return by, false, nil
		}
		by.Model = ""
	}
	if err := m.Cfg.CheckAlias(n, a); err != nil {
		return by, false, fmt.Errorf("the alias %s in the config's [aliases] cannot be used: %w", n, err)
	}
	if by.Model == "" {
		by.Model, exact = a.Model, a.Model != ""
	}
	by.Kind, by.Effort = a.Agent, strings.ToLower(a.Effort)
	if by.Effort == agents.OwnEffort {
		by.Effort = ""
	}
	return by, exact, nil
}

// configAgent is the agent setting, one in the config that may be an alias,
// names: none for "other", or an error when it is an alias that cannot be
// used, or no name of an agent at all, as when its alias is gone.
func (m *Core) configAgent(setting string) (Reviewer, error) {
	if setting == "" || setting == config.ReviewOther {
		return Reviewer{}, nil
	}
	if _, _, ok := m.Cfg.FindAlias(setting); ok {
		by, err := m.AgentNamed(setting, "")
		if err == nil && !slices.Contains(m.Available(), by.Kind) {
			err = fmt.Errorf("the alias %s is for %s, which is not found here", setting, by.Kind)
		}
		return by, err
	}
	k := agents.Kind(setting)
	if _, own := m.Cfg.Agents[k]; !own && !agents.Known(k) {
		return Reviewer{}, fmt.Errorf("there is no agent or alias %q", setting)
	}
	return Reviewer{Kind: k}, nil
}

// configPick is agent k as setting has it: with the alias's model and
// effort when setting is an alias for k.
func (m *Core) configPick(setting string, k agents.Kind) Reviewer {
	if by, err := m.configAgent(setting); err == nil && by.Kind == k {
		return by
	}
	return Reviewer{Kind: k}
}

// noteBadConfigAgent tells the user when agent in table names none that can
// be used, and that k is taken in its place.
func (m *Core) noteBadConfigAgent(t *Tab, table, setting string, k agents.Kind) {
	if _, err := m.configAgent(setting); err != nil {
		m.Toast(fmt.Sprintf("%s: agent in [%s] cannot be used, %s is taken instead: %v", t.Name, table, k, err))
	}
}

// ReviewPick is who reviews t's work when nobody is named: ReviewKind, as
// the config has it.
func (m *Core) ReviewPick(t *Tab) Reviewer { return m.configPick(m.Cfg.Review.Agent, m.ReviewKind(t)) }

// TesterPick is who tests t's work when nobody is named: TesterKind, as
// the config has it.
func (m *Core) TesterPick(t *Tab) Reviewer { return m.configPick(m.Cfg.Tester.Agent, m.TesterKind(t)) }

// AliasPick is an alias that can be picked, and what it stands for.
type AliasPick struct {
	Name string
	By   Reviewer
}

// AliasPicks are the aliases of agents that are here, by name.
func (m *Core) AliasPicks() []AliasPick {
	var out []AliasPick
	for _, n := range m.Cfg.AliasNames() {
		if by, err := m.AgentNamed(n, ""); err == nil && slices.Contains(m.Available(), by.Kind) {
			out = append(out, AliasPick{Name: n, By: by})
		}
	}
	return out
}

// AgentNames lists what an agent can be named as: the kinds here, and the
// aliases with what each stands for.
func (m *Core) AgentNames() string {
	s := m.KindList()
	for _, a := range m.AliasPicks() {
		s += ", " + a.Name + " (an alias for " + a.By.String() + ")"
	}
	return s
}
