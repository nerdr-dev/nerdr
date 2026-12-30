package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/nerdr-dev/nerdr/internal/hooks"
)

const scheduleUsage = `usage: nerdr schedule [list]
       nerdr schedule add --when WHEN [--repo REPO]… [--name NAME] [--kind KIND] [--model MODEL] [--effort EFFORT] TASK
       (or - to read TASK from stdin)
       nerdr schedule remove | pause | resume | run ID

Tasks nerdr starts by itself at set times. Each time one is due, nerdr
makes a new tab on a branch of its own from main, in a worktree in each
REPO (this tab's repositories when none is given), with an agent (KIND,
MODEL as for nerdr agent) given TASK as its first message. EFFORT is the
reasoning effort, as the agent names it, such as high; opencode takes one
only with a MODEL. "default" is the agent's own, in place of an alias's.

WHEN is days and a time, such as "wed 10:00", "mon,thu 08:30",
"mon-fri 09:00", "weekdays 09:00" or "daily 07:00", or a date for a task
to run once: "2027-01-15 14:00". Several times go in one: "daily
08:00,16:00", "mon 08:30; fri 14:00". The clock is this machine's.

list prints them as JSON, each with its id. pause keeps one from running
until resume; run runs it now too; remove takes it away, not the tabs it
made.

A task runs while nerdr does, its window open or closed, not once it is
quit. One that came due with nerdr quit or the machine asleep runs up to
12 hours late, else not until its next time.

Only when the user asks for it. The agent has none of your conversation,
and the user may not be there to answer it: write TASK in full, and what
it is to do when it is done, such as open a pull request. Not in a
sandbox.
`

// runSchedule is `nerdr schedule`.
func runSchedule(args []string) int {
	what := hooks.ScheduleList
	if len(args) > 0 {
		what, args = args[0], args[1:]
	}
	bad := func() int {
		fmt.Fprint(os.Stderr, scheduleUsage)
		return 2
	}
	p := map[string]any{"what": what}
	switch what {
	case hooks.ScheduleList:
		if len(args) > 0 {
			return bad()
		}
	case hooks.ScheduleRemove, hooks.SchedulePause, hooks.ScheduleResume, hooks.ScheduleRun:
		if len(args) != 1 || strings.HasPrefix(args[0], "-") {
			return bad()
		}
		p["name"] = args[0]
	case hooks.ScheduleAdd:
		fs := flag.NewFlagSet("schedule add", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		when := fs.String("when", "", "")
		name := fs.String("name", "", "")
		kind := fs.String("kind", "", "")
		model := fs.String("model", "", "")
		effort := fs.String("effort", "", "")
		var repos []string
		fs.Func("repo", "", func(s string) error {
			repos = append(repos, s)
			return nil
		})
		words, err := takeFlags(fs, args)
		if err != nil || *when == "" {
			return bad()
		}
		text := strings.Join(words, " ")
		if len(words) == 1 && words[0] == "-" {
			data, err := io.ReadAll(os.Stdin)
			if err != nil {
				fmt.Fprintln(os.Stderr, "nerdr schedule add:", err)
				return 1
			}
			text = string(data)
		}
		if strings.TrimSpace(text) == "" {
			fmt.Fprintf(os.Stderr, "nerdr schedule add: no task to run\n\n%s", scheduleUsage)
			return 2
		}
		if len(text) > hooks.MaxText {
			fmt.Fprintf(os.Stderr, "nerdr schedule add: the task is %d bytes; keep it under %d\n", len(text), hooks.MaxText)
			return 2
		}
		p["when"], p["name"], p["kind"], p["model"], p["effort"], p["text"] = *when, *name, *kind, *model, *effort, text
		if len(repos) > 0 {
			p["repos"] = repos
		}
	default:
		return bad()
	}
	answer, ok := ask("nerdr schedule", hooks.Schedule, p)
	if !ok {
		return 1
	}
	fmt.Println(answer)
	return 0
}
