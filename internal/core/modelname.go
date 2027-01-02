package core

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/clean"
)

// maxModelName is the longest name of a model nerdr shows, in columns.
const maxModelName = 40

// LogModel is the model an agent's log last named, and the conversation it
// is the log of: it says nothing of the next one. Not saved: it is read
// again from the log, with the tokens (see tokens.go).
type LogModel struct {
	Agent           agents.Kind
	SessionID, Name string
}

// ModelName is the model t's agent runs on, for showing: the one it last
// said itself, else the one nerdr started it with, or "" when neither is
// known. It is on one line and without control characters, wherever it came
// from: a program the agent runs can report one too.
func (t *Tab) ModelName() string {
	return ansi.Truncate(strings.TrimSpace(clean.Line(t.modelSaid())), maxModelName, "…")
}

// modelSaid is ModelName as it was given.
func (t *Tab) modelSaid() string {
	if t.Agent == agents.Claude && t.Usage != nil && t.Usage.Model != "" {
		return t.Usage.Model
	}
	if l := t.LogModel; l.Name != "" && l.Agent == t.Agent && l.SessionID == t.SessionID {
		return l.Name
	}
	return t.Model
}

// modelSessions are the conversations the agents in the tabs' panes are in
// now, whose logs are read for their models.
func (m *Core) modelSessions() []tokenSession {
	var out []tokenSession
	for _, t := range m.Tabs {
		for _, p := range t.Panes() {
			if p.A != nil && p.A.SessionID != "" {
				out = append(out, tokenSession{Agent: p.A.Agent, SessionID: p.A.SessionID})
			}
		}
	}
	return out
}
