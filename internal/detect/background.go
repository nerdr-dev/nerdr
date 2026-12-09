package detect

import (
	"regexp"
	"strconv"
	"strings"
)

// copilot shows what it left running in the background at the bottom of
// its screen: 1.0.98 with an activity line while it waits for the shells,
// 1.0.120 with "1 background /tasks" at the head of the footer once its
// turn is over. Its hooks say nothing of either.
var (
	copilotWaitingShells = regexp.MustCompile(`(?i)^\s*(?:[a-z][a-z0-9 -]{0,20}\s*·\s*)*\S\s+Waiting for background shells(?:\s|·|$)`)
	copilotTasksStart    = regexp.MustCompile(`^\s*\d+\s+background\b`)
	copilotTasks         = regexp.MustCompile(`^\s*(\d+)\s+background\s+/tasks\s*(?:·|$)`)
)

// BackgroundProcesses is how many commands the agent of kind shows it left
// running in the background, or 0 when its screen shows none. Only
// copilot's screen says so. A screen that shows the activity line but not
// the count stands for one. Only the bottom 6 rows are read, as a narrow
// pane wraps the footer, or the hints after the line, onto more rows; and
// the count only at the head of a row, followed, on it or on the rows
// below, by the footer's next item or nothing: an answer or a prompt
// quoting it is not it.
func BackgroundProcesses(kind string, in Input) int {
	if kind != "copilot" {
		return 0
	}
	rows := strings.Split(bottomNonEmpty(in.Screen, 6), "\n")
	for i, row := range rows {
		if !copilotTasksStart.MatchString(row) {
			continue
		}
		if m := copilotTasks.FindStringSubmatch(strings.Join(rows[i:], " ")); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil {
				return n
			}
		}
	}
	for _, row := range rows {
		if copilotWaitingShells.MatchString(row) {
			return 1
		}
	}
	return 0
}
