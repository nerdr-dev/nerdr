package core

import (
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/tester"
)

// TestAWordOfAnswerIsAPrompt: a line too short to keep, typed to an agent
// whose lines are followed, is a prompt all the same; an answer in a
// slash command's menu is not.
func TestAWordOfAnswerIsAPrompt(t *testing.T) {
	l := &TypedLine{}
	l.Feed([]byte("ja\r"))
	if !l.TakeShort() || l.TakeShort() {
		t.Fatal("a short answer should be taken once")
	}
	l.Feed([]byte("/model\r"))
	l.Feed([]byte("2\r"))
	if l.TakeShort() {
		t.Fatal("an answer in a command's menu is no prompt")
	}
	l.Feed([]byte("\x1b\rok"))
	if l.TakeShort() {
		t.Fatal("alt+enter sends nothing")
	}
}

// TestWhatCountsAsAnotherPrompt: a note of nerdr's with nothing to answer
// keeps the count of rounds, as findings do, pasted or not; more work,
// or a word of answer, counts afresh, and marks the review going on.
func TestWhatCountsAsAnotherPrompt(t *testing.T) {
	tb := &Tab{}
	for _, msg := range []string{
		tester.CoderStart(2, "codex"),
		"<pasted_content id=\"x1\">\n" + tester.CoderStop(2, "codex", "was closed") + "\n</pasted_content>",
		"nerdr: codex reviewed your change (round 1 of 2) and asks for changes.\n\n1. fix it",
	} {
		tb.AskedRounds = 1
		tb.NotePrompt(msg)
		if tb.AskedRounds != 1 {
			t.Fatalf("%q counted afresh", msg)
		}
	}
	tb.Review = &ReviewRun{Asked: true, Round: 1}
	tb.NotePrompt("")
	if tb.AskedRounds != 0 || !tb.Review.Other {
		t.Fatalf("a word of answer should count afresh: %d, other %v", tb.AskedRounds, tb.Review.Other)
	}
}

// TestALateLogOfAnEarlierPrompt: the log's word for a prompt from before
// the one nerdr typed in last, read late, takes no count away.
func TestALateLogOfAnEarlierPrompt(t *testing.T) {
	m := &Core{}
	tb := &Tab{}
	m.Tabs = []*Tab{tb}
	m.SetLast(tb, "nerdr: codex reviewed your change (round 1 of 2) and asks for changes.\n\n1. fix it")
	tb.AskedRounds = 1
	m.NoteLast(tb, "the task before", tb.LastAt.Add(-2*time.Second))
	if tb.AskedRounds != 1 {
		t.Fatal("an earlier prompt, logged late, counted afresh")
	}
	m.NoteLast(tb, "a new task", tb.LastAt.Add(time.Minute))
	if tb.AskedRounds != 0 {
		t.Fatal("a prompt after the findings should count afresh")
	}
}
