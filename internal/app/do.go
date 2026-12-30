package app

import (
	"errors"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/nerdr-dev/nerdr/internal/core"
	"github.com/nerdr-dev/nerdr/internal/fleet"
)

// do has core do r: what the user did that changes core's state rather
// than only what the TUI shows. It goes to the machine of the tab r names,
// or, naming none, to the one the user is on (forOf). With core in this
// process it is done there and then, Mu held as in Update; see
// core.Request.
func (m *Model) do(r core.Request) tea.Cmd { return m.doOn(m.forOf(r), r) }

// doChecked is do, and whether r was done: not when there is no core to
// do it, or a core in another process failed to. For what is to follow
// only once r is done, such as review comments taken away once the
// message with them is queued.
func (m *Model) doChecked(r core.Request) (tea.Cmd, bool) {
	return m.doCheckedOn(m.forOf(r), r)
}

// doCheckedOn is doChecked, by the core of mc.
func (m *Model) doCheckedOn(mc *fleet.Machine, r core.Request) (tea.Cmd, bool) {
	switch {
	case mc.Conn == nil && mc.Core.Copy:
		m.toast(m.goneToast(mc))
		return nil, false
	case mc.Conn == nil:
		return fromCore(r.Do(&mc.Core)), true
	case mc.Away || mc.Gone != "":
		m.toast(m.goneToast(mc))
		return nil, false
	}
	m.sayState(mc)
	evs, err := mc.Conn.Run(r)
	cmd := m.told(mc, evs)
	if err != nil {
		m.toast(err.Error())
		return cmd, false
	}
	return cmd, true
}

// cutOff reports whether mc is known not to be there to do anything:
// doChecked asks it nothing then.
func (m *Model) cutOff(mc *fleet.Machine) bool {
	if mc.Conn == nil {
		return mc.Core.Copy
	}
	return mc.Away || mc.Gone != ""
}

// forOf is the machine to do r: that of the tab or pane it names, else
// that of the dialog open or the active tab (dialogOn).
func (m *Model) forOf(r core.Request) *fleet.Machine {
	if mc := m.fleet.Naming(r); mc != nil {
		return mc
	}
	return m.dialogOn()
}

// doOn has the core of mc do r, as do.
func (m *Model) doOn(mc *fleet.Machine, r core.Request) tea.Cmd {
	if mc.Conn == nil && mc.Core.Copy {
		// A server never connected to: nothing to do it.
		m.toast(m.goneToast(mc))
		return nil
	}
	if mc.Conn != nil {
		return m.doRemote(mc, r)
	}
	return fromCore(r.Do(&mc.Core))
}

// stepOn has the core of mc do r, a step of job, now or, the client being
// without the core just then, once it is not: a core that went quiet may
// answer again over the same connection, and the job then goes on.
func (m *Model) stepOn(mc *fleet.Machine, job string, r core.Request) tea.Cmd {
	return m.oweOn(mc, fleet.Owed{Job: job, Req: r, Step: true})
}

// endOn has the core of mc do r, which ends what it has of job, as stepOn;
// also when the job is given up meanwhile.
func (m *Model) endOn(mc *fleet.Machine, job string, r core.Request) tea.Cmd {
	return m.oweOn(mc, fleet.Owed{Job: job, Req: r})
}

// oweOn asks o of the core of mc, or keeps it for payOwed.
func (m *Model) oweOn(mc *fleet.Machine, o fleet.Owed) tea.Cmd {
	if mc.Conn == nil && !mc.Core.Copy {
		return fromCore(o.Req.Do(&mc.Core))
	}
	if mc.Conn == nil || mc.Away || mc.Gone != "" {
		mc.Owed = append(mc.Owed, o)
		return nil
	}
	m.sayState(mc)
	evs, err := mc.Conn.Run(o.Req)
	// An end not known to be done is asked again: twice does no harm. A
	// step is asked again only when it never went.
	if errors.Is(err, core.ErrNotAsked) || !o.Step && errors.Is(err, core.ErrCoreGone) {
		mc.Owed = append(mc.Owed, o)
	} else if err != nil {
		m.toast(err.Error())
	}
	return m.told(mc, evs)
}

// payOwed asks the core of mc what it is still to be asked, once the client
// is not without it.
func (m *Model) payOwed(mc *fleet.Machine) tea.Cmd {
	if mc.Away || mc.Gone != "" || !mc.Conn.Answers() {
		return nil
	}
	owed := mc.Owed
	mc.Owed = nil
	var cmds []tea.Cmd
	for _, o := range owed {
		if r := m.spinoffRun; r != nil && o.Step && o.Job == r.job && r.expired() {
			cmds = append(cmds, m.spinoffRunExpired())
			continue
		}
		cmds = append(cmds, m.oweOn(mc, o))
	}
	return tea.Batch(cmds...)
}

// dropSteps lets go of the steps of job no core was asked yet: the job is
// given up.
func (m *Model) dropSteps(job string) {
	for _, mc := range m.fleet.Machines() {
		mc.Owed = slices.DeleteFunc(mc.Owed, func(o fleet.Owed) bool { return o.Step && o.Job == job })
	}
}

// saveLayout has core save the session, with how the TUI lays out the
// tabs now.
func (m *Model) saveLayout() {
	for _, mc := range m.fleet.Live() {
		l := m.layoutOn(mc)
		m.doOn(mc, core.Save{Layout: &l})
	}
}
