package agents

import (
	"path/filepath"
	"strings"
	"testing"
)

// Each agent's way of using a skill is counted, and nerdr's own skills
// read in a repository, to work on them, are not.
func TestSkillOfTool(t *testing.T) {
	for line, want := range map[string]string{
		`Skill: {"skill":"nerdr-request-review"}`:                                                      "nerdr-request-review",
		`Skill: {"skill":"anthropic-skills:docx","args":"x"}`:                                          "anthropic-skills:docx",
		`activate_skill: {"name":"nerdr-send"}`:                                                        "nerdr-send",
		`skill: {"name":"nerdr-explain"}`:                                                              "nerdr-explain",
		`shell: {"command":["bash","-lc","cat /home/u/.agents/skills/nerdr-request-review/SKILL.md"]}`: "nerdr-request-review",
		`view: {"path":"/Users/u/.copilot/skills/nerdr-spinoff/SKILL.md"}`:                             "nerdr-spinoff",
		`read: {"path":"/h/.config/opencode/skills/nerdr-send/SKILL.md"}`:                              "nerdr-send",
		`Read: {"file_path":"/w/nerdr/skills/nerdr-request-review/SKILL.md"}`:                          "",
		`Bash: {"command":"go test ./..."}`:                                                            "",
	} {
		if got := skillOfTool(line); got != want {
			t.Errorf("%s: %q, want %q", line, got, want)
		}
	}
}

// A claude log: the Skill tool, and a skill run as a slash command, but
// not claude's own commands.
func TestSkillUsesInClaudesLog(t *testing.T) {
	cfg, dir := t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	writeFile(t, filepath.Join(cfg, "skills", "nerdr-explain", "SKILL.md"), "---\nname: nerdr-explain\n---\n")
	log := `{"type":"user","cwd":"` + dir + `","message":{"role":"user","content":"<command-name>/model</command-name>"}}
{"type":"user","message":{"role":"user","content":"<command-name>/nerdr-explain</command-name>"}}
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"nerdr-request-review"}}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"nerdr-request-review"}}]}}
`
	writeFile(t, filepath.Join(claudeProject(dir), "s1.jsonl"), log)
	got, err := SkillUses(nil, Claude, "s1", dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["nerdr-request-review"] != 2 || got["nerdr-explain"] != 1 {
		t.Fatalf("counted %v", got)
	}
	if text, _ := Transcript(nil, Claude, "s1", dir); text == "" || strings.Contains(text, "## command") {
		t.Fatalf("a slash command is counted, not told: %q", text)
	}
}

// A log's stamp is of the conversation had in dir, as its turns are, not
// of one with the same id had in another folder.
func TestLogStampIsOfTheConversationInDir(t *testing.T) {
	cfg, dir, other := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	writeFile(t, filepath.Join(claudeProject(other), "s1.jsonl"), `{"type":"user","cwd":"`+other+`","message":{"content":"hi"}}`+"\n")
	if s := LogStamp(Claude, "s1", dir); s != "" {
		t.Errorf("stamped another folder's log: %q", s)
	}
	own := filepath.Join(claudeProject(dir), "s1.jsonl")
	writeFile(t, own, `{"type":"user","cwd":"`+dir+`","message":{"content":"hi"}}`+"\n")
	if s := LogStamp(Claude, "s1", dir); !strings.Contains(s, own) {
		t.Errorf("stamp %q, not of %s", s, own)
	}
}

// The skills a claude conversation has are its last full list and those
// that came after; the list is read again when the log changes.
func TestListedSkills(t *testing.T) {
	cfg, dir := t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	list := func(initial, names string) string {
		return `{"type":"attachment","cwd":"` + dir + `","attachment":{"type":"skill_listing","isInitial":` + initial + `,"names":[` + names + `]}}` + "\n"
	}
	log := filepath.Join(claudeProject(dir), "s1.jsonl")
	if got := ListedSkills(Claude, "s1", dir); got != nil {
		t.Fatalf("with no log: %v", got)
	}
	first := list("true", `"run","gone"`) + list("false", `"p:new"`)
	writeFile(t, log, first)
	if got := strings.Join(ListedSkills(Claude, "s1", dir), " "); got != "gone p:new run" {
		t.Fatalf("listed %q", got)
	}
	writeFile(t, log, first+list("true", `"run"`))
	if got := strings.Join(ListedSkills(Claude, "s1", dir), " "); got != "run" {
		t.Fatalf("after a new list: %q", got)
	}
}
