package schedule

import (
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
	} {
		s, err := Parse(in)
		if err != nil || s.String() != want {
			t.Errorf("%q: %q, %v; want %q", in, s, err, want)
			continue
		}
		if back, err := Parse(s.String()); err != nil || back != s {
			t.Errorf("%q does not read back: %+v, %v", s, back, err)
		}
	}
	for in, want := range map[string]string{
		"":                     "no time",
		"wed":                  "no time",
		"10:00":                "no days",
		"wed 24:00":            "not a time",
		"wed 10:00 14:00":      "more than one time",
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
