package core

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/config"
	"github.com/nerdr-dev/nerdr/internal/hooks"
)

func aliasCore() *Core {
	m := &Core{Agents: []agents.Kind{agents.Claude, agents.Codex}}
	m.AgentsAt = m.AgentsAt.AddDate(2026, 0, 0)
	m.Cfg.Aliases = map[string]config.Alias{
		"chatgpt": {Agent: agents.Codex, Model: "gpt-6.3-astra", Effort: "high"},
		"bad":     {Agent: agents.Cursor, Effort: "high"},
	}
	m.AgentModels = map[agents.Kind]ModelList{agents.Codex: {At: time.Now(),
		Models: []agents.AgentModel{{ID: "gpt-6.3-astra"}, {ID: "gpt-6.2-sol"}}}}
	return m
}

func TestAgentNamed(t *testing.T) {
	m := aliasCore()
	gpt := Reviewer{Kind: agents.Codex, Model: "gpt-6.3-astra", Effort: "high"}
	for _, c := range []struct {
		name, model string
		want        Reviewer
	}{
		{"chatgpt", "", gpt},
		{"Chat GPT", "", gpt},
		{"codex", "chatgpt", gpt}, // taken for a model
		{"chatgpt", "gpt-6.2-sol", Reviewer{Kind: agents.Codex, Model: "gpt-6.2-sol", Effort: "high"}},
		{"claude", "chatgpt", Reviewer{Kind: agents.Claude, Model: "chatgpt"}}, // another kind's
		{"Codex", "", Reviewer{Kind: agents.Codex}},
		{"", "", Reviewer{}},
	} {
		if got, err := m.AgentNamed(c.name, c.model); err != nil || got != c.want {
			t.Errorf("%q %q: %+v %v, want %+v", c.name, c.model, got, err, c.want)
		}
	}
	if _, err := m.AgentNamed("bad", ""); err == nil || !strings.Contains(err.Error(), "alias bad") {
		t.Errorf("bad: %v", err)
	}
}

// TestReviewByAlias: a review asked for by an alias is by its agent, with
// its model and effort, and the command for another names the alias.
func TestReviewByAlias(t *testing.T) {
	m := aliasCore()
	tb := &Tab{}
	tb.ID, tb.Agent, tb.Light = "a", agents.Claude, StWorking
	m.Tabs = []*Tab{tb}
	ask := func(kind string) hooks.Answer {
		reply := make(chan hooks.Answer, 1)
		m.OnReady(hooks.Report{Method: hooks.RequestReview, Pane: tb.HookKey(), Reply: reply, Reviewers: []hooks.Reviewer{{Kind: kind}}})
		return <-reply
	}
	want := Reviewer{Kind: agents.Codex, Model: "gpt-6.3-astra", Effort: "high"}
	if a := ask("chat gpt"); a.Err != "" || a.Text != "codex reviews with gpt-6.3-astra at effort high" {
		t.Fatalf("answer %+v", a)
	}
	if a := tb.ReviewAsk; a == nil || !slices.Equal(a.By, []Reviewer{want}) {
		t.Fatalf("ask %+v", a)
	}
	if a := ask("chatgp"); !strings.Contains(a.Text, "chatgpt (an alias for codex (gpt-6.3-astra, effort high))") {
		t.Errorf("the aliases are not named: %+v", a)
	}

	r := &Tab{}
	r.Agent, r.Model, r.Effort = want.Kind, want.Model, want.Effort
	if args := m.SpecsFor(r)[agents.Codex].Args; !slices.Equal(args, []string{"--model", "gpt-6.3-astra", "-c", "model_reasoning_effort=high"}) {
		t.Errorf("args %q", args)
	}

	m.Cfg.Review.Agent = "chatgpt"
	if by := m.ReviewPick(tb); by != want {
		t.Errorf("the config's: %+v", by)
	}
}

// TestAskAgainIsTheSame: the command for another review names the same
// agent, model and effort, also where no alias has just those any more, or
// the model is called as an alias is.
func TestAskAgainIsTheSame(t *testing.T) {
	m := aliasCore()
	m.Cfg.Aliases["opus"] = config.Alias{Agent: agents.Claude, Model: "claude-opus-5-6", Effort: "max"}
	for _, want := range []Reviewer{
		{Kind: agents.Codex, Model: "gpt-6.3-astra", Effort: "high"},
		{Kind: agents.Codex, Model: "gpt-6.2-sol", Effort: "high"},
		{Kind: agents.Codex, Effort: "low"},
		{Kind: agents.Codex, Model: "gpt-6.2-sol"},
		{Kind: agents.Claude, Model: "opus"},
		{Kind: agents.Claude, Model: "opus", Effort: "low"},
		{Kind: agents.Claude},
	} {
		r := &Tab{}
		r.Agent, r.Model, r.Effort = want.Kind, want.Model, want.Effort
		_, args, _ := strings.Cut(askAgain([]*Seat{{R: r}}), "request-review ")
		args, exact := strings.CutSuffix(args, " --exact")
		var named hooks.Reviewer
		words := strings.Fields(args)
		for i := 0; i+1 < len(words); i += 2 {
			switch words[i] {
			case "--agent":
				named.Kind = words[i+1]
			case "--model":
				named.Model = words[i+1]
			case "--effort":
				named.Effort = words[i+1]
			}
		}
		rep := hooks.Report{Exact: exact}
		if got, isExact, err := m.reviewerNamed(rep, named); err != nil || got != want || isExact != exact {
			t.Errorf("%s: %+v %v, want %+v", args, got, err, want)
		}
	}
	if w := shellWord("m[effort=high]"); w != "'m[effort=high]'" {
		t.Error(w)
	}
	if _, _, err := m.reviewerNamed(hooks.Report{}, hooks.Reviewer{Kind: "cursor", Effort: "high"}); err == nil {
		t.Error("an effort for cursor taken")
	}
}

// TestBadConfigAgent: a default reviewer or tester that is an alias that
// cannot be used, or is gone, is told of, and another takes its place.
func TestBadConfigAgent(t *testing.T) {
	for _, setting := range []string{"bad", "gone", "absent"} {
		m := aliasCore()
		m.Cfg.Aliases["absent"] = config.Alias{Agent: agents.Gemini, Model: "neon"}
		m.Cfg.Review.Agent, m.Cfg.Tester.Agent = setting, setting
		tb := &Tab{}
		tb.ID, tb.Name, tb.Agent = "a", "tab", agents.Claude
		m.Tabs = []*Tab{tb}
		want := Reviewer{Kind: agents.Codex}
		if r, ts := m.ReviewPick(tb), m.TesterPick(tb); r != want || ts != want {
			t.Errorf("%s: %+v, %+v", setting, r, ts)
		}
		var said []string
		m.Observe = func(ev Event) { said = append(said, fmt.Sprintf("%+v", ev)) }
		m.noteBadConfigAgent(tb, "review", setting, want.Kind)
		spec := TesterSpec{}
		m.testerRefusal(tb, &spec)
		if all := strings.Join(said, "\n"); !strings.Contains(all, "[review]") || !strings.Contains(all, "[tester]") || spec.Kind != agents.Codex {
			t.Errorf("%s: %+v, said %s", setting, spec, all)
		}
	}
}

// TestAliasModelIsExact: an alias's model is not looked for among those
// listed, which it may be missing from, neither the first time nor when the
// same reviewer is asked for again; "default" is the agent's own effort.
func TestAliasModelIsExact(t *testing.T) {
	m := aliasCore()
	m.Cfg.Aliases["six"] = config.Alias{Agent: agents.Codex, Model: "gpt-6", Effort: "default"}
	m.AgentModels[agents.Codex] = ModelList{At: time.Now(), Models: []agents.AgentModel{{ID: "gpt-6-mini"}}}
	want := Reviewer{Kind: agents.Codex, Model: "gpt-6"}
	for _, names := range []string{config.NamesByNerdr, config.NamesByAgent} {
		m.Cfg.Review.ModelNames = names
		for _, rep := range []hooks.Report{
			{Reviewers: []hooks.Reviewer{{Kind: "six"}}},
			{Reviewers: []hooks.Reviewer{{Kind: "codex", Model: "gpt-6"}}, Exact: true},
		} {
			tb := &Tab{}
			tb.ID, tb.Agent, tb.Light = "a", agents.Claude, StWorking
			m.Tabs = []*Tab{tb}
			reply := make(chan hooks.Answer, 1)
			rep.Method, rep.Pane, rep.Reply = hooks.RequestReview, tb.HookKey(), reply
			m.OnReady(rep)
			if a := <-reply; a.Err != "" || tb.ReviewAsk == nil || !slices.Equal(tb.ReviewAsk.By, []Reviewer{want}) {
				t.Errorf("%s, %+v: %+v, %+v", names, rep.Reviewers, a, tb.ReviewAsk)
			}
		}
		o, _ := testerTab(m, t.TempDir(), agents.Claude, false)
		cmd := m.onTester(hooks.Report{Method: hooks.Tester, Pane: o.HookKey(), Kind: "six"}, false)
		if cmd == nil {
			t.Fatal("no tester")
		}
		if ev, ok := cmd().(testerLook); !ok || ev.Spec.Kind != want.Kind || ev.Spec.Model != want.Model || ev.Spec.Effort != "" {
			t.Errorf("%s: tester %+v", names, ev.Spec)
		}
	}
}

// TestReviewArgsGiveWay: a model or an effort in [review.args] does not
// undo the reviewer's own, on the command line it is started with.
func TestReviewArgsGiveWay(t *testing.T) {
	m := aliasCore()
	m.Cfg.Review.Args = map[agents.Kind][]string{agents.Codex: {"-c", "model_reasoning_effort=low", "-m", "old", "--sandbox", "read-only"}}
	line := func(by Reviewer) string {
		r := &Tab{}
		r.Agent, r.Model, r.Effort = by.Kind, by.Model, by.Effort
		return strings.Join(append(m.SpecsFor(r)[by.Kind].Args, m.reviewArgs(by)...), " ")
	}
	if got := line(Reviewer{Kind: agents.Codex, Model: "new", Effort: "high"}); got != "--model new -c model_reasoning_effort=high --sandbox read-only" {
		t.Error(got)
	}
	if got := line(Reviewer{Kind: agents.Codex}); got != "-c model_reasoning_effort=low -m old --sandbox read-only" {
		t.Error(got)
	}
}

// TestScheduleAlias: a task added with an alias is kept with what it stands
// for; an effort named beside it goes in place of the alias's.
func TestScheduleAlias(t *testing.T) {
	m, _ := scheduleCore(t)
	m.Agents, m.AgentsAt = []agents.Kind{agents.Claude, agents.Codex}, time.Now()
	m.Cfg.Aliases = aliasCore().Cfg.Aliases
	for _, c := range []struct{ effort, want string }{{"", "high"}, {"low", "low"}, {agents.OwnEffort, ""}} {
		reply := make(chan hooks.Answer, 1)
		m.OnSchedule(hooks.Report{Method: hooks.Schedule, Pane: m.Tabs[0].HookKey(), What: hooks.ScheduleAdd, When: "wed 10:00",
			Text: "go", Kind: "chat gpt", Effort: c.effort, Reply: reply})
		if a := <-reply; a.Err != "" {
			t.Fatalf("effort %q: %s", c.effort, a.Err)
		}
		if s := m.Schedules[len(m.Schedules)-1]; s.Agent != "codex" || s.Model != "gpt-6.3-astra" || s.Effort != c.want {
			t.Errorf("effort %q: %+v", c.effort, s)
		}
	}
}

// TestAliasEffort: opencode takes an effort only with a model, and an
// effort is in small letters however the config has it.
func TestAliasEffort(t *testing.T) {
	m := aliasCore()
	m.Cfg.Aliases["max"] = config.Alias{Agent: agents.Claude, Effort: "Max"}
	if by, err := m.AgentNamed("max", ""); err != nil || by.Effort != "max" {
		t.Errorf("%+v, %v", by, err)
	}
	oc := hooks.Reviewer{Kind: "opencode", Effort: "high"}
	if _, _, err := m.reviewerNamed(hooks.Report{}, oc); err == nil {
		t.Error("an effort for opencode without a model taken")
	}
	oc.Model = "a/b"
	if by, _, err := m.reviewerNamed(hooks.Report{}, oc); err != nil || by.Effort != "high" {
		t.Errorf("%+v, %v", by, err)
	}
	m.Cfg.Review.Models = map[agents.Kind]string{agents.OpenCode: "a/b"}
	oc.Model = ""
	if _, _, err := m.reviewerNamed(hooks.Report{}, oc); err != nil {
		t.Errorf("with the model of [review.models]: %v", err)
	}
}
