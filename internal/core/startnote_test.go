package core

import (
	"testing"

	"github.com/nerdr-dev/nerdr/internal/agents"
)

// The note an agent starts with, such as that cursor-agent is Grok Build
// now, is told once a run of the core, however many tabs start with it.
func TestStartNoteToldOnce(t *testing.T) {
	m := &Core{}
	var told []string
	m.Observe = func(ev Event) {
		if s, ok := ev.(ToastMsg); ok {
			told = append(told, string(s))
		}
	}
	m.tellNote(&Tab{Name: "a"}, "")
	m.tellNote(&Tab{Name: "a"}, agents.CursorGrokNote)
	m.tellNote(&Tab{Name: "b"}, agents.CursorGrokNote)
	if len(told) != 1 || told[0] != "a: "+agents.CursorGrokNote {
		t.Fatalf("told %q", told)
	}
}
