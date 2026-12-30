// Package brief makes a prompt from answers to a set of questions: what
// the goal is, whether to make a plan first, how to verify the work. It is
// for what a user would else forget to say, or write out each time.
//
// A question not answered adds nothing, so the prompt says only what the
// user chose; the goal alone is sent as it is written. What a choice adds
// is a sentence about something the agent can do and the user can see
// done, not how it should feel about the work: "be careful" changes
// little, "check boundary and failure cases" does.
package brief

import "strings"

// ID names a question.
type ID int

// The questions, in the order they are asked.
const (
	Goal ID = iota
	Approach
	Care
	Done
	Limits
	Verify
	Reviews
	Context
	Unsure
	Finish
	Count // how many there are
)

// Choice is one answer to pick, and the sentence it puts in the prompt.
type Choice struct{ Label, Says string }

// Question is one question: with Choices one to pick from, else one
// answered in the user's own words.
type Question struct {
	Label string
	// Ask is the question in full.
	Ask string
	// Hint is an example of an answer in words, and Help what one is good
	// for; a question with Choices has neither.
	Hint, Help string
	Choices    []Choice
	// heading is what an answer in words goes under in the prompt.
	heading string
	// changes is set for a question about changes to be made, left out
	// when the agent is to make none.
	changes bool
}

// The choices of Approach, which decide what else is asked.
const (
	ApproachDo = iota + 1
	ApproachPlanAsk
	ApproachPlan
	ApproachLook
)

// Questions are the questions, by ID.
var Questions = [Count]Question{
	Goal: {Label: "Goal", Ask: "What do you want done?", Hint: "what should change, and for whom",
		Help: "Enough by itself: with nothing else answered, it is sent just as you write it.", heading: "Goal"},
	Approach: {Label: "Approach", Ask: "Should the agent go ahead, or stop for you first?", Choices: []Choice{
		{"do it", "Go ahead and make the change; I do not need to see a plan first."},
		{"plan, ask me", "Look into it without changing any files, then show me your plan, with any questions you have, and stop. Start on the change only when I have approved the plan."},
		{"plan only", "Give me a plan, with its risks and how to verify it, and stop there. Do not change any files."},
		{"look into it", "Find out what is going on and tell me what you found, with the evidence, and what you recommend. Do not change any files."},
	}},
	Care: {Label: "Care", Ask: "How thorough should the agent be?", changes: true, Choices: []Choice{
		{"quick", "Make the smallest complete change that does this, and leave the code around it as it is."},
		{"thorough", "Be thorough: follow the code that uses what you change, check boundary and failure cases, and add tests for the behaviour you change."},
		{"critical", "A mistake here is costly. Follow all the code that uses what you change, check boundary and failure cases, add tests for them and for what must keep working, and tell me the risks that are left."},
	}},
	Done: {Label: "Done when", Ask: "How will you see that it works?", Hint: "what you will see when it works, such as \"esc closes it and keeps the text\"",
		Help: "Gives the agent something to hold its work up against before it says it is done.", heading: "Done when"},
	Verify: {Label: "Verify by", Ask: "How should the agent check its work?", Hint: "commands to run or steps to try, such as \"make test\"",
		Help: "The agent is also asked to tell you what it checked, and what it could not.", heading: "Verify it by", changes: true},
	Reviews: {Label: "Reviews", Ask: "How many rounds of code review by a second agent?", changes: true, Choices: []Choice{
		{"none", "Do not request a code review of this."},
		{"by itself", "When you are done, read your whole diff once more as a reviewer would, and fix what you find. Do not request a code review by another agent."},
		{"1", "When the work is done and verified, request one code review with the nerdr-request-review skill, and fix what it finds."},
		{"2", "When the work is done and verified, request a code review with the nerdr-request-review skill, fix what it finds, and request a second round, two in all."},
		{"until approved", "When the work is done and verified, request a code review with the nerdr-request-review skill, fix what it finds, and request another round until the reviewer approves or nerdr says there have been enough."},
		{"2 agents", "When the work is done and verified, request one code review by two different agents at once with the nerdr-request-review skill, and fix what they find."},
	}},
	Limits: {Label: "Leave alone", Ask: "What should the agent stay away from?", Hint: "what must not change, or is not part of this",
		Help: "Files or behaviour to keep as they are, and work you do not want done now.", heading: "Must not change, or is not part of this"},
	Context: {Label: "Start from", Ask: "What do you know already?", Hint: "files, links, how to reproduce it, what was tried",
		Help: "Saves the agent from finding out again what you can tell it.", heading: "Start from"},
	Unsure: {Label: "If unsure", Ask: "What if something is unclear on the way?", Choices: []Choice{
		{"ask me", "If something is unclear in a way that would change the result, stop and ask me."},
		{"decide", "If something is unclear, choose what is most sensible instead of asking, and list what you assumed at the end."},
	}},
	Finish: {Label: "At the end", Ask: "What should happen with the finished work?", changes: true, Choices: []Choice{
		{"leave it", "Leave your changes uncommitted, and do not push."},
		{"commit", "When the work, and any review of it, is finished, commit your changes. Do not push."},
		{"open a PR", "When the work, and any review of it, is finished, commit your changes, push the branch and open a pull request. Do not merge it."},
	}},
}

// Answers are the answers given: Text to the questions in words, Pick to
// the others, counted from 1, 0 being none.
type Answers struct {
	Text [Count]string
	Pick [Count]int
}

// Empty is whether nothing is answered.
func (a Answers) Empty() bool {
	for id := range Count {
		if a.Answered(id) {
			return false
		}
	}
	return true
}

// Answered is whether question id has an answer.
func (a Answers) Answered(id ID) bool {
	return a.Pick[id] > 0 || strings.TrimSpace(a.Text[id]) != ""
}

// Unused is whether question id's answer is left out because of
// another's: no files are to be changed, and it is about changes.
func (a Answers) Unused(id ID) bool {
	p := a.Pick[Approach]
	return Questions[id].changes && (p == ApproachPlan || p == ApproachLook)
}

// Says is the sentence question id's choice adds, "" with none picked.
func (a Answers) Says(id ID) string {
	q := Questions[id]
	if n := a.Pick[id]; n > 0 && n <= len(q.Choices) {
		return q.Choices[n-1].Says
	}
	return ""
}

// Prompt is the prompt the answers make. The approach comes first: it
// must be read before a goal that sounds like an order to start. With a
// plan to approve, what is about the change itself is said to come after.
func (a Answers) Prompt() string {
	if a.goalAlone() {
		return strings.TrimSpace(a.Text[Goal])
	}
	var parts, how, change []string
	if s := a.Says(Approach); s != "" {
		parts = append(parts, s)
	}
	for id := range Count {
		q := Questions[id]
		if id == Approach || !a.Answered(id) || a.Unused(id) {
			continue
		}
		if s := a.Says(id); s != "" {
			if q.changes {
				change = append(change, "- "+s)
			} else {
				how = append(how, "- "+s)
			}
			continue
		}
		parts = append(parts, q.heading+":\n"+strings.TrimSpace(a.Text[id]))
	}
	if a.Answered(Verify) && !a.Unused(Verify) {
		change = append([]string{"- Tell me what you checked, how it went, and what you could not verify."}, change...)
	}
	if a.Pick[Approach] == ApproachPlanAsk && len(change) > 0 {
		if len(how) > 0 {
			parts = append(parts, "How to work:\n"+strings.Join(how, "\n"))
		}
		parts = append(parts, "Once I have approved the plan:\n"+strings.Join(change, "\n"))
	} else if how = append(how, change...); len(how) > 0 {
		parts = append(parts, "How to work:\n"+strings.Join(how, "\n"))
	}
	return strings.Join(parts, "\n\n")
}

// goalAlone is whether the goal is all there is to say.
func (a Answers) goalAlone() bool {
	for id := range Count {
		if id != Goal && a.Answered(id) && !a.Unused(id) {
			return false
		}
	}
	return true
}
