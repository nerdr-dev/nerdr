package brief

import (
	"strings"
	"testing"
)

// TestPromptSaysOnlyWhatIsAnswered: the goal alone is sent as written, and
// a question not answered leaves no trace.
func TestPromptSaysOnlyWhatIsAnswered(t *testing.T) {
	var a Answers
	if !a.Empty() || a.Prompt() != "" {
		t.Fatalf("nothing answered is no prompt: %q", a.Prompt())
	}
	a.Text[Goal] = "  fix the login\nredirect \n"
	a.Text[Limits] = "  \n"
	if got := a.Prompt(); got != "fix the login\nredirect" {
		t.Fatalf("the goal alone, as written: %q", got)
	}
	a.Text[Verify] = "make test"
	want := "Goal:\nfix the login\nredirect\n\nVerify it by:\nmake test\n\n" +
		"How to work:\n- Tell me what you checked, how it went, and what you could not verify."
	if got := a.Prompt(); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestPlanFirst: the approach is said before the goal, and what is about
// the change waits for the plan to be approved.
func TestPlanFirst(t *testing.T) {
	var a Answers
	a.Text[Goal] = "fix it"
	a.Pick[Approach] = ApproachPlanAsk
	a.Pick[Care], a.Pick[Unsure], a.Pick[Finish] = 1, 1, 2
	got := a.Prompt()
	last := -1
	for _, s := range []string{a.Says(Approach), "Goal:\nfix it", "How to work:", a.Says(Unsure), "Once I have approved the plan:", a.Says(Care), a.Says(Finish)} {
		i := strings.Index(got, s)
		if i <= last {
			t.Fatalf("%q is missing or out of order in:\n%s", s, got)
		}
		last = i
	}
}

// TestNoChangesAsked: when no files are to be changed, nothing is said of
// how to change, review or commit them.
func TestNoChangesAsked(t *testing.T) {
	for _, p := range []int{ApproachPlan, ApproachLook} {
		var a Answers
		a.Text[Goal], a.Text[Verify], a.Text[Done] = "why is it slow", "make test", "I know the cause"
		a.Pick[Approach], a.Pick[Care], a.Pick[Reviews], a.Pick[Finish] = p, 2, 3, 3
		got := a.Prompt()
		for _, id := range []ID{Care, Reviews, Finish} {
			if !a.Unused(id) || strings.Contains(got, a.Says(id)) {
				t.Fatalf("%s should be left out:\n%s", Questions[id].Label, got)
			}
		}
		if strings.Contains(got, "make test") || strings.Contains(got, "what you checked") || !strings.Contains(got, "I know the cause") {
			t.Fatalf("verifying is left out, what done is stays:\n%s", got)
		}
	}
}

// TestApproachChoices: the constants name the choices they are of.
func TestApproachChoices(t *testing.T) {
	cs := Questions[Approach].Choices
	for n, label := range map[int]string{ApproachDo: "do it", ApproachPlanAsk: "plan, ask me", ApproachPlan: "plan only", ApproachLook: "look into it"} {
		if cs[n-1].Label != label {
			t.Fatalf("choice %d is %q, not %q", n, cs[n-1].Label, label)
		}
	}
	if len(cs) != ApproachLook {
		t.Fatal("a choice with no constant")
	}
}
