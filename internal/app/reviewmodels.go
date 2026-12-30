package app

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/nerdr-dev/nerdr/internal/agents"
	"github.com/nerdr-dev/nerdr/internal/config"
	"github.com/nerdr-dev/nerdr/internal/core"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// In a review pane, m on an agent, or the model button beside it, picks
// the model it reviews with: from the models the agent itself lists
// (agents.Models), those it was started with before, narrowed by what is
// typed, or what is typed when it is none of them. The lists are asked for
// as the pane opens, so they are there by the time one is picked. The model
// picked is kept in [review.models] in the config, for the reviews to
// come, as the rounds are.

// modelPick is the model being picked for kind.
type modelPick struct {
	kind   agents.Kind
	filter textinput.Model
	cursor int
	// pane is the pane it is picked in; one of a tester's picks the model
	// the tester runs, kept in [tester.models].
	pane *core.PaneTab
}

// pickingIn reports whether a model is being picked in pane p: the pick
// is that pane's alone, not every review or tester pane's.
func (m *Model) pickingIn(p *core.PaneTab) bool {
	return m.reviewPick != nil && m.reviewPick.pane == p
}

// tester reports whether the model is picked for the tab's tester.
func (p *modelPick) tester() bool { return p.pane != nil && p.pane.Tester }

// pickedModels are the models kept in the config for what p picks for:
// reviews, or the tester.
func (m *Model) pickedModels(p *modelPick) map[agents.Kind]string {
	if p.tester() {
		return m.tabOn().Core.Cfg.Tester.Models
	}
	return m.tabOn().Core.Cfg.Review.Models
}

// openModelPick starts picking the model kind reviews with, on the model
// it reviews with now.
func (m *Model) openModelPick(k agents.Kind, pane *core.PaneTab) tea.Cmd {
	if !agents.TakesModel(k) {
		m.toast("nerdr cannot start " + string(k) + " with a model of its choosing")
		return nil
	}
	in := newInput()
	in.Prompt = "model: "
	in.Placeholder = "type to narrow, or a model of your own"
	in.Focus()
	m.reviewPick = &modelPick{kind: k, filter: in, pane: pane}
	if c := m.pickedModels(m.reviewPick)[k]; c != "" {
		for i, ch := range m.choices(m.reviewPick) {
			if ch.Model == c {
				m.reviewPick.cursor = i
			}
		}
	}
	return tea.Batch(textinput.Blink, m.do(core.AskModels{Kind: k}))
}

// pickModel starts of's review by kind with model, and keeps it in the
// config for the reviews to come; "" for the model kind starts with by
// itself.
func (m *Model) pickModel(of *core.Tab, k agents.Kind, model string) tea.Cmd {
	p := m.reviewPick
	m.reviewPick = nil
	start := func() tea.Cmd { return m.startReviewWith(of, core.Reviewer{Kind: k, Model: model}) }
	cfg, table := &m.tabOn().Core.Cfg.Review.Models, "review.models"
	if p != nil && p.tester() {
		pane := p.pane
		start = func() tea.Cmd { return m.startTesterWith(of, pane, core.Reviewer{Kind: k, Model: model}, true) }
		cfg, table = &m.tabOn().Core.Cfg.Tester.Models, "tester.models"
	}
	if model != (*cfg)[k] {
		if *cfg == nil {
			*cfg = map[agents.Kind]string{}
		}
		if model == "" {
			delete(*cfg, k)
		} else {
			(*cfg)[k] = model
		}
		value := ""
		if model != "" {
			value = config.Quote(model)
		}
		save := m.editCoreConfig(string(k)+"'s model", core.EditConfig{
			Keys: []config.Edit{{Table: table, Key: string(k), Value: value}}})
		return tea.Batch(save, start())
	}
	return start()
}

// choices are what can be picked: the model the agent starts with by
// itself, the one picked before and others it was started with, those it
// listed, all narrowed by what is typed, and what is typed, when it is
// none of them.
func (m *Model) choices(p *modelPick) []core.PickChoice {
	return modelChoices(&m.tabOn().Core, p.kind, p.filter.Value(), m.pickedModels(p)[p.kind], "picked before")
}

// modelChoices are the models kind can be started with that typed narrows
// the list to, as choices has them; current is the one picked now, and
// note what is said of it.
func modelChoices(c *core.Core, kind agents.Kind, typed, current, note string) []core.PickChoice {
	l := c.AgentModels[kind]
	own := "the model it starts with"
	if l.Own != "" {
		own = l.Own
	}
	out := []core.PickChoice{{Label: "its own: " + own}}
	typed = strings.TrimSpace(typed)
	seen := map[string]bool{}
	currentNote := note
	add := func(am agents.AgentModel, note string) {
		if seen[am.ID] || !core.ModelMatches(am, typed) {
			return
		}
		seen[am.ID] = true
		label := am.ID
		if am.Name != "" && !strings.EqualFold(am.Name, am.ID) {
			label += dim("  " + am.Name)
		}
		if am.ID == current {
			note = currentNote
		}
		if note != "" {
			label += dim("  · " + note)
		}
		out = append(out, core.PickChoice{Model: am.ID, Label: label})
	}
	listed := map[string]agents.AgentModel{}
	for _, am := range l.Models {
		listed[am.ID] = am
	}
	used := c.UsedModels(kind)
	if _, ok := listed[current]; !ok && current != "" && !slices.Contains(used, current) {
		used = append([]string{current}, used...)
	}
	for _, id := range used {
		note := ""
		if _, ok := listed[id]; !ok {
			note = "used before"
		}
		add(cmp.Or(listed[id], agents.AgentModel{ID: id}), note)
	}
	for _, am := range l.Models {
		add(am, "")
	}
	if typed != "" && !seen[typed] && !strings.ContainsAny(typed, " \t") {
		out = append(out, core.PickChoice{Model: typed, Label: "use " + typed})
	}
	return out
}

// modelPickKey handles a key while the model is being picked: arrows
// move, enter starts the review, esc goes back to the agents, and the
// rest is typed into the filter.
func (m *Model) modelPickKey(of *core.Tab, msg tea.KeyPressMsg) tea.Cmd {
	p := m.reviewPick
	cs := m.choices(p)
	switch msg.String() {
	case "esc":
		m.reviewPick = nil
		return nil
	case "up":
		p.cursor = max(p.cursor-1, 0)
		return nil
	case "down":
		p.cursor = min(p.cursor+1, len(cs)-1)
		return nil
	case "enter":
		c := cs[min(max(p.cursor, 0), len(cs)-1)]
		return m.pickModel(of, p.kind, c.Model)
	}
	var cmd tea.Cmd
	before := p.filter.Value()
	p.filter, cmd = p.filter.Update(m.typed(msg))
	if p.filter.Value() != before {
		// Typing names a model: the first that matches, or what is typed.
		p.cursor = 0
		if strings.TrimSpace(p.filter.Value()) != "" && len(m.choices(p)) > 1 {
			p.cursor = 1
		}
	}
	return cmd
}

// modelPickLines draws review pane p while the model is picked.
func (m *Model) modelPickLines(t *core.Tab, pane *core.PaneTab, w, h int) []string {
	p := m.reviewPick
	of := pane.Of
	head := " Review " + m.machineOf(t).Core.AgentLabel(t, of) + "'s work with " + string(p.kind) + ", with the model:"
	if p.tester() {
		head = " Test the tab's work with " + string(p.kind) + ", with the model:"
	}
	lines := []string{head, "",
		" " + p.filter.View(), ""}
	l := m.tabOn().Core.AgentModels[p.kind]
	cs := m.choices(p)
	p.cursor = min(max(p.cursor, 0), len(cs)-1)
	switch {
	case l.Asking:
		lines = append(lines, dim("   asking "+string(p.kind)+" for its models…"))
	case len(l.Models) == 0 && l.Err != "":
		lines = append(lines, dim("   "+string(p.kind)+" listed no models ("+l.Err+"): type one"))
	case len(l.Models) == 0:
		lines = append(lines, dim("   "+string(p.kind)+" lists no models: type one"))
	}
	foot := []string{"", " " + keyHint("↑↓") + dim(" choose · ") + keyHint("enter") + dim(" start · ") +
		dim("type to narrow · ") + keyHint("esc") + dim(" back")}
	room := max(h-len(lines)-len(foot), 1)
	start := 0
	if p.cursor >= room {
		start = p.cursor - room + 1
	}
	sel := lipgloss.NewStyle().Foreground(accent).Bold(true)
	for i := start; i < len(cs) && i < start+room; i++ {
		c := cs[i]
		cursor := "   "
		label := c.Label
		if i == p.cursor {
			cursor, label = sel.Render(" ❯ "), sel.Render(label)
		}
		lines = append(lines, m.onClick(cursor+label, func(m *Model) tea.Cmd {
			return tea.Batch(m.goToPane(t, pane), m.pickModel(of, p.kind, c.Model))
		}))
	}
	if more := len(cs) - start - room; more > 0 {
		lines = append(lines, dim("   … "+strconv.Itoa(more)+" more: type to narrow"))
	}
	return fitLines(append(lines, foot...), w, h)
}
