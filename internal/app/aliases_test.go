package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/config"
	"github.com/nerdr-dev/nerdr/internal/core"

	"github.com/charmbracelet/x/ansi"
)

// TestAliasSettings: an alias is added, changed and taken out in the
// settings dialog, and one that cannot be used is refused there.
func TestAliasSettings(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := testModel(t)
	m.run("s", keyMsg("s"))
	d := m.dialog.(*settings)
	set := func(key, text string) {
		t.Helper()
		d.view(m, 120, 40)
		pickSetting(t, d, "aliases", key)
		m.dialog.key(m, keyMsg("enter"))
		d.input.SetValue(text)
		settle(m, m.dialog.key(m, keyMsg("enter")))
	}
	set("new alias", "chatgpt agent=codex model=gpt-6.3-astra effort=high")
	want := config.Alias{Agent: agents.Codex, Model: "gpt-6.3-astra", Effort: "high"}
	if got := m.home().Core.Cfg.Aliases["chatgpt"]; got != want {
		t.Fatalf("%+v (%s)", got, d.err)
	}
	if v := ansi.Strip(d.view(m, 120, 40)); d.rows[d.cursor].key != "new alias" || !strings.Contains(v, "chatgpt") {
		t.Fatalf("on %+v:\n%s", d.rows[d.cursor], v)
	}
	for _, bad := range []string{"codex agent=claude", "x agent=nope", "x model=y", "chatgpt agent=claude", "x agent=cursor effort=high", "x claude"} {
		set("new alias", bad)
		if d.err == "" || len(m.home().Core.Cfg.Aliases) != 1 {
			t.Errorf("%q taken", bad)
		}
	}
	set("chatgpt", "agent=codex effort=max")
	if got := m.home().Core.Cfg.Aliases["chatgpt"]; got != (config.Alias{Agent: agents.Codex, Effort: "max"}) {
		t.Fatalf("%+v (%s)", got, d.err)
	}
	d.view(m, 120, 40)
	// One in use, however it is spelled there, stays.
	for _, agent := range []*string{&m.home().Core.Cfg.Review.Agent, &m.home().Core.Cfg.Tester.Agent} {
		was := *agent
		*agent = "Chat GPT"
		pickSetting(t, d, "aliases", "chatgpt")
		settle(m, m.dialog.key(m, keyMsg("d")))
		if len(m.home().Core.Cfg.Aliases) != 1 || !strings.Contains(d.err, "pick another") {
			t.Fatalf("taken out in use (%s)", d.err)
		}
		*agent = was
	}
	pickSetting(t, d, "aliases", "new alias")
	if v := ansi.Strip(strings.Join(d.footer(m, 120), "\n")); strings.Contains(v, "d remove") || strings.Contains(v, "d default") {
		t.Fatalf("the line that adds one offers d:\n%s", v)
	}
	pickSetting(t, d, "aliases", "chatgpt")
	if v := ansi.Strip(strings.Join(d.footer(m, 120), "\n")); !strings.Contains(v, "d remove") {
		t.Fatalf("no key to remove it:\n%s", v)
	}
	settle(m, m.dialog.key(m, keyMsg("d")))
	d.view(m, 120, 40)
	if len(m.home().Core.Cfg.Aliases) != 0 || d.rows[d.cursor].heading() {
		t.Fatalf("%+v, on %+v", m.home().Core.Cfg.Aliases, d.rows[d.cursor])
	}
}

// TestPicksFollowTheCursor: with more to pick from than there are rows, the
// one enter starts is on the screen, in a review pane and a tester's.
func TestPicksFollowTheCursor(t *testing.T) {
	for _, command := range []string{"t r", "t e"} {
		m := testModel(t)
		c := &m.home().Core
		c.Agents, c.AgentsAt = []agents.Kind{agents.Claude}, time.Now() // not those of the machine the test is on
		c.Cfg.Aliases = map[string]config.Alias{}
		for i := range 30 {
			c.Cfg.Aliases[fmt.Sprintf("a%02d", i)] = config.Alias{Agent: agents.Claude, Model: fmt.Sprintf("m%02d", i)}
		}
		tb := m.Cur()
		m.runCommand(command)
		p := m.focused(tb)
		n := len(m.reviewPicks(tb))
		if p.Tester {
			n = len(m.testerPicks(tb))
		}
		if n < 30 {
			t.Fatalf("%s: %d to pick from", command, n)
		}
		for i := range n {
			v := ansi.Strip(strings.Join(m.reviewPaneLines(tb, p, 100, 12), "\n"))
			if !strings.Contains(v, fmt.Sprintf("❯ %d  ", i+1)) || !strings.Contains(v, "choose") {
				t.Fatalf("%s: %d is not in view:\n%s", command, i+1, v)
			}
			m.handleKey(keyMsg("down"))
		}
	}
}

// TestPickList: the aliases come before the kinds, and the config's choice
// before them all.
func TestPickList(t *testing.T) {
	c := &core.Core{Agents: []agents.Kind{agents.Claude, agents.Codex}}
	c.AgentsAt = time.Now()
	c.Cfg.Aliases = map[string]config.Alias{"a": {Agent: agents.Claude, Model: "opus"}, "b": {Agent: agents.Codex, Effort: "high"},
		"gone": {Agent: agents.Gemini}}
	names := func(first core.Reviewer) string {
		var out []string
		for _, p := range pickList(c, first, c.Agents, func(core.Reviewer) bool { return true }) {
			out = append(out, pickName(p))
		}
		return strings.Join(out, " | ")
	}
	if got := names(core.Reviewer{Kind: agents.Codex}); got != "codex | a = claude (opus) | b = codex (effort high) | claude" {
		t.Error(got)
	}
	if got := names(core.Reviewer{Kind: agents.Codex, Effort: "high"}); got != "b = codex (effort high) | a = claude (opus) | claude | codex" {
		t.Error(got)
	}
}
