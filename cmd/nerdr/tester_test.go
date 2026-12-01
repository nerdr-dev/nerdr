package main

import (
	"strings"
	"testing"
)

// TestParseTesterArgs: the agent and model the user named, with or
// without "=", and the focus after them; --stop alone; a model without
// its agent, a second agent and unknown options refused.
func TestParseTesterArgs(t *testing.T) {
	for _, c := range []struct {
		args []string
		want testerArgs
		err  string
	}{
		{nil, testerArgs{}, ""},
		{[]string{"--agent", "codex", "--model", "astra 6.2"}, testerArgs{kind: "codex", model: "astra 6.2"}, ""},
		{[]string{"--agent=codex", "--model=gpt-6.2-astra", "the", "retry", "loop"},
			testerArgs{kind: "codex", model: "gpt-6.2-astra", focus: "the retry loop"}, ""},
		{[]string{"The parser's errors."}, testerArgs{focus: "The parser's errors."}, ""},
		{[]string{"--agent", "claude", "-"}, testerArgs{kind: "claude", focus: "-"}, ""},
		{[]string{"--stop"}, testerArgs{stop: true}, ""},
		{[]string{"--model", "astra"}, testerArgs{}, "give --agent before it"},
		{[]string{"--agent", "codex", "--agent", "claude"}, testerArgs{}, "give --agent once"},
		{[]string{"--agent"}, testerArgs{}, "--agent takes a value"},
		{[]string{"--stop", "--agent", "codex"}, testerArgs{}, "--stop takes nothing else"},
		{[]string{"--kind", "codex"}, testerArgs{}, "unknown option --kind"},
		{[]string{strings.Repeat("x", 3000)}, testerArgs{}, "keep it under"},
	} {
		got, err := parseTesterArgs(c.args)
		switch {
		case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)):
			t.Errorf("%q: %+v, %v; want the error %q", c.args, got, err, c.err)
		case c.err == "" && (err != nil || got != c.want):
			t.Errorf("%q: %+v, %v; want %+v", c.args, got, err, c.want)
		}
	}
}
