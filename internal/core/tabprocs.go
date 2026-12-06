package core

import (
	"strings"

	"github.com/nerdr-dev/nerdr/internal/clean"

	"github.com/nerdr-dev/nerdr/internal/tabprocs"
)

// procKeys are the marks of the NERDR_TAB values t's programs have run
// with (see tabprocs.Mark): its agents', reviewers' and terminals', now
// and before.
func procKeys(t *Tab) map[string]bool {
	keys := map[string]bool{}
	for _, k := range t.Keys {
		keys[k] = true
	}
	for _, a := range t.AgentsIn() {
		if a.HookID != "" {
			keys[tabprocs.Mark(a.HookID)] = true
		}
	}
	return keys
}

// runningIn is what runs in t's panes that closing it stops: each agent
// at work, and each terminal running a command.
func (m *Core) runningIn(t *Tab) []string {
	var out []string
	for _, p := range t.Panes() {
		switch {
		case p.Kind == PaneShell:
			if p.Shell != nil && running(p) && p.Shell.Busy() {
				out = append(out, TerminalName(p)+" is running a command")
			}
		case p.A != nil && p.A.Light.AtWork():
			out = append(out, m.AgentLabel(t, p.A)+" is working")
		}
	}
	return out
}

// backgroundOf is what of ps runs in no pane, as the close dialog shows
// it: a command line, cut short.
func backgroundOf(ps []tabprocs.Proc) []string {
	var out []string
	for _, p := range ps {
		if !p.Detached || p.Args == "" {
			continue
		}
		// The program's to say: no control character of it reaches the
		// screen, to change what the dialog shows.
		a := clean.Line(p.Args)
		if f := strings.Fields(a); len(f) > 0 {
			// The program by its name, not the path to it.
			f[0] = f[0][strings.LastIndexByte(f[0], '/')+1:]
			a = strings.Join(f, " ")
		}
		if r := []rune(a); len(r) > 60 {
			a = string(r[:59]) + "…"
		}
		out = append(out, a)
	}
	return out
}
