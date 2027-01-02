package agents

import (
	"cmp"
	"encoding/json"
	"strings"
)

// The model a conversation runs on now, from its log: the user can change
// it in the agent, and copilot's auto picks one by itself, so the one the
// agent was started with does not say. Codex logs the model of every turn,
// copilot every change and the model of every answer. Claude tells its
// status line instead (usage.Report.Model).

// SessionModel is the model agent k's conversation sessionID last said it
// runs on, by the name the agent shows where the log has it, or "" when
// nerdr cannot tell. Like SessionTokens it reads only what was added.
func SessionModel(k Kind, sessionID string) string {
	var path string
	var line func(*tokenFile, []byte)
	switch {
	case sessionID == "":
		return ""
	case k == Codex:
		path, line = CodexLog(sessionID), codexTokenLine
	case k == Copilot:
		path, line = conversationLog(Copilot, sessionID, ""), copilotModelLine
	}
	if path == "" {
		return ""
	}
	if _, err := fileTokens(path, line); err != nil {
		return ""
	}
	tokenMu.Lock()
	defer tokenMu.Unlock()
	tf := tokenFiles[path]
	if tf == nil {
		return ""
	}
	return cmp.Or(tf.names[tf.model], tf.model)
}

// codexModelLine notes the model of a codex turn.
func codexModelLine(tf *tokenFile, b []byte) {
	if !strings.Contains(string(b), `"turn_context"`) {
		return
	}
	var e struct {
		Type    string `json:"type"`
		Payload struct {
			Model string `json:"model"`
		} `json:"payload"`
	}
	if json.Unmarshal(b, &e) == nil && e.Type == "turn_context" && e.Payload.Model != "" {
		tf.model = e.Payload.Model
	}
}

// copilotModelLine notes the model an event of copilot's log names, but
// for a subagent's, which can run on another, and the name copilot shows
// for a model.
func copilotModelLine(tf *tokenFile, b []byte) {
	if !strings.Contains(string(b), `odel"`) {
		return
	}
	var e struct {
		Type    string `json:"type"`
		AgentID string `json:"agentId"`
		Data    struct {
			Selected string `json:"selectedModel"`
			New      string `json:"newModel"`
			Chosen   string `json:"chosenModel"`
			Model    string `json:"model"`
			Usage    struct {
				Model string `json:"model"`
				Name  string `json:"modelDisplayName"`
			} `json:"usage"`
		} `json:"data"`
	}
	if json.Unmarshal(b, &e) != nil {
		return
	}
	model := ""
	switch e.Type {
	case "session.start", "session.resume":
		model = e.Data.Selected
	case "session.model_change":
		model = e.Data.New
	case "session.auto_mode_resolved":
		model = e.Data.Chosen
	case "assistant.message":
		model = e.Data.Model
	case "session.usage_record":
		if u := e.Data.Usage; u.Model != "" && u.Name != "" {
			if tf.names == nil {
				tf.names = map[string]string{}
			}
			tf.names[u.Model] = u.Name
		}
	}
	if model != "" && e.AgentID == "" {
		tf.model = model
	}
}
