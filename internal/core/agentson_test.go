package core

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/config"
)

// TestAgentsAreLookedForOnTheClientsPath: core looks for the agents on
// the PATH of the client that connected, as the agents it starts get it,
// keeps what it found for the client, and looks again every AgentsEvery,
// or at once when told to.
func TestAgentsAreLookedForOnTheClientsPath(t *testing.T) {
	bin := t.TempDir()
	put := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	put("fakeone")
	t.Setenv("PATH", t.TempDir()) // core's own: none there
	c := &Core{Cfg: config.Config{Agents: map[agents.Kind]agents.Spec{
		"one": {Command: []string{"fakeone"}},
		"two": {Command: []string{"faketwo"}},
	}}, ClientEnv: []string{"PATH=relative:" + bin}}

	c.FindAgents()
	if got := c.Available(); !slices.Equal(got, []agents.Kind{"one"}) {
		t.Fatalf("found %v on the client's PATH", got)
	}
	now := c.AgentsAt
	if c.lookForAgents(now.Add(time.Second)) != nil {
		t.Fatal("looked again before AgentsEvery")
	}

	put("faketwo")
	c.LookForAgentsSoon()
	cmd := c.lookForAgents(now.Add(time.Second))
	if cmd == nil {
		t.Fatal("told to look soon, it did not")
	}
	ev := cmd().(agentsFoundMsg)
	c.onAgentsFound(ev)
	if got := c.Available(); !slices.Equal(got, []agents.Kind{"one", "two"}) {
		t.Fatalf("found %v once two was installed", got)
	}
	if c.lookForAgents(now.Add(2*time.Second)) != nil {
		t.Fatal("looked again at once after looking")
	}
	if c.lookForAgents(ev.at.Add(AgentsEvery)) == nil {
		t.Fatal("did not look again after AgentsEvery")
	}
}

// TestFindAgentsWhileAClientConnects: a client connecting as core starts
// sets ClientEnv under Mu while FindAgents looks; FindAgents reads it
// under Mu too, so the race detector finds nothing.
func TestFindAgentsWhileAClientConnects(t *testing.T) {
	c := &Core{Cfg: config.Config{Agents: map[agents.Kind]agents.Spec{
		"one": {Command: []string{"fakeone"}},
	}}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 200 {
			c.Mu.Lock()
			c.ClientEnv = []string{"PATH=/nowhere/" + string(rune('a'+i%26))}
			c.Cfg.Agents = map[agents.Kind]agents.Spec{"one": {Command: []string{"fakeone"}}}
			c.Mu.Unlock()
		}
	}()
	for range 50 {
		c.FindAgents()
	}
	<-done
}

// TestNewTabAgent: a new tab starts with the config's agent, or the first
// found; it is asked about unless the config says not to, and always when
// the config's agent is not there.
func TestNewTabAgent(t *testing.T) {
	no, yes := false, true
	for _, c := range []struct {
		name    string
		agent   string
		confirm *bool
		found   []agents.Kind
		want    agents.Kind
		missing agents.Kind
		asks    bool
	}{
		{"a core of an older config", "", nil, []agents.Kind{"claude", "codex"}, "claude", "", true},
		{"the first", "first", &no, []agents.Kind{"claude", "codex"}, "claude", "", false},
		{"one named", "codex", &yes, []agents.Kind{"claude", "codex"}, "codex", "", true},
		{"one named, not asked", "codex", &no, []agents.Kind{"claude", "codex"}, "codex", "", false},
		{"one not found", "gemini", &no, []agents.Kind{"claude", "codex"}, "claude", "gemini", true},
		{"an agent called first", "first", &no, []agents.Kind{"claude", "first"}, "claude", "", false},
		{"none found", "first", &no, nil, "", "", false},
	} {
		m := &Core{Cfg: config.Config{NewTabAgent: c.agent, ConfirmNewTabAgent: c.confirm}, Agents: c.found, AgentsAt: time.Now()}
		if k, missing := m.NewTabAgent(); k != c.want || missing != c.missing {
			t.Errorf("%s: %q, missing %q; want %q, missing %q", c.name, k, missing, c.want, c.missing)
		}
		if got := m.ConfirmNewTabAgent(); got != c.asks {
			t.Errorf("%s: asks %v, want %v", c.name, got, c.asks)
		}
	}
}
