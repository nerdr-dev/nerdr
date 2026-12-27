package agents

import (
	"path"
	"strings"
)

// What of a repository sets up the agents that work in it. A change to one
// of these files changes what the next agent there is told, may do or
// runs, so the review panel marks it.

// setupFiles are such files by name, in whatever folder, in lower case: an
// agent reads those of the folders it comes to. What each sets up is said
// as SetupPart says it.
var setupFiles = map[string]string{
	"claude.md":          "instructions",
	"claude.local.md":    "instructions",
	"agents.md":          "instructions",
	"agents.override.md": "instructions",
	"gemini.md":          "instructions",
	".cursorrules":       "instructions",
	".cursorignore":      "files kept from the agent",
	".geminiignore":      "files kept from the agent",
	".mcp.json":          "MCP servers",
	"opencode.json":      "settings",
	"opencode.jsonc":     "settings",
	".nerdr.toml":        "nerdr's setup",
}

// setupFolders are the folders agents keep a repository's setup in.
var setupFolders = map[string]bool{
	".claude": true, ".claude-plugin": true, ".codex": true, ".agents": true, ".agent": true,
	".gemini": true, ".cursor": true, ".copilot": true, ".opencode": true, ".grok": true,
}

// setupParts are what the files and folders right inside a setup folder
// are for, by name in lower case. Those not here are "settings".
var setupParts = map[string]string{
	"hooks": "hooks", "hooks.json": "hooks",
	"settings.json": "settings, permissions and hooks", "settings.local.json": "settings, permissions and hooks",
	"mcp.json": "MCP servers", "mcp-config.json": "MCP servers",
	"skills": "skills", "skill": "skills",
	"commands": "commands", "command": "commands", "prompts": "commands", "workflows": "commands",
	"agents": "subagents", "agent": "subagents",
	"plugins": "plugins", "plugin": "plugins", "extensions": "plugins",
	"rules": "instructions", "instructions": "instructions",
}

// githubParts are what copilot reads in .github, which holds much else.
var githubParts = map[string]string{
	"copilot-instructions.md": "instructions",
	"instructions":            "instructions",
	"mcp.json":                "MCP servers",
	"copilot":                 "settings, permissions and hooks", // its settings.json
	"lsp.json":                "settings",
	"plugin":                  "plugins",
	"extensions":              "plugins",
	"allowed_models.txt":      "settings",
	"hooks":                   "hooks",
	"skills":                  "skills",
	"agents":                  "subagents",
	"prompts":                 "commands",
}

// SetupPart is what the file at rel, its path in the repository with
// slashes, sets up for the agents that work there: "hooks", say, or
// "instructions"; "" for a file that sets up nothing. It goes by the name
// alone, not by what is in the file, and is no word on whether that is
// safe. A script a hook runs from another folder is not known.
//
// Case is passed over, as the disks of macOS do. Packages in node_modules
// come with files of these names, which no agent at work in the
// repository starts with.
func SetupPart(rel string) string {
	parts := strings.Split(strings.ToLower(path.Clean(rel)), "/")
	last := len(parts) - 1
	for i, p := range parts[:last] {
		switch {
		case p == "node_modules":
			return ""
		case p == ".claude-plugin":
			return "plugins"
		case p == ".github":
			if what := githubParts[parts[i+1]]; what != "" {
				return what
			}
		case setupFolders[p]:
			if what := setupParts[parts[i+1]]; what != "" {
				return what
			}
			if what := setupFiles[parts[last]]; what != "" {
				return what
			}
			return "settings"
		}
	}
	return setupFiles[parts[last]]
}
