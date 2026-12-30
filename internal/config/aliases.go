package config

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/nerdr-dev/nerdr/internal/agents"
)

// Alias is a name of the user's own for an agent, with the model and the
// reasoning effort it is started with: a line of the [aliases] table,
//
//	chatgpt = { agent = "codex", model = "gpt-6.3-astra", effort = "high" }
//
// It is given wherever an agent to start is named. Model and Effort are ""
// for those the agent starts with otherwise.
type Alias struct {
	Agent  agents.Kind `toml:"agent"`
	Model  string      `toml:"model"`
	Effort string      `toml:"effort"`
}

// aliasKey is an alias's name as it is looked for: "Chat GPT" and
// "chat-gpt" are chatgpt.
func aliasKey(name string) string {
	return strings.NewReplacer(" ", "", "-", "", "_", "").Replace(strings.ToLower(name))
}

// reservedAlias reports whether name, however it is spelled, is a value the
// agent settings have a meaning for.
func reservedAlias(name string) bool {
	k := aliasKey(name)
	return k == ReviewOther || k == FirstAgent
}

// FindAlias is the alias called name, and its name in the config, spelled exactly or with other
// capitals, spaces, dashes or underscores. An agent's own name is never an
// alias's: it is that agent.
func (c Config) FindAlias(name string) (string, Alias, bool) {
	name = strings.TrimSpace(name)
	k := agents.Kind(strings.ToLower(name))
	if _, own := c.Agents[k]; name == "" || own || agents.Known(k) || reservedAlias(name) {
		return "", Alias{}, false
	}
	if a, ok := c.Aliases[name]; ok {
		return name, a, a.Agent != ""
	}
	for _, n := range c.AliasNames() {
		if aliasKey(n) == aliasKey(name) {
			return n, c.Aliases[n], true
		}
	}
	return "", Alias{}, false
}

// AliasNames are the names of the aliases that name an agent, sorted.
func (c Config) AliasNames() []string {
	var out []string
	for _, n := range slices.Sorted(maps.Keys(c.Aliases)) {
		if c.Aliases[n].Agent != "" {
			out = append(out, n)
		}
	}
	return out
}

// AliasUsedIn says which settings name the alias called name, however they
// spell it, or "".
func (c Config) AliasUsedIn(name string) string {
	var in []string
	for _, s := range []struct{ table, agent string }{{"review", c.Review.Agent}, {"tester", c.Tester.Agent}} {
		if n, _, ok := c.FindAlias(s.agent); ok && n == name {
			in = append(in, "agent in ["+s.table+"]")
		}
	}
	return strings.Join(in, " and ")
}

// aliasName is what an alias's name may be, and aliasModel
// its model: they go on command lines, an agent's or nerdr's.
var (
	aliasName  = regexp.MustCompile(`^[\p{L}\p{N}_][\p{L}\p{N}_.-]*$`)
	aliasModel = regexp.MustCompile(`^[\p{L}\p{N}_@][\p{L}\p{N}_.:/@+=,\[\]-]*$`)
)

// CheckAlias is why name cannot be an alias for a, or nil.
func (c Config) CheckAlias(name string, a Alias) error {
	k := agents.Kind(strings.ToLower(name))
	_, own := c.Agents[k]
	_, knows := c.Agents[a.Agent]
	switch {
	case !aliasName.MatchString(name) || len(name) > 40 || aliasKey(name) == "":
		return errors.New("an alias's name is one word, of at most 40 characters")
	case own || agents.Known(k) || agents.Known(agents.Kind(aliasKey(name))) || reservedAlias(name):
		return fmt.Errorf("%s has a meaning already: give the alias another name", name)
	case a.Agent == "":
		return errors.New("say which agent it is, as agent=codex")
	case !knows && !agents.Known(a.Agent):
		return fmt.Errorf("there is no agent %q", a.Agent)
	case a.Model != "" && (!aliasModel.MatchString(a.Model) || len(a.Model) > 100):
		return errors.New("model is not a model's name")
	case a.Model != "" && !agents.TakesModel(a.Agent):
		return fmt.Errorf("nerdr does not know how to give %s a model", a.Agent)
	case a.Effort != "" && !agents.ValidEffort(strings.ToLower(a.Effort)):
		return errors.New("effort is a word, such as high")
	case a.Effort != "" && !agents.TakesEffort(a.Agent):
		return fmt.Errorf("nerdr does not know how to give %s an effort", a.Agent)
	case a.Effort != "" && a.Model == "" && agents.EffortNeedsModel(a.Agent):
		return fmt.Errorf("%s takes an effort only with a model: name one too", a.Agent)
	}
	for _, n := range c.AliasNames() {
		if n != name && aliasKey(n) == aliasKey(name) {
			return fmt.Errorf("it is too like the alias %s", n)
		}
	}
	return nil
}

// Table is a as the config file writes it.
func (a Alias) Table() string {
	parts := []string{"agent = " + Quote(string(a.Agent))}
	if a.Model != "" {
		parts = append(parts, "model = "+Quote(a.Model))
	}
	if a.Effort != "" {
		parts = append(parts, "effort = "+Quote(a.Effort))
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}
