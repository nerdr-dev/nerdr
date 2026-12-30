package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/nerdr-dev/nerdr/internal/codereview"
	"github.com/nerdr-dev/nerdr/internal/hooks"
)

// testerUsage is written for the agent, as requestReviewUsage is.
const testerUsage = `usage: nerdr tester [--agent KIND [--model MODEL]] [FOCUS]    (or - to read FOCUS from stdin)
       nerdr tester --stop

Starts the tab's tester: another agent, in a pane beside yours, that takes
over the testing of the work in this tab. It checks the test coverage of
the change, writes the tests that are missing and runs them, and sends
you the tests that fail. nerdr tells it each time the tab's agents end a
turn that changed files, and tells you and the tab's other agents to leave
the tests to it until it stops. FOCUS, if given, is what it should test
most, in a sentence or two.

--agent is the kind of agent to test with (codex, claude, opencode, …),
and --model the model it runs, as the user named it ("astra 6.2"): nerdr
finds the agent's own name for it and says which it took. If nerdr
answers that the name could be several models, ask the user which; if it
answers that it takes only the agent's own names, find that name where it
says and run the command again. Without them, the tester the user set up
tests: another kind of agent than yours, where there is one. KIND can also
be an alias the user set up for an agent with its model and effort.

--stop stops the tab's tester and closes its pane: you and the others test
yourselves again. Only when the user asks.

A tab has one tester at most. Start it only when the user asks for one.
`

// testerArgs is what nerdr tester was given.
type testerArgs struct {
	kind, model, focus string
	stop               bool
}

// parseTesterArgs reads nerdr tester's arguments; the focus "-" is read
// from stdin by the caller.
func parseTesterArgs(args []string) (testerArgs, error) {
	var a testerArgs
	for len(args) > 0 {
		arg := args[0]
		flag, val, eq := strings.Cut(arg, "=")
		switch {
		case arg == "--stop":
			a.stop = true
			args = args[1:]
			continue
		case flag == "--agent" || flag == "--model":
			if !eq {
				if len(args) < 2 {
					return a, fmt.Errorf("%s takes a value", flag)
				}
				val, args = args[1], args[1:]
			}
			args = args[1:]
			if flag == "--agent" {
				if a.kind != "" {
					return a, errors.New("one tester at a time: give --agent once")
				}
				a.kind = val
			} else {
				if a.model != "" {
					return a, errors.New("give --model once")
				}
				a.model = val
			}
			continue
		case strings.HasPrefix(arg, "--"):
			return a, fmt.Errorf("unknown option %s", arg)
		}
		break
	}
	a.focus = strings.TrimSpace(strings.Join(args, " "))
	switch {
	case a.model != "" && a.kind == "":
		return a, errors.New("--model is the model of an agent: give --agent before it")
	case a.stop && (a.kind != "" || a.model != "" || a.focus != ""):
		return a, errors.New("--stop takes nothing else")
	case len(a.focus) > codereview.MaxFocus:
		return a, fmt.Errorf("the focus is %d bytes; keep it under %d — the tester reads the change itself", len(a.focus), codereview.MaxFocus)
	}
	return a, nil
}

// runTester is the "tester" subcommand: it asks the nerdr it runs in to
// start the tab's tester, or to stop it.
func runTester(args []string) int {
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprint(os.Stderr, testerUsage)
		return 2
	}
	a, err := parseTesterArgs(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerdr tester: %v\n\n%s", err, testerUsage)
		return 2
	}
	if a.focus == "-" {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			fmt.Fprintln(os.Stderr, "nerdr tester:", err)
			return 1
		}
		if a.focus = strings.TrimSpace(string(data)); len(a.focus) > codereview.MaxFocus {
			fmt.Fprintf(os.Stderr, "nerdr tester: the focus is %d bytes; keep it under %d\n", len(a.focus), codereview.MaxFocus)
			return 2
		}
	}
	tab, sock, ok := tabSocket("nerdr tester", "not running in a nerdr tab, so there is no tab to start a tester in")
	if !ok {
		return 1
	}
	answer, err := hooks.RequestWithin(sock, hooks.Tester, map[string]any{"pane_id": tab, "kind": a.kind, "model": a.model,
		"focus": a.focus, "stop": a.stop}, hooks.ReviewAnswerWait)
	if err = explain(sock, err); err != nil {
		fmt.Fprintln(os.Stderr, "nerdr tester:", err)
		return 1
	}
	fmt.Println(strings.TrimSpace(answer))
	return 0
}
