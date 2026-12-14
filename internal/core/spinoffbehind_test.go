package core

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/detect"
	"github.com/nerdr-dev/nerdr/internal/hooks"
	"github.com/nerdr-dev/nerdr/internal/spinoff"
	"github.com/nerdr-dev/nerdr/internal/state"
	"github.com/nerdr-dev/nerdr/internal/workspace"
)

// Parts saved before they had ids are given one each as the session is
// restored: made at once, each keeps its own prompt and sandbox, whichever
// is made first, and another can be skipped meanwhile.
func TestSpinoffPartsWithNoIDs(t *testing.T) {
	m, tab, _ := spinoffCore(t)
	st := tab.Tab
	st.Spinoff = &spinoff.Pending{
		Next: []spinoff.Part{{Branch: "a", Summary: "A.", Prompt: "Do A."}, {Branch: "b", Summary: "B.", Prompt: "Do B.", Sandboxed: true},
			{Branch: "c", Summary: "C.", Prompt: "Do C."}},
		Making: []spinoff.Making{{Part: "", Name: "a"}},
	}
	m.Tabs = nil
	m.Restore(state.Session{Tabs: []state.Tab{st}}, time.Now())
	tab = m.Tabs[0]
	p := tab.Spinoff
	if p.Asking() != 3 || p.Next[0].ID == "" || p.Next[0].ID == p.Next[1].ID || p.Next[1].ID == p.Next[2].ID {
		t.Fatalf("restored %+v", p)
	}
	a, b := p.Next[0], p.Next[1]
	p.Make("a")
	p.Make("b")
	SpinoffNext{T: m.Ref(tab), Outcome: spinoff.Outcome{Part: p.Next[0], Skipped: true}}.Do(m)
	if len(p.Next) != 2 || p.Asks() {
		t.Fatalf("the third is not skipped: %+v", p)
	}
	if pt, ok := p.Made(b.ID); !ok || pt.Prompt != "Do B." || !pt.Sandboxed {
		t.Fatalf("b made as %+v", pt)
	}
	if pt, ok := p.Made(a.ID); !ok || pt.Prompt != "Do A." || pt.Sandboxed {
		t.Fatalf("a made as %+v", pt)
	}
}

// reportCore is a core whose tab "t1", through its parts, has the report
// on two tabs made to give: "na" for p1, which waits for its prompt, and
// "nb" for p2, whose agent is starting.
func reportCore(t *testing.T) (m *Core, tab, na, nb *Tab) {
	t.Helper()
	m, tab, _ = spinoffCore(t)
	m.Root = t.TempDir()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	made := func(id, part, branch string) (*Tab, spinoff.Outcome) {
		x := &Tab{}
		x.ID, x.Name, x.Light = id, branch, StStarting
		m.Tabs = append(m.Tabs, x)
		return x, spinoff.Outcome{Part: spinoff.Part{ID: part, Branch: branch, From: "t1"}, Branch: branch, Tab: id}
	}
	var oa, ob spinoff.Outcome
	na, oa = made("na", "p1", "fix-a")
	nb, ob = made("nb", "p2", "fix-b")
	na.SpinoffAwaits = &spinoff.Awaited{Part: oa.Part, Outcome: oa}
	tab.Spinoff, tab.SpinoffReport = nil, []spinoff.Outcome{oa, ob}
	tab.Light = StExited // its turn is over, without p1's prompt
	return m, tab, na, nb
}

func promptFor(t *testing.T, m *Core, part string) {
	t.Helper()
	reply := make(chan hooks.Answer, 1)
	m.OnSpinoffPrompt(hooks.Report{Method: hooks.SpinoffPrompt, Pane: m.Tabs[0].HookKey(), Part: part, Text: "Do it.", Reply: reply})
	if a := <-reply; a.Err != "" {
		t.Fatal(a.Err)
	}
}

// A prompt that came late is not said to be begun on for what the agent
// did before it: not while it waits in the queue, nor typed in, until it
// is taken up.
func TestSpinoffLatePromptBegunOnlyWhenTakenUp(t *testing.T) {
	m, tab, na, nb := reportCore(t)
	nb.Begun, na.Begun = true, true // on something the user asked it
	promptFor(t, m, "p1")
	now := time.Now()
	m.ReportWhenBegun(tab, now.Add(time.Second))
	if len(tab.Messages) != 0 || m.SpinoffStart("na") != "" {
		t.Fatalf("told with the prompt in the queue: %+v", tab.Messages)
	}
	// Edited by the user, it is the part's prompt still.
	EditMessage{M: MsgRef{A: m.Ref(na), Msg: na.Messages[0]}, To: []TabRef{m.Ref(na)}, Text: "Do it well.", Auto: true}.Do(m)
	if len(na.Messages) != 1 || na.Messages[0].Text != "Do it well." || na.Messages[0].Part != "p1" {
		t.Fatalf("edited: %+v", na.Messages)
	}
	// Typed in, as DeliverQueue does.
	a := silent(t)
	a.Begun = true
	a.TypeMessage("Do it.", now)
	if a.Begun {
		t.Fatal("begun on it as it was typed in")
	}
	na.DropMessage(0)
	na.Begun = true
	m.ReportWhenBegun(tab, now.Add(2*time.Second))
	if len(tab.Messages) != 1 || strings.Count(tab.Messages[0].Text, "has started on it") != 2 {
		t.Fatalf("told: %+v", tab.Messages)
	}
}

// A part whose prompt had not come as another's agent was waited for is
// told as it is when the report goes: the prompt come, or the tab closed.
func TestSpinoffReportIsAsItIsWhenTold(t *testing.T) {
	for _, closed := range []bool{false, true} {
		m, tab, na, nb := reportCore(t)
		now := time.Now()
		m.ReportWhenBegun(tab, now)
		m.ReportWhenBegun(tab, now.Add(time.Minute))
		if len(tab.Messages) != 0 {
			t.Fatalf("told before fix-b began: %+v", tab.Messages)
		}
		want := "has started on it"
		if closed {
			m.Tabs = []*Tab{tab, nb}
			want = "has closed that tab"
		} else {
			promptFor(t, m, "p1")
			na.Messages, na.Begun = nil, true
		}
		nb.Begun = true
		m.ReportWhenBegun(tab, now.Add(time.Minute+time.Second))
		if len(tab.Messages) != 1 || strings.Contains(tab.Messages[0].Text, "still waiting for its prompt") || !strings.Contains(tab.Messages[0].Text, want) {
			t.Fatalf("closed %v: %+v", closed, tab.Messages)
		}
	}
}

// An agent is told of its own parts though another of the tab, whose
// prompt is still to come, works on and on.
func TestSpinoffReportsEachSenderByItself(t *testing.T) {
	m, tab, na, nb := reportCore(t)
	other := &Tab{PartOf: tab}
	other.ID, other.Light = "t1b", StWorking
	tab.PaneList = append(tab.Panes(), &PaneTab{Kind: PaneAgent, A: other})
	tab.SpinoffReport[0].Part.From, na.SpinoffAwaits.Part.From = "t1b", "t1b"
	nb.SpinoffAwaits = &spinoff.Awaited{Part: tab.SpinoffReport[1].Part}
	now := time.Now()
	m.ReportWhenBegun(tab, now)
	m.ReportWhenBegun(tab, now.Add(time.Hour))
	if len(tab.Messages) != 1 || !strings.Contains(tab.Messages[0].Text, "--prompt p2") || strings.Contains(tab.Messages[0].Text, "fix-a") {
		t.Fatalf("the one through is told %+v", tab.Messages)
	}
	if len(other.Messages) != 0 || len(tab.SpinoffReport) != 1 {
		t.Fatalf("the one at work is told %+v", other.Messages)
	}
	other.Light = StExited
	m.ReportWhenBegun(tab, now.Add(time.Hour))
	if len(other.Messages) != 1 || !strings.Contains(other.Messages[0].Text, "--prompt p1") || tab.SpinoffReport != nil {
		t.Fatalf("told once through: %+v", other.Messages)
	}
}

// A client and a core of before SpinoffCreate.Behind: the client's Wait is
// taken as it, and this client does not send Wait, for which such a core
// would wait unseen.
func TestSpinoffBehindAcrossVersions(t *testing.T) {
	b, err := EncodeRequest(SpinoffCreate{Behind: true})
	if err != nil || strings.Contains(string(b), `"Wait"`) {
		t.Fatalf("%s, %v", b, err)
	}
	m, tab, repo := spinoffCore(t)
	tab.Spinoff.Next = tab.Spinoff.Next[1:] // with no prompt yet
	req, _ := json.Marshal(map[string]any{"T": m.Ref(tab), "Part": tab.Spinoff.Next[0], "Kind": "claude", "Name": "fix-b",
		"Repos": []workspace.Repo{{Name: "api", Path: repo}}, "Wait": true, "WaitID": ""})
	r, err := DecodeRequest([]byte(`{"op":"SpinoffCreate","req":` + string(req) + `}`))
	if err != nil {
		t.Fatal(err)
	}
	if cmd := r.Do(m); cmd == nil || !tab.Spinoff.IsMaking("p2") {
		t.Fatalf("not made: %+v, failed %+v", tab.Spinoff, tab.SpinoffFailed)
	}
}

// The tabs being made have their places under max_tabs, for the API and
// new tabs as for the dialog, and it is looked at again once the setup has
// been asked about.
func TestSpinoffMakingCountsToTheTabLimit(t *testing.T) {
	m, tab, repo := spinoffCore(t)
	two := 2
	m.Cfg.MaxTabs = &two
	tab.Spinoff.Next[1].Prompt = "Do B."
	create := func(part spinoff.Part) Cmd {
		return SpinoffCreate{T: m.Ref(tab), Part: part, Kind: agents.Claude, Name: part.Branch, Behind: true,
			Repos: []workspace.Repo{{Name: "api", Path: repo}}}.Do(m)
	}
	create(tab.Spinoff.Next[0])
	if !m.TabLimitReached() {
		t.Fatal("the last place is taken by the one being made")
	}
	if _, err := m.APISpinoffCreate(APISpinoffMake{Tab: "t1", Part: "p2"}, nil); err == nil || !strings.Contains(err.Error(), "max_tabs") {
		t.Fatalf("the API: %v", err)
	}
	create(tab.Spinoff.Next[0])
	if len(tab.Spinoff.Making) != 1 || !tab.SpinoffFailed.For("p2") {
		t.Fatalf("the dialog: %+v", tab.Spinoff)
	}

	m, tab, repo = spinoffCore(t)
	m.Cfg.MaxTabs = &two
	spinoffAsked(t, repo)
	create(tab.Spinoff.Next[0])
	if len(m.Asking) != 1 {
		t.Fatal("the setup is not asked about")
	}
	m.Tabs = append(m.Tabs, &Tab{}) // opened meanwhile
	m.Answer(m.Asking[0].ID, RunDeclined)
	if len(tab.Spinoff.Making) != 0 || tab.SpinoffBusy != "" || !tab.SpinoffFailed.For("p1") {
		t.Fatalf("made past the limit: %+v, busy %q", tab.Spinoff, tab.SpinoffBusy)
	}
}

// What an agent left running in the background is not it taking up a
// message: not as it is typed in, nor after; work of its own is.
func TestBackgroundIsNotBegun(t *testing.T) {
	a := silent(t)
	now := time.Now()
	a.Begun = true
	a.Hook = HookAuthority{Source: hooks.ClaudeSource, State: detect.Working, Processes: 1, At: now}
	a.TypeMessage("Do it.", now)
	a.Classify(false, now)
	if a.Light != StBackground || a.Begun || !a.AwaitWork {
		t.Fatalf("%s, begun %v, awaits %v", a.Light.Label(), a.Begun, a.AwaitWork)
	}
	a.Hook.Processes = 0
	if a.Classify(false, now); a.Light != StWorking || !a.Begun {
		t.Fatalf("at work: %s, begun %v", a.Light.Label(), a.Begun)
	}
}

// A late prompt the user puts in the agent's input themselves is not begun
// on until something is sent from there, whatever the agent works on.
func TestSpinoffLatePromptPutIn(t *testing.T) {
	m, _, na, _ := reportCore(t)
	na.Pane, na.Light, na.Begun = silent(t).Pane, StIdle, true
	promptFor(t, m, "p1")
	PutIn{M: MsgRef{A: m.Ref(na), Msg: na.Messages[0]}}.Do(m)
	if len(na.Messages) != 0 || na.Begun {
		t.Fatalf("not put in: %+v", na.Messages)
	}
	na.Begun = true // what it was at goes on
	if s := m.SpinoffStart("na"); s != "" {
		t.Fatalf("said to be %q with the prompt in its input", s)
	}
	m.NoteLast(na, "from before", na.PartPutAt.Add(-time.Minute))
	if m.SpinoffStart("na") != "" {
		t.Fatal("an earlier prompt, read late, is taken for it")
	}
	m.NoteLast(na, "Do it, please.", na.PartPutAt.Add(time.Second))
	if s := m.SpinoffStart("na"); s != spinoff.StartBegun {
		t.Fatalf("sent, and %q", s)
	}
}

// A prompt that comes late gives its own tab time to start on it, and
// does not put off the report on another agent's parts.
func TestSpinoffWaitIsEachPartsOwn(t *testing.T) {
	m, tab, na, _ := reportCore(t)
	other := &Tab{PartOf: tab}
	other.ID, other.Light = "t1b", StExited
	tab.PaneList = append(tab.Panes(), &PaneTab{Kind: PaneAgent, A: other})
	tab.SpinoffReport[1].Part.From = "t1b"
	start := time.Now().Add(-SpinoffStartWait + time.Second)
	tab.Light = StWorking
	m.ReportWhenBegun(tab, start)
	promptFor(t, m, "p1")
	m.ReportWhenBegun(tab, start.Add(SpinoffStartWait))
	if len(other.Messages) != 1 || !strings.Contains(other.Messages[0].Text, "not been seen starting") {
		t.Fatalf("the other was put off: %+v", other.Messages)
	}
	if len(tab.Messages) != 0 || len(tab.SpinoffReport) != 1 || na.Begun {
		t.Fatalf("the late one was not waited for: %+v", tab.Messages)
	}
	m.ReportWhenBegun(tab, time.Now().Add(SpinoffStartWait))
	if len(tab.Messages) != 1 {
		t.Fatal("the late one is waited for for ever")
	}
}

// A tab the API has made has its place under max_tabs too, until it is
// made or could not be.
func TestSpinoffMadeByTheAPICountsToTheTabLimit(t *testing.T) {
	m, tab, repo := spinoffCore(t)
	three := 3
	m.Cfg.MaxTabs = &three
	second := &Tab{}
	second.Tab = state.Tab{ID: "t2", Name: "other", Dir: repo, Agent: agents.Claude, Worktrees: tab.Worktrees,
		Spinoff: &spinoff.Pending{Next: []spinoff.Part{{ID: "q1", Branch: "fix-q", Summary: "Q."}}}}
	m.Tabs = append(m.Tabs, second)
	cmd, err := m.APISpinoffCreate(APISpinoffMake{Tab: "t1", Part: "p1", Branch: "main"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	q := SpinoffCreate{T: m.Ref(second), Part: second.Spinoff.Next[0], Kind: agents.Claude, Name: "fix-q", Behind: true,
		Repos: []workspace.Repo{{Name: "api", Path: repo}}}
	q.Do(m)
	if !m.TabLimitReached() || len(second.Spinoff.Making) != 0 || !second.SpinoffFailed.For("q1") {
		t.Fatalf("made past the limit: %+v", second.Spinoff)
	}
	m.SpinoffMade(cmd().(SpinoffMsg)) // the name is taken: its place is free again
	if m.TabLimitReached() || tab.SpinoffFailed == nil {
		t.Fatal("its place is still taken")
	}
	q.Do(m)
	if !second.Spinoff.IsMaking("q1") {
		t.Fatalf("not made with a place free: %+v", second.SpinoffFailed)
	}
}

// A message before the prompt that paused the queue, sent or not, says
// nothing of the prompt still in it.
func TestSpinoffPromptBehindAPausedQueue(t *testing.T) {
	for _, unsent := range []bool{false, true} {
		m, tab, na, nb := reportCore(t)
		nb.Begun = true
		na.Light, na.QueuePaused, na.Unsent = StIdle, true, unsent
		promptFor(t, m, "p1")
		now := time.Now()
		m.ReportWhenBegun(tab, now)
		if len(tab.Messages) != 0 {
			t.Fatalf("unsent %v: told at once: %+v", unsent, tab.Messages)
		}
		m.ReportWhenBegun(tab, now.Add(SpinoffStartWait+time.Second))
		if len(tab.Messages) != 1 || !strings.Contains(tab.Messages[0].Text, "not been seen starting") {
			t.Fatalf("unsent %v: %+v", unsent, tab.Messages)
		}
		if na.Light = StExited; m.SpinoffStart("na") != spinoff.StartExited {
			t.Fatal("an agent gone with the prompt in its queue")
		}
		// Itself typed in and not taken up, it is told so.
		na.Light, na.Messages = StIdle, nil
		if want := map[bool]string{false: spinoff.StartStalled, true: spinoff.StartUnsent}[unsent]; m.SpinoffStart("na") != want {
			t.Fatalf("typed in: %q, want %q", m.SpinoffStart("na"), want)
		}
	}
}
