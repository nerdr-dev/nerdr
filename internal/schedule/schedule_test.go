package schedule

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	for in, want := range map[string]string{
		"wed 10:00":                    "Wed 10:00",
		"Every Wednesday at 10:00":     "Wed 10:00",
		"thu, mon 8:30":                "Mon,Thu 08:30",
		"mon-fri 09:00":                "weekdays 09:00",
		"fri-mon 09:00":                "Mon,Fri,Sat,Sun 09:00",
		"weekends 12:00":               "weekends 12:00",
		"every day 07:05":              "daily 07:05",
		"mondays and tuesdays 23:59":   "Mon,Tue 23:59",
		"2027-01-15 14:00":             "2027-01-15 14:00",
		"  daily\t00:00 ":              "daily 00:00",
		"mon,tue,wed,thu,fri at 10:00": "weekdays 10:00",
		"10:00 on wed":                 "Wed 10:00",
		"10:00 on mon and tue":         "Mon,Tue 10:00",
		"10:00 mon,tue, 12:00 fri":     "Mon,Tue 10:00; Fri 12:00",
		// Several times.
		"daily 16:00, 8:00 and 16:00":           "daily 08:00,16:00",
		"mon,thu 08:30, fri 14:00":              "Mon,Thu 08:30; Fri 14:00",
		"mon 08:30; fri 14:00; mon 12:00;":      "Mon 08:30,12:00; Fri 14:00",
		"2027-01-15 14:00, 2027-01-20 09:00":    "2027-01-15 14:00; 2027-01-20 09:00",
		"2027-01-15 2027-01-20 14:00":           "2027-01-15 14:00; 2027-01-20 14:00",
		"wed 10:00; 2027-01-15 14:00 and 15:00": "Wed 10:00; 2027-01-15 14:00,15:00",
	} {
		s, err := Parse(in)
		if err != nil || s.String() != want {
			t.Errorf("%q: %q, %v; want %q", in, s, err, want)
			continue
		}
		if back, err := Parse(s.String()); err != nil || !reflect.DeepEqual(back, s) {
			t.Errorf("%q does not read back: %+v, %v", s, back, err)
		}
	}
	for in, want := range map[string]string{
		"":                     "no time",
		"wed":                  "no time",
		"10:00":                "no days",
		"wed 24:00":            "not a time",
		"wed 10:00; fri":       "no time",
		"wed 10:00, fri":       "no time",
		"wed 10:00; 14:00":     "no days",
		"10:00 mon tue 14:00":  "no days",
		";":                    "no time",
		"wed 2027-01-15 10:00": "not both",
		"onsdag 10:00":         `"onsdag"`,
		"2027-02-30 10:00":     `"2027-02-30"`,
		"mon-10:00":            `"mon-10:00"`,
	} {
		if _, err := Parse(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", in, err, want)
		}
	}
}

func TestNext(t *testing.T) {
	oslo, err := time.LoadLocation("Europe/Oslo")
	if err != nil {
		t.Skip(err)
	}
	const form = "2006-01-02 15:04"
	for _, c := range []struct{ when, now, want string }{
		{"wed 10:00", "2026-12-25 12:00", "2026-12-30 10:00"}, // a Friday
		{"wed 10:00", "2026-12-30 09:59", "2026-12-30 10:00"},
		{"wed 10:00", "2026-12-30 10:00", "2027-01-06 10:00"}, // not the same again
		{"daily 00:00", "2026-12-31 23:59", "2027-01-01 00:00"},
		{"weekdays 09:00", "2026-12-25 09:00", "2026-12-28 09:00"},
		// The clocks change on Sunday 28 March 2027: still 10:00.
		{"mon 10:00", "2027-03-22 10:00", "2027-03-29 10:00"},
		{"2027-01-15 14:00", "2026-12-25 12:00", "2027-01-15 14:00"},
		{"2026-12-25 11:00", "2026-12-25 12:00", ""},
		// The first of several.
		{"daily 08:00,16:00", "2026-12-25 08:00", "2026-12-25 16:00"},
		{"daily 08:00,16:00", "2026-12-25 16:00", "2026-12-26 08:00"},
		{"wed 10:00; mon 14:00", "2026-12-25 12:00", "2026-12-28 14:00"},
		{"2026-12-25 11:00; 2027-01-15 14:00", "2026-12-25 12:00", "2027-01-15 14:00"},
	} {
		s, err := Parse(c.when)
		if err != nil {
			t.Fatal(err)
		}
		now, err := time.ParseInLocation(form, c.now, oslo)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if at := s.Next(now); !at.IsZero() {
			got = at.Format(form)
		}
		if got != c.want {
			t.Errorf("%s after %s: %q, want %q", c.when, c.now, got, c.want)
		}
	}
}

func TestBranch(t *testing.T) {
	at := time.Date(2026, 12, 30, 10, 0, 7, 0, time.UTC)
	for name, want := range map[string]string{
		"Update dependencies":      "update-dependencies-20261230-1000-c0de",
		"Køyr «Oppdater» på A!":    "koyr-oppdater-pa-a-20261230-1000-c0de",
		"更新":                       "scheduled-20261230-1000-c0de",
		strings.Repeat("abc ", 30): "abc-abc-abc-abc-abc-abc-abc-abc-abc-abc-20261230-1000-c0de",
	} {
		if got := (Schedule{Name: name}).Branch(at, "c0de1234"); got != want {
			t.Errorf("%q: %s, want %s", name, got, want)
		}
	}
}

func TestLast(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse("2006-01-02 15:04", s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct{ when, now, want string }{
		{"daily 10:00", "2026-12-29 11:00", "2026-12-29 10:00"},
		{"daily 10:00", "2026-12-29 10:00", "2026-12-29 10:00"},
		{"daily 10:00", "2026-12-29 09:59", "2026-12-28 10:00"},
		{"wed 10:00", "2026-12-30 09:00", "2026-12-23 10:00"},
		{"2026-12-25 11:00", "2026-12-29 11:00", "2026-12-25 11:00"},
		{"daily 08:00,16:00", "2026-12-29 11:00", "2026-12-29 08:00"},
		{"mon 14:00; wed 10:00", "2026-12-29 11:00", "2026-12-28 14:00"},
	} {
		s, err := Parse(c.when)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.Last(at(c.now)); !got.Equal(at(c.want)) {
			t.Errorf("%s at %s: %s, want %s", c.when, c.now, got, c.want)
		}
	}
}

func TestNameOf(t *testing.T) {
	for task, want := range map[string]string{
		"Update dependencies\nand open a PR":                              "Update dependencies",
		"Update every dependency there is and open a pull request for it": "Update every dependency there is and…",
	} {
		if got := NameOf(task); got != want {
			t.Errorf("%q: %q, want %q", task, got, want)
		}
	}
}

// TestOnClock: the time due is the schedule's own in the new zone, also
// where the old zone's clock skipped it, by an hour or into another day.
func TestOnClock(t *testing.T) {
	for _, c := range []struct{ when, zone, before, want string }{
		{"2027-03-28 02:30", "Europe/Oslo", "2027-03-27 12:00", "2027-03-28 02:30"},
		{"daily 02:30", "Europe/Oslo", "2027-03-27 12:00", "2027-03-28 02:30"},
		{"wed 10:00", "Europe/Oslo", "2027-03-27 12:00", "2027-03-31 10:00"},
		{"daily 08:00,16:00", "Europe/Oslo", "2027-03-27 12:00", "2027-03-27 16:00"},
		// 02:30 is shown as 03:30, which is another day's time.
		{"sun 02:30; wed 03:30", "Europe/Oslo", "2027-03-27 12:00", "2027-03-28 02:30"},
		{"2027-09-05 00:30", "America/Santiago", "2027-09-04 12:00", "2027-09-05 00:30"},
		{"2027-01-01 00:00", "Asia/Tokyo", "2026-12-31 12:00", "2027-01-01 00:00"},
	} {
		loc, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Skip(err)
		}
		before, err := time.ParseInLocation("2006-01-02 15:04", c.before, loc)
		if err != nil {
			t.Fatal(err)
		}
		s, err := Parse(c.when)
		if err != nil {
			t.Fatal(err)
		}
		next := s.Next(before)
		if got := s.OnClock(next, before.UTC()); got.Format("2006-01-02 15:04 MST") != c.want+" UTC" {
			t.Errorf("%s, due %s: %s in UTC, want %s", c.when, next, got, c.want)
		}
		if got := s.OnClock(next, before); !got.Equal(next) {
			t.Errorf("%s in its own zone moved from %s to %s", c.when, next, got)
		}
	}
}

// TestMoveClock: a time the clock skipped, with another of the schedule's
// just after where it came, is the same after a restart, and its own in
// another zone; the schedule is saved and read in between.
func TestMoveClock(t *testing.T) {
	oslo, err := time.LoadLocation("Europe/Oslo")
	if err != nil {
		t.Skip(err)
	}
	spec, err := Parse("daily 02:30,03:45")
	if err != nil {
		t.Fatal(err)
	}
	evening := time.Date(2027, 3, 27, 20, 0, 0, 0, oslo)
	var s Schedule
	s.SetNext(spec, evening)
	if want := time.Date(2027, 3, 28, 3, 30, 0, 0, oslo); !s.Next.Equal(want) {
		t.Fatalf("due %s, want %s", s.Next, want)
	}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		loc  *time.Location
		want time.Time
	}{{oslo, s.Next}, {time.UTC, time.Date(2027, 3, 28, 2, 30, 0, 0, time.UTC)}} {
		var back Schedule
		if err := json.Unmarshal(b, &back); err != nil {
			t.Fatal(err)
		}
		if back.MoveClock(spec, evening.In(c.loc)); !back.Next.Equal(c.want) {
			t.Errorf("in %s: due %s, want %s", c.loc, back.Next, c.want)
		}
	}
}

// TestParseIsBounded: many dates by many times are refused, in one rule or
// several, before they are multiplied out.
func TestParseIsBounded(t *testing.T) {
	var dates, times []string
	for d := range 1000 {
		dates = append(dates, time.Date(2027, 1, 1+d, 0, 0, 0, 0, time.UTC).Format(dateForm))
	}
	for i := range 24 * 60 {
		times = append(times, fmt.Sprintf("%02d:%02d", i/60, i%60))
	}
	for _, in := range []string{
		strings.Join(append(dates, times...), " "),
		strings.Join(dates, " 10:00; ") + " 10:00,11:00",
	} {
		if _, err := Parse(in); err == nil || !strings.Contains(err.Error(), "at most 1000") {
			t.Errorf("%.40s…: %v", in, err)
		}
	}
	if s, err := Parse(strings.Join(dates, " ") + " 10:00"); err != nil || len(s.rules) != 1000 {
		t.Errorf("1000 times: %d, %v", len(s.rules), err)
	}
}
