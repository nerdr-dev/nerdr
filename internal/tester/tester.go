// Package tester writes what nerdr tells a tab's tester — an agent beside
// the tab's own that takes over its testing: it checks how well the work
// is covered, writes the tests that are missing and runs them — and what
// it tells the other agents of the tab as the tester starts and stops.
//
// The tester has none of the other agents' conversation, on purpose, as a
// reviewer has none: it is given the tab's task and the change, and tests
// what the code is meant to do, not only what it does.
package tester

import (
	"fmt"
	"strconv"
	"strings"
)

// MaxFiles is the most changed files a message to the tester names: past
// it, how many more there are.
const MaxFiles = 40

// Task is the tester's first message. me is its kind and number ("3:codex"),
// coders the other agents of the tab ("1:claude, 2:codex"), goal the tab's
// task, if known, base the branch the work left, if known, and focus what
// the one who started it wants looked at most, if anything.
func Task(me, coders, goal, base, focus string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "nerdr: you (%s) are this nerdr tab's tester. The other agents in the tab (%s) write the code; you take over all of its testing: "+
		"you check how well the work is covered by tests, write the tests that are missing, and run them. "+
		"They have been told to leave the tests to you. You have none of their conversation, on purpose: "+
		"test what the code is meant to do — from the task and the change — not only what it happens to do.", me, coders)
	if goal = strings.TrimSpace(goal); goal != "" {
		fmt.Fprintf(&b, "\n\nThe tab's task, as the user gave it:\n%s", goal)
	}
	b.WriteString("\n\nStart now. Look at the change: ")
	if base != "" {
		fmt.Fprintf(&b, "the branch's commits since it left %s (git log %s..HEAD, git diff $(git merge-base %s HEAD)), ", base, base, base)
	}
	b.WriteString("and what is not committed (git status, git diff HEAD, new files). Find the project's tests and how it runs them (a Makefile, package.json, the CI config). " +
		"Measure the coverage of what changed where the project's tools can (go test -cover, the test runner's coverage option), " +
		"and write tests for what the change does that no test checks: its behaviour, its edge cases and its errors. Then run them.")
	if focus = strings.TrimSpace(focus); focus != "" {
		fmt.Fprintf(&b, "\n\nYou were asked to look most at:\n%s\nTest the rest of the change too.", focus)
	}
	b.WriteString(rules)
	return b.String()
}

const rules = `

You share the worktree with the other agents:
- Change only tests and test data. Never change the code under test: when a test shows a bug, tell the agent that wrote the code.
- Run tests while the others are not editing: "${NERDR_BIN:-nerdr}" agents shows whether they are working.
- Do not commit or push: the others commit.
- When a test fails because the code is wrong, send the agent that changed the code the test, what it expected and what it got, with the nerdr-send skill ("${NERDR_BIN:-nerdr}" send N "…"), and ask it to fix the code, not the test. When the test was wrong, fix the test.
- Keep what you send short: what you tested, the coverage of what changed, and what fails, not the whole output of the tests.
- The others may ask you for tests of some behaviour: do those first.
- Write in the language the user works in.

When you have done a round, say in a few lines where the tests stand, and end your turn. Nobody must take a result that is missing for tests that pass, so go by what the runs said, not by what you expect, and give:
- Run: each command, whether it passed or failed by its exit code, and how many tests ran, failed and were skipped, where the runner says so. A run that found no tests, or was cut short, has not passed. Say when results came from a cache.
- Coverage: the figures for what changed, or that they could not be measured.
- Not tested: what of the change no test ran for, and why: skipped, a tool or service missing, blocked by the sandbox, not written yet. Say "nothing" when that is so.

nerdr sends you a message with the changed files each time the others end a turn that changed the worktree: decide then whether the tests need updating or running again, and do it.`

// Changed is the message for the tester when the others have ended a
// turn that changed the worktree since it last looked: files are the
// changed files, by their path in it.
func Changed(files []string) string {
	var b strings.Builder
	b.WriteString("nerdr: the other agents in the tab have ended a turn that changed the worktree since you last looked. Changed files")
	if len(files) == 0 {
		b.WriteString(": nerdr could not list them; see git status and git diff.")
	} else {
		b.WriteString(" (yours among them, if you changed any since):\n")
		for i, f := range files {
			if i == MaxFiles {
				fmt.Fprintf(&b, "… and %d more\n", len(files)-MaxFiles)
				break
			}
			b.WriteString("- " + f + "\n")
		}
	}
	b.WriteString("\nDecide whether the tests need updating or running again for this, and do it, as before. " +
		"When nothing needs doing, say so in a line and end your turn.")
	return b.String()
}

// CoderStart is the message for each other agent of the tab when tester,
// its number num, starts: it leaves the tests to it.
func CoderStart(num int, kind string) string {
	return fmt.Sprintf("nerdr: agent %d (%s) is now this tab's tester. %s Go on with your work otherwise: there is nothing to answer.",
		num, kind, coderRules(num))
}

// Started is nerdr's answer to the agent that started the tester, with,
// its number num and how it runs ("codex, model gpt-6.2-astra").
func Started(num int, with string) string {
	return fmt.Sprintf("Started agent %d (%s) beside you as the tab's tester. %s It reports to you with nerdr send. "+
		"nerdr tester --stop stops it, when the user asks.", num, with, coderRules(num))
}

// coderRules is what the other agents of the tab do while tester num runs.
func coderRules(num int) string {
	return fmt.Sprintf("It checks the test coverage of the work, writes the tests and runs them; "+
		"nerdr tells it when you end a turn that changed files. Until nerdr tells you it has stopped, do not write, change or run tests yourself, "+
		"and leave the test files to it; building the code is fine. "+
		"When you want tests for some behaviour, ask it with the nerdr-send skill: nerdr send %d \"…\". "+
		"When it sends you failing tests, fix the code, not the tests; if you think a test is wrong, tell it why.", num)
}

// CoderStop is the message for each other agent of the tab when the
// tester, its number num, has stopped, how ("was closed").
func CoderStop(num int, kind, how string) string {
	return fmt.Sprintf("nerdr: agent %d (%s), this tab's tester, %s: write and run tests yourself again, as you normally would. "+
		"There is nothing to answer.", num, kind, how)
}

// NoteOf reads text as one of the notes CoderStart and CoderStop write:
// the tester's number and kind, and whether it says it started.
func NoteOf(text string) (num int, kind string, start, ok bool) {
	rest, found := strings.CutPrefix(text, "nerdr: agent ")
	if !found {
		return 0, "", false, false
	}
	n, rest, found := strings.Cut(rest, " (")
	if !found {
		return 0, "", false, false
	}
	kind, rest, found = strings.Cut(rest, ")")
	if !found {
		return 0, "", false, false
	}
	switch {
	case strings.HasPrefix(rest, " is now this tab's tester."):
		start = true
	case strings.HasPrefix(rest, ", this tab's tester, "):
	default:
		return 0, "", false, false
	}
	num, err := strconv.Atoi(n)
	if err != nil {
		return 0, "", false, false
	}
	return num, kind, start, true
}
