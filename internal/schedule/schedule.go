// Package schedule is the tasks nerdr starts by itself at a set time: when
// each is due, and what it is to do. Running them is core's (see
// core.TickSchedules).
package schedule

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nerdr-dev/nerdr/internal/workspace"
)

// Schedule is a task given to a new tab's agent each time it is due.
type Schedule struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// When says when it is due, as Parse reads it and Spec.String writes
	// it; the clock is that of the machine core runs on.
	When string `json:"when"`
	// Repos are the repositories the tab is made in, a worktree in each.
	Repos []workspace.Repo `json:"repos"`
	Task  string           `json:"task"`
	// Agent and Model are what the tab is started with: "" for the agent a
	// new tab has, and for its own model.
	Agent string `json:"agent,omitempty"`
	Model string `json:"model,omitempty"`
	// Paused keeps it from running until the user lets it go on.
	Paused bool `json:"paused,omitempty"`
	// Next is when it is due next, zero when it is not to run again.
	Next time.Time `json:"next,omitzero"`
	// LastRun is when it last ran, LastBranch the branch it made then, and
	// LastErr why it did not run the last time it was due.
	LastRun    time.Time `json:"last_run,omitzero"`
	LastBranch string    `json:"last_branch,omitempty"`
	LastErr    string    `json:"last_error,omitempty"`
	// LastTry is the Run that LastErr is to tell of, "" when the last did
	// not get as far as one: what comes of an older run does not change it.
	LastTry string `json:"last_try,omitempty"`
}

// Due is whether s is to run at now.
func (s Schedule) Due(now time.Time) bool {
	return !s.Paused && !s.Next.IsZero() && !now.Before(s.Next)
}

// Run is a run of a schedule whose tab is being made: kept until it is
// there, or could not be made, so that one cut short is told of.
type Run struct {
	ID       string `json:"id"`
	Schedule string `json:"schedule"` // its schedule's ID
	Branch   string `json:"branch"`
	// Final is that the schedule was not to run again as it began: once it
	// has its tab, the schedule is done with.
	Final bool `json:"final,omitempty"`
}

// Branch is the branch run id of s at now makes: its name, when, and a
// part of the run's id, for no two runs to have the same.
func (s Schedule) Branch(now time.Time, id string) string {
	return slug(s.Name) + now.Format("-20060102-1504-") + id[:min(len(id), 4)]
}

var notInSlug = regexp.MustCompile(`[^a-z0-9]+`)

// slug is name as the start of a branch's name.
func slug(name string) string {
	s := strings.NewReplacer("æ", "ae", "ø", "o", "å", "a", "ä", "a", "ö", "o", "ü", "u", "é", "e").Replace(strings.ToLower(name))
	s = strings.Trim(notInSlug.ReplaceAllString(s, "-"), "-")
	if len(s) > 40 {
		s = strings.Trim(s[:40], "-")
	}
	if s == "" {
		return "scheduled"
	}
	return s
}

// maxName is the longest name NameOf makes, in characters.
const maxName = 40

// NameOf is a name for a schedule of task, which was given none: the
// start of its first line.
func NameOf(task string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(task), "\n")
	line = strings.TrimSpace(line)
	if utf8.RuneCountInString(line) <= maxName {
		return line
	}
	cut := string([]rune(line)[:maxName])
	if i := strings.LastIndexByte(cut, ' '); i > maxName/2 {
		cut = cut[:i]
	}
	return strings.TrimSpace(cut) + "…"
}

// Spec is when a schedule is due: at Hour:Minute on each of Days, or, with
// no days, once, on Date.
type Spec struct {
	Days         [7]bool // by time.Weekday
	Date         string  // 2006-01-02
	Hour, Minute int
}

// Usage says what Parse reads, for a hint or an error.
const Usage = `days and a time, such as "wed 10:00", "mon,thu 08:30", "mon-fri 09:00", "weekdays 09:00" or "daily 07:00", or one date: "2027-01-15 14:00"`

const dateForm = "2006-01-02"

var dayNames = [7]string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}

var (
	allDays  = [7]bool{true, true, true, true, true, true, true}
	weekdays = [7]bool{false, true, true, true, true, true, false}
	weekends = [7]bool{true, false, false, false, false, false, true}
)

var clock = regexp.MustCompile(`^([0-9]{1,2}):([0-9]{2})$`)

// Parse reads when a schedule is due: see Usage.
func Parse(when string) (Spec, error) {
	var s Spec
	timed, days := false, false
	add := func(d [7]bool) {
		days = true
		for i := range d {
			s.Days[i] = s.Days[i] || d[i]
		}
	}
	fields := strings.FieldsFunc(strings.ToLower(when), func(r rune) bool { return r == ' ' || r == ',' || r == '\t' || r == '\n' })
	for _, f := range fields {
		switch f {
		case "every", "each", "on", "at", "and":
			continue
		case "day", "daily":
			add(allDays)
			continue
		case "weekday", "weekdays":
			add(weekdays)
			continue
		case "weekend", "weekends":
			add(weekends)
			continue
		}
		if m := clock.FindStringSubmatch(f); m != nil {
			if timed {
				return Spec{}, fmt.Errorf("%q has more than one time: make a schedule for each", when)
			}
			timed = true
			s.Hour, _ = strconv.Atoi(m[1])
			s.Minute, _ = strconv.Atoi(m[2])
			if s.Hour > 23 || s.Minute > 59 {
				return Spec{}, fmt.Errorf("%s is not a time: 00:00 to 23:59", f)
			}
			continue
		}
		if _, err := time.Parse(dateForm, f); err == nil {
			if s.Date != "" {
				return Spec{}, fmt.Errorf("%q has more than one date: make a schedule for each", when)
			}
			s.Date = f
			continue
		}
		if d, ok := dayRange(f); ok {
			add(d)
			continue
		}
		return Spec{}, fmt.Errorf("cannot read %q: give %s", f, Usage)
	}
	switch {
	case !timed:
		return Spec{}, errors.New("no time of day: give " + Usage)
	case days && s.Date != "":
		return Spec{}, errors.New("give days or a date, not both")
	case !days && s.Date == "":
		return Spec{}, errors.New("no days: give " + Usage)
	}
	return s, nil
}

// dayRange is the days f names: one ("wed", "wednesday", "wednesdays") or
// from one to another ("mon-fri").
func dayRange(f string) (out [7]bool, ok bool) {
	from, to, ranged := strings.Cut(f, "-")
	a, ok := dayOf(from)
	if !ok {
		return out, false
	}
	b := a
	if ranged {
		if b, ok = dayOf(to); !ok {
			return out, false
		}
	}
	for d := a; ; d = (d + 1) % 7 {
		out[d] = true
		if d == b {
			return out, true
		}
	}
}

func dayOf(f string) (int, bool) {
	for i := range 7 {
		full := strings.ToLower(time.Weekday(i).String())
		if f == full || f == full+"s" || f == full[:3] || i == 2 && f == "tues" || i == 4 && (f == "thur" || f == "thurs") {
			return i, true
		}
	}
	return 0, false
}

// String is s as Parse reads it.
func (s Spec) String() string {
	at := fmt.Sprintf(" %02d:%02d", s.Hour, s.Minute)
	switch {
	case s.Date != "":
		return s.Date + at
	case s.Days == allDays:
		return "daily" + at
	case s.Days == weekdays:
		return "weekdays" + at
	case s.Days == weekends:
		return "weekends" + at
	}
	var names []string
	for i := range 7 {
		if d := (i + 1) % 7; s.Days[d] { // Monday first
			names = append(names, dayNames[d])
		}
	}
	return strings.Join(names, ",") + at
}

// Next is the first time s is due after now, in now's time zone; zero when
// there is none, its date gone by.
func (s Spec) Next(now time.Time) time.Time {
	if s.Date != "" {
		d, err := time.Parse(dateForm, s.Date)
		if err != nil {
			return time.Time{}
		}
		at := time.Date(d.Year(), d.Month(), d.Day(), s.Hour, s.Minute, 0, 0, now.Location())
		if !at.After(now) {
			return time.Time{}
		}
		return at
	}
	y, m, d := now.Date()
	for i := range 8 { // today's may be over: until the same day next week
		// The day is told by its noon, which no change of the clocks moves
		// to another day.
		if !s.Days[time.Date(y, m, d+i, 12, 0, 0, 0, now.Location()).Weekday()] {
			continue
		}
		if at := time.Date(y, m, d+i, s.Hour, s.Minute, 0, 0, now.Location()); at.After(now) {
			return at
		}
	}
	return time.Time{}
}

// Last is the latest time s was due, now included, in now's time zone;
// zero when it has not been.
func (s Spec) Last(now time.Time) time.Time {
	if s.Date != "" {
		d, err := time.Parse(dateForm, s.Date)
		if err != nil {
			return time.Time{}
		}
		if at := time.Date(d.Year(), d.Month(), d.Day(), s.Hour, s.Minute, 0, 0, now.Location()); !at.After(now) {
			return at
		}
		return time.Time{}
	}
	y, m, d := now.Date()
	for i := range 8 {
		if !s.Days[time.Date(y, m, d-i, 12, 0, 0, 0, now.Location()).Weekday()] {
			continue
		}
		if at := time.Date(y, m, d-i, s.Hour, s.Minute, 0, 0, now.Location()); !at.After(now) {
			return at
		}
	}
	return time.Time{}
}

// OnClock is at, a time s was due by the clock of the zone it was worked out
// in, by the clock of now's zone: a task due at 10 stays due at 10 on a
// machine that has come to another. The time is s's own, as at may have been
// moved past one that zone's clock skipped, and so may its day. A zero time
// stays so.
func (s Spec) OnClock(at, now time.Time) time.Time {
	if at.IsZero() {
		return at
	}
	y, m, d := at.Date()
	shown := time.Date(y, m, d, at.Hour(), at.Minute(), 0, 0, time.UTC)
	day, off := d, 48*time.Hour
	for i := d - 1; i <= d+1; i++ {
		if o := time.Date(y, m, i, s.Hour, s.Minute, 0, 0, time.UTC).Sub(shown).Abs(); o < off {
			day, off = i, o
		}
	}
	return time.Date(y, m, day, s.Hour, s.Minute, 0, 0, now.Location())
}
