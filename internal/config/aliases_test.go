package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nerdr-dev/nerdr/internal/agents"
)

func TestFindAlias(t *testing.T) {
	gpt := Alias{Agent: agents.Codex, Model: "m", Effort: "high"}
	c := Config{Aliases: map[string]Alias{"chatgpt": gpt, "codex": gpt, "other_": gpt, "empty": {}}}
	for _, n := range []string{"chatgpt", "ChatGPT", "chat gpt", "chat-gpt", " Chat_GPT "} {
		if name, a, ok := c.FindAlias(n); !ok || a != gpt || name != "chatgpt" {
			t.Errorf("%q: %q %+v %v", n, name, a, ok)
		}
	}
	for _, n := range []string{"", "codex", "Codex", "empty", "chatgp", "other", "other_"} {
		if _, _, ok := c.FindAlias(n); ok {
			t.Errorf("%q is an alias", n)
		}
	}
}

func TestCheckAlias(t *testing.T) {
	c := Config{Aliases: map[string]Alias{"chatgpt": {Agent: agents.Codex}}}
	ok := Alias{Agent: agents.Codex, Model: "gpt-6.3-astra", Effort: "xhigh"}
	for _, n := range []string{"chatgpt", "gpt", "blå"} {
		if err := c.CheckAlias(n, ok); err != nil {
			t.Errorf("%s: %v", n, err)
		}
	}
	for _, n := range []string{"", "a b", "$(x)", "a;b", "-x", "codex", "other", "first", "Chat-GPT", "other_", "Fi-rst", "co_dex"} {
		if c.CheckAlias(n, ok) == nil {
			t.Errorf("%q taken", n)
		}
	}
	for _, a := range []Alias{{}, {Agent: "nope"}, {Agent: agents.Codex, Model: "--x"}, {Agent: agents.Codex, Model: "a b"},
		{Agent: agents.Codex, Effort: "a b"}, {Agent: agents.OpenCode, Effort: "high"}, {Agent: agents.Cursor, Effort: "high"}} {
		if c.CheckAlias("x", a) == nil {
			t.Errorf("%+v taken", a)
		}
	}
}

// TestAliasEdits: an alias written by hand as a table of its own is
// replaced, and removed, as one written inline is.
func TestAliasEdits(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Dir(Path()), 0o755); err != nil {
		t.Fatal(err)
	}
	file := "shell = \"zsh\"\n\n[aliases.gpt]\nagent = \"codex\"\n\n[review]\nrounds = 3\n"
	if err := os.WriteFile(Path(), []byte(file), 0o644); err != nil {
		t.Fatal(err)
	}
	want := Alias{Agent: agents.Codex, Model: "m", Effort: "high"}
	if err := SetKey("aliases", "gpt", want.Table()); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(); err != nil || c.Aliases["gpt"] != want || c.Review.Rounds != 3 || c.Shell != "zsh" {
		t.Fatalf("%+v %v", c.Aliases, err)
	}
	if err := SetKey("aliases", "gpt", ""); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(); err != nil || len(c.Aliases) != 0 || c.Review.Rounds != 3 {
		t.Fatalf("%+v %v", c.Aliases, err)
	}
}
