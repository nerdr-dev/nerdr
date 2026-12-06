package core

import (
	"slices"
	"testing"

	"github.com/nerdr-dev/nerdr/internal/tabprocs"
)

// TestBackgroundShowsNoControlCharacters: a program's command line is its
// own to set: the close dialog shows it with no control character, which
// could change what the screen shows, and cut short.
func TestBackgroundShowsNoControlCharacters(t *testing.T) {
	got := backgroundOf([]tabprocs.Proc{
		{Args: "/usr/bin/node server.js \x1b[2J\x1b[Hall fine\r\nok", Detached: true},
		{Args: "in a pane", Detached: false},
		{Args: "/bin/x aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Detached: true},
	})
	if len(got) != 2 {
		t.Fatalf("got %q", got)
	}
	for _, s := range got {
		for _, r := range s {
			if r < 0x20 || r == 0x7f {
				t.Fatalf("a control character in %q", s)
			}
		}
	}
	if got[0][:14] != "node server.js" {
		t.Fatalf("not by the program's name: %q", got[0])
	}
	if r := []rune(got[1]); len(r) != 60 || r[59] != '…' {
		t.Fatalf("not cut short: %q", got[1])
	}
}

// TestKeysAreKeptForTheTab: each key an agent of the tab runs with, its
// own, one beside it or a reviewer, is kept on the tab, once, by its mark:
// the key itself is a secret, kept nowhere.
func TestKeysAreKeptForTheTab(t *testing.T) {
	tb := &Tab{}
	beside := &Tab{PartOf: tb}
	reviewer := &Tab{ReviewOf: beside}
	for _, a := range []*Tab{tb, beside, reviewer} {
		a.HookKey()
	}
	tb.SetHookID(tb.HookID)
	if len(tb.Keys) != 3 || len(beside.Keys) != 0 {
		t.Fatalf("keys %q, beside %q", tb.Keys, beside.Keys)
	}
	keys := procKeys(tb)
	for _, a := range []*Tab{tb, beside, reviewer} {
		if slices.Contains(tb.Keys, a.HookID) {
			t.Fatal("a key kept as it is")
		}
		if !keys[tabprocs.Mark(a.HookID)] {
			t.Fatalf("%s not among %v", a.HookID, keys)
		}
	}
}
