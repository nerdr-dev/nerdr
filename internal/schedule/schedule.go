// Package schedule is the tasks nerdr starts by itself at a set time: when
// each is due, and what it is to do. Running them is core's (see
// core.TickSchedules).
package schedule

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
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
	// Agent, Model and Effort are what the tab is started with: "" for the
	// agent a new tab has, and for its own model and reasoning effort.
	Agent  string `json:"agent,omitempty"`
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	// Paused keeps it from running until the user lets it go on.
	Paused bool `json:"paused,omitempty"`
	// Next is when it is due next, zero when it is not to run again.
	Next time.Time `json:"next,omitzero"`
	// NextClock is Next as When has it, a date and a time: the clock may
	// skip that time, and Next is then another. "" in a session saved
	// before it was kept.
	NextClock string `json:"next_clock,omitempty"`
	// LastRun is when it last ran, LastBranch the branch it made then, and
	// LastErr why it did not run the last time it was due.
	LastRun    time.Time `json:"last_run,omitzero"`
	LastBranch string    `json:"last_branch,omitempty"`
	LastErr    string    `json:"last_error,omitempty"`
	// LastTry is the Run that LastErr is to tell of, "" when the last did
	// not get as far as one: what comes of an older run does not change it.
	LastTry string `json:"last_try,omitempty"`
}

// SetNext has s be due next at the first time of spec, its When, after
// now; at none when there is none.
func (s *Schedule) SetNext(spec Spec, now time.Time) { s.Next, s.NextClock = spec.next(now) }

// MoveClock has s, as it was saved, be due at the time the clock of now's
// zone shows as the one it was worked out by did: a task due at 10 stays
// due at 10 on a machine that has come to another zone.
func (s *Schedule) MoveClock(spec Spec, now time.Time) {
	if s.Next.IsZero() {
		return
	}
	if at, err := time.ParseInLocation(clockForm, s.NextClock, now.Location()); err == nil {
		s.Next = at
		return
	}
	s.Next = spec.OnClock(s.Next, now)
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

// Spec is when a schedule is due: at the times of each of its rules.
type Spec struct{ rules []rule }

// rule is due at each of its times on each of days, or, with a date, on
// that date alone.
type rule struct {
	days  [7]bool // by time.Weekday
	date  string  // 2006-01-02
	times []clockTime
}

// clockTime is a time of day.
type clockTime struct{ hour, minute int }

// Usage says what Parse reads, for a hint or an error.
const Usage = `days and a time, such as "wed 10:00", "mon,thu 08:30", "mon-fri 09:00", "weekdays 09:00" or "daily 07:00", or a date: "2027-01-15 14:00"; ` +
	`several times as "daily 08:00,16:00" or "mon 08:30; fri 14:00"`

const (
	dateForm  = "2006-01-02"
	clockForm = dateForm + " 15:04"
)

var dayNames = [7]string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}

var (
	allDays  = [7]bool{true, true, true, true, true, true, true}
	weekdays = [7]bool{false, true, true, true, true, true, false}
	weekends = [7]bool{true, false, false, false, false, false, true}
)

var clock = regexp.MustCompile(`^([0-9]{1,2}):([0-9]{2})$`)

// Parse reads when a schedule is due: see Usage. Days or dates that follow
// a time begin another rule, as a ";" does; so does a time after days that
// follow theirs, as in "10:00 on mon and tue, 12:00 on fri".
func Parse(when string) (Spec, error) {
	var s Spec
	for _, part := range strings.Split(strings.ToLower(when), ";") {
		if strings.TrimSpace(part) == "" {
			continue
		}
		if err := s.parse(part); err != nil {
			return Spec{}, err
		}
	}
	if len(s.rules) == 0 {
		return Spec{}, errors.New("no time of day: give " + Usage)
	}
	return s, nil
}

// maxTimes is the most times a Spec has, each date's counted by itself: far
// more than anyone gives, and few enough to go through at every turn.
const maxTimes = 1000

// parse adds the rules of part, which has no ";", to s.
func (s *Spec) parse(part string) error {
	var days [7]bool
	var dates []string
	var times []clockTime
	hasDays, led := false, false // led: the times came before the days
	end := func() error {
		switch {
		case len(times) == 0:
			return errors.New("no time of day: give " + Usage)
		case hasDays && len(dates) > 0:
			return errors.New("give days or a date for a time, not both")
		case !hasDays && len(dates) == 0:
			return errors.New("no days: give " + Usage)
		}
		// Counted before each date is given its own.
		n := max(len(dates), 1) * len(times)
		for _, r := range s.rules {
			n += len(r.times)
		}
		if n > maxTimes {
			return fmt.Errorf("that is %d times; a schedule has at most %d", n, maxTimes)
		}
		if hasDays {
			s.add(rule{days: days, times: times})
		}
		for _, d := range dates {
			s.add(rule{date: d, times: times})
		}
		days, dates, times, hasDays, led = [7]bool{}, nil, nil, false, false
		return nil
	}
	// next is called before a day or a date: one after a time that has its
	// days begins another rule.
	next := func() error {
		if len(times) > 0 && !led {
			if hasDays || len(dates) > 0 {
				return end()
			}
			led = true
		}
		return nil
	}
	for _, f := range strings.FieldsFunc(part, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' || r == '\n' }) {
		if m := clock.FindStringSubmatch(f); m != nil {
			hour, _ := strconv.Atoi(m[1])
			minute, _ := strconv.Atoi(m[2])
			if hour > 23 || minute > 59 {
				return fmt.Errorf("%s is not a time: 00:00 to 23:59", f)
			}
			if led {
				if err := end(); err != nil {
					return err
				}
			}
			times = append(times, clockTime{hour, minute})
			continue
		}
		var d [7]bool
		switch f {
		case "every", "each", "on", "at", "and":
			continue
		case "day", "daily":
			d = allDays
		case "weekday", "weekdays":
			d = weekdays
		case "weekend", "weekends":
			d = weekends
		default:
			if _, err := time.Parse(dateForm, f); err == nil {
				if err := next(); err != nil {
					return err
				}
				dates = append(dates, f)
				continue
			}
			var ok bool
			if d, ok = dayRange(f); !ok {
				return fmt.Errorf("cannot read %q: give %s", f, Usage)
			}
		}
		if err := next(); err != nil {
			return err
		}
		hasDays = true
		for i := range d {
			days[i] = days[i] || d[i]
		}
	}
	return end()
}

// add adds r to s, to the rule of the same days or date if there is one,
// its times in order and each once.
func (s *Spec) add(r rule) {
	i := slices.IndexFunc(s.rules, func(o rule) bool { return o.days == r.days && o.date == r.date })
	if i < 0 {
		i = len(s.rules)
		s.rules = append(s.rules, rule{days: r.days, date: r.date})
	}
	times := append(slices.Clone(s.rules[i].times), r.times...)
	slices.SortFunc(times, func(a, b clockTime) int {
		return cmp.Or(cmp.Compare(a.hour, b.hour), cmp.Compare(a.minute, b.minute))
	})
	s.rules[i].times = slices.Compact(times)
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
	var out []string
	for _, r := range s.rules {
		out = append(out, r.String())
	}
	return strings.Join(out, "; ")
}

func (r rule) String() string {
	var times []string
	for _, t := range r.times {
		times = append(times, fmt.Sprintf("%02d:%02d", t.hour, t.minute))
	}
	at := " " + strings.Join(times, ",")
	switch {
	case r.date != "":
		return r.date + at
	case r.days == allDays:
		return "daily" + at
	case r.days == weekdays:
		return "weekdays" + at
	case r.days == weekends:
		return "weekends" + at
	}
	var names []string
	for i := range 7 {
		if d := (i + 1) % 7; r.days[d] { // Monday first
			names = append(names, dayNames[d])
		}
	}
	return strings.Join(names, ",") + at
}

// Next is the first time s is due after now, in now's time zone; zero when
// there is none, its dates gone by.
func (s Spec) Next(now time.Time) time.Time {
	at, _ := s.next(now)
	return at
}

// next is Next, and that time as s has it (Schedule.NextClock).
func (s Spec) next(now time.Time) (first time.Time, clock string) {
	for _, r := range s.rules {
		for _, t := range r.times {
			if at, day := r.next(t, now); !at.IsZero() && (first.IsZero() || at.Before(first)) {
				first, clock = at, fmt.Sprintf("%s %02d:%02d", day, t.hour, t.minute)
			}
		}
	}
	return first, clock
}

// next is the first time r is due at t after now, and the date r has it on.
func (r rule) next(t clockTime, now time.Time) (time.Time, string) {
	if r.date != "" {
		if at := r.onDate(t, now); at.After(now) {
			return at, r.date
		}
		return time.Time{}, ""
	}
	y, m, d := now.Date()
	for i := range 8 { // today's may be over: until the same day next week
		if !r.dueOn(y, m, d+i) {
			continue
		}
		if at := time.Date(y, m, d+i, t.hour, t.minute, 0, 0, now.Location()); at.After(now) {
			return at, time.Date(y, m, d+i, 0, 0, 0, 0, time.UTC).Format(dateForm)
		}
	}
	return time.Time{}, ""
}

// Last is the latest time s was due, now included, in now's time zone;
// zero when it has not been.
func (s Spec) Last(now time.Time) time.Time {
	var last time.Time
	for _, r := range s.rules {
		for _, t := range r.times {
			if at := r.last(t, now); at.After(last) {
				last = at
			}
		}
	}
	return last
}

// last is the latest time r was due at t, now included.
func (r rule) last(t clockTime, now time.Time) time.Time {
	if r.date != "" {
		if at := r.onDate(t, now); !at.After(now) {
			return at
		}
		return time.Time{}
	}
	y, m, d := now.Date()
	for i := range 8 {
		if !r.dueOn(y, m, d-i) {
			continue
		}
		if at := time.Date(y, m, d-i, t.hour, t.minute, 0, 0, now.Location()); !at.After(now) {
			return at
		}
	}
	return time.Time{}
}

// onDate is t on r's date, in now's time zone.
func (r rule) onDate(t clockTime, now time.Time) time.Time {
	d, err := time.Parse(dateForm, r.date)
	if err != nil {
		return time.Time{}
	}
	return time.Date(d.Year(), d.Month(), d.Day(), t.hour, t.minute, 0, 0, now.Location())
}

// dueOn is whether r is due on a day, which may be outside its month, as
// time.Date takes it. No clock is asked: a day is the same in every zone.
func (r rule) dueOn(y int, m time.Month, d int) bool {
	day := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	if r.date != "" {
		return day.Format(dateForm) == r.date
	}
	return r.days[day.Weekday()]
}

// OnClock is at, a time s was due by the clock of the zone it was worked out
// in, by the clock of now's zone: a task due at 10 stays due at 10 on a
// machine that has come to another. The time is s's own, as at may have been
// moved past one that zone's clock skipped, and so may its day: of s's times
// near at, it is the nearest. A zero time stays so. For a schedule that
// kept its NextClock, MoveClock need not guess.
func (s Spec) OnClock(at, now time.Time) time.Time {
	if at.IsZero() {
		return at
	}
	y, m, d := at.Date()
	shown := time.Date(y, m, d, at.Hour(), at.Minute(), 0, 0, time.UTC)
	day, due, off := d, clockTime{at.Hour(), at.Minute()}, 48*time.Hour
	for _, r := range s.rules {
		for i := d - 1; i <= d+1; i++ {
			if !r.dueOn(y, m, i) {
				continue
			}
			for _, t := range r.times {
				if o := time.Date(y, m, i, t.hour, t.minute, 0, 0, time.UTC).Sub(shown).Abs(); o < off {
					day, due, off = i, t, o
				}
			}
		}
	}
	return time.Date(y, m, day, due.hour, due.minute, 0, 0, now.Location())
}
