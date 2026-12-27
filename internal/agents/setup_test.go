package agents

import "testing"

func TestSetupPart(t *testing.T) {
	for path, want := range map[string]string{
		"CLAUDE.md":                           "instructions",
		"web/AGENTS.md":                       "instructions",
		"web/claude.md":                       "instructions", // the same file on macOS
		".mcp.json":                           "MCP servers",
		".nerdr.toml":                         "nerdr's setup",
		"opencode.json":                       "settings",
		".claude/settings.json":               "settings, permissions and hooks",
		".claude/hooks/dist/check.js":         "hooks",
		".claude/hooks/node_modules/x/a.js":   "hooks",
		".claude/skills/build/SKILL.md":       "skills",
		".claude/CLAUDE.md":                   "instructions",
		".claude/other.txt":                   "settings",
		"web/.claude/agents/reviewer.md":      "subagents",
		".claude-plugin/plugin.json":          "plugins",
		".codex/config.toml":                  "settings",
		".cursor/rules/go.mdc":                "instructions",
		".agents/hooks.json":                  "hooks",
		".github/copilot-instructions.md":     "instructions",
		".github/hooks/check.json":            "hooks",
		".github/mcp.json":                    "MCP servers",
		".github/copilot/settings.json":       "settings, permissions and hooks",
		".github/allowed_models.txt":          "settings",
		".github/lsp.json":                    "settings",
		".github/plugin/marketplace.json":     "plugins",
		".github/workflows/mcp.json":          "",
		".geminiignore":                       "files kept from the agent",
		"web/.cursorignore":                   "files kept from the agent",
		".gitignore":                          "",
		".github/workflows/ci.yml":            "",
		"node_modules/pkg/CLAUDE.md":          "",
		"node_modules/pkg/.claude/hooks/a.sh": "",
		"internal/agents/agents.go":           "",
		"docs/claude.mdx":                     "",
		"skills/nerdr-send/SKILL.md":          "",
		".claude":                             "", // a file, not the folder
		"":                                    "",
	} {
		if got := SetupPart(path); got != want {
			t.Errorf("SetupPart(%q) = %q, want %q", path, got, want)
		}
	}
}
