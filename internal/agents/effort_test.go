package agents

import (
	"slices"
	"testing"
)

// TestEffortReplacesTheConfigs: every way an effort can be given in the
// config's args is taken out for the one given.
func TestEffortReplacesTheConfigs(t *testing.T) {
	for _, c := range []struct {
		k          Kind
		args, want []string
	}{
		{Claude, []string{"--effort", "low", "--model", "opus"}, []string{"--model", "opus", "--effort", "high"}},
		{Copilot, []string{"--effort=low", "-x"}, []string{"-x", "--reasoning-effort", "high"}},
		{Antigravity, nil, []string{"--effort", "high"}},
		{Codex, []string{"-c", "model_reasoning_effort=low", "-c", "a=b", "--config=model_reasoning_effort=max", "-cmodel_reasoning_effort=low", "-c", "model_reasoning_effort = 1"},
			[]string{"-c", "a=b", "-c", "model_reasoning_effort=high"}},
		{Cursor, []string{"-x"}, []string{"-x"}}, // not known how
	} {
		specs := map[Kind]Spec{c.k: {Args: c.args}}
		if got := WithEffort(specs, c.k, "high")[c.k].Args; !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.k, got, c.want)
		}
		if !slices.Equal(specs[c.k].Args, c.args) {
			t.Errorf("%s: the config's own args changed", c.k)
		}
	}
	if got := WithEffort(nil, Claude, "high")[Claude]; !slices.Equal(got.Command, []string{"claude"}) {
		t.Errorf("no config: %+v", got)
	}
}
