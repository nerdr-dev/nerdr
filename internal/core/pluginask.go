package core

import (
	"fmt"
	"os"
	"reflect"
	"slices"
	"time"

	"github.com/nerdr-dev/nerdr/internal/clean"
	"github.com/nerdr-dev/nerdr/internal/hooks"
	"github.com/nerdr-dev/nerdr/internal/plugin"
)

// The user is asked whether an agent may run a plugin in the agent's tab,
// which is red until they answer: they may be in another tab, or have no
// nerdr open. The command the agent waits with cannot wait as long, as
// agents cut a command off: once its time is up it is told RunUnanswered,
// and the question stays. The answer then goes to the agent as a message,
// and a yes lets it run the same again, once, without being asked about.

// runAsk is a run the user is asked about, or has said yes to.
type runAsk struct {
	from     *Tab
	gen      uint64 // from's program: another one did not ask for it
	p        plugin.Plugin
	key      string
	vals     plugin.Values
	dir      *os.File // held open: the folder the user is shown
	confined bool
	// reply answers the command waiting for the run until deadline; nil
	// once it has been told the user has not answered.
	reply    func(hooks.Answer)
	deadline time.Time
	// until is when a yes given after the command ended is no longer good.
	until time.Time
}

// RunGrantFor is how long a yes given after the agent's command ended lets
// the agent run the plugin: it may be busy with something else first.
const RunGrantFor = 30 * time.Minute

// same reports whether r and o are the same run: of one agent, of the
// plugin as it is, with the same values in the same folder.
func (r *runAsk) same(o *runAsk) bool {
	if r.from != o.from || r.gen != o.gen || r.p.Dir != o.p.Dir || r.key != o.key || r.confined != o.confined ||
		len(r.vals) != len(o.vals) || len(r.vals) > 0 && !reflect.DeepEqual(r.vals, o.vals) {
		return false
	}
	a, err := r.dir.Stat()
	b, err2 := o.dir.Stat()
	return err == nil && err2 == nil && os.SameFile(a, b)
}

// runAskGone reports whether the agent that asked for r is no longer there.
func (m *Core) runAskGone(r *runAsk) bool {
	if !slices.Contains(m.AllAgents(), r.from) || r.from.Gen != r.gen || r.from.Light == StExited {
		return true
	}
	// It may have exited since its light was last looked at.
	if r.from.Pane == nil {
		return false
	}
	exited, _, _ := r.from.Pane.Exited()
	return exited
}

// askRun asks the user whether r may run, shown as run in the folder
// where, and starts it on a yes.
func (m *Core) askRun(r *runAsk, where string) Cmd {
	until := time.Now().Add(RunAskWait)
	for _, q := range m.Asking {
		if q.run == nil || q.run.from != r.from {
			continue
		}
		defer r.dir.Close()
		if !q.run.same(r) {
			r.reply(hooks.Answer{Text: RunBusy})
			return nil
		}
		// Asked for again while the user has not answered: the one
		// question is for this command now.
		if q.run.reply != nil {
			q.run.reply(hooks.Answer{Text: RunUnanswered})
		}
		q.run.reply, q.run.deadline, q.Until = r.reply, r.deadline, until
		return nil
	}
	q := &Question{Kind: AskPluginRun, A: m.Ref(r.from), P: r.p, Vals: r.vals, Dir: where, Confined: r.confined, Until: until, run: r}
	r.from.AsksRun = r.p.Name
	r.from.SetStatus(StBlocked)
	return m.Ask(q, func(answer string) Cmd { return m.runAnswered(r, answer) })
}

// runAnswered goes on with r, the user having answered: to the command
// waiting for it, or, that having ended, with a message to the agent.
func (m *Core) runAnswered(r *runAsk, answer string) Cmd {
	r.from.AsksRun = ""
	yes := answer == AnswerAllowed
	if m.runAskGone(r) {
		// Nobody is there to run it for, whatever the answer.
		r.dir.Close()
		if r.reply != nil {
			r.reply(hooks.Answer{Text: RunUnanswered})
		}
		return nil
	}
	if r.reply != nil && !time.Now().After(r.deadline) {
		if yes {
			return m.startRun(r)
		}
		r.dir.Close()
		r.reply(hooks.Answer{Text: answer})
		return nil
	}
	if r.reply != nil {
		r.reply(hooks.Answer{Text: RunUnanswered})
		r.reply = nil
	}
	name := clean.Line(r.p.Name)
	if !yes {
		r.dir.Close()
		m.AddMessageFrom(r.from, "plugin "+name, fmt.Sprintf("The user said no to your run of the plugin %s. Do not run it again unless they ask you to.", name), true, r.confined)
		return nil
	}
	r.until = time.Now().Add(RunGrantFor)
	m.runGrants = append(m.runGrants, r)
	m.AddMessageFrom(r.from, "plugin "+name, fmt.Sprintf("The user has now said yes to your run of the plugin %s. "+
		"Run it again with the same parameters, in the same folder: they are not asked again.", name), true, r.confined)
	return nil
}

// takeGrant is the yes the user has given to r, to be used this once, or
// nil.
func (m *Core) takeGrant(r *runAsk) *runAsk {
	i := slices.IndexFunc(m.runGrants, func(g *runAsk) bool { return time.Now().Before(g.until) && g.same(r) })
	if i < 0 {
		return nil
	}
	g := m.runGrants[i]
	m.runGrants = slices.Delete(m.runGrants, i, i+1)
	return g
}

// ExpireAsks tells the commands that have waited long enough for the
// user's answer that it has not come, the question going on without them;
// and drops the questions, and the yeses not used, of agents gone.
func (m *Core) ExpireAsks(now time.Time) Cmd {
	var cmds []Cmd
	for _, q := range slices.Clone(m.Asking) {
		r := q.run
		switch {
		case q.add != nil:
			if m.repoAskGone(q.add) {
				cmds = append(cmds, m.Answer(q.ID, RunUnanswered))
			}
		case r == nil:
		case m.runAskGone(r):
			cmds = append(cmds, m.Answer(q.ID, RunUnanswered))
		case r.reply != nil && now.After(q.Until):
			r.reply(hooks.Answer{Text: RunUnanswered})
			r.reply, q.Until = nil, time.Time{}
		}
	}
	m.runGrants = slices.DeleteFunc(m.runGrants, func(g *runAsk) bool {
		if now.Before(g.until) && !m.runAskGone(g) {
			return false
		}
		g.dir.Close()
		return true
	})
	return Batch(cmds...)
}
