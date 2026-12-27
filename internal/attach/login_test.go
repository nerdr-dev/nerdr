package attach

import (
	"errors"
	"testing"
	"time"
)

func TestNeedsLogin(t *testing.T) {
	err := errors.New("why")
	for said, want := range map[string]bool{
		"me@box: Permission denied (publickey,password).":                true,
		"Host key verification failed.":                                  true,
		"Received disconnect: Too many authentication failures":          true,
		"ssh: connect to host box port 22: Connection refused":           false,
		"bash: line 1: /usr/local/bin/nerdr: Permission denied":          false,
		"ssh: Could not resolve hostname box: Name or service not known": false,
	} {
		var login *LoginError
		got := NeedsLogin(said, err)
		if errors.As(got, &login) != want || got.Error() != "why" || !errors.Is(got, err) {
			t.Errorf("%q: %#v, want a login %v", said, got, want)
		}
	}
}

func TestLoginWait(t *testing.T) {
	var last time.Duration
	for _, want := range []time.Duration{2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 10 * time.Minute} {
		if last = LoginWait(last); last != want {
			t.Fatalf("wait %v, want %v", last, want)
		}
	}
}
