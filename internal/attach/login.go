package attach

import (
	"strings"
	"time"
)

// LoginError is a server that did not let ssh in without asking: it wants
// a password, a key not at hand, or a word on its host key.
type LoginError struct{ Err error }

func (e *LoginError) Error() string { return e.Err.Error() }
func (e *LoginError) Unwrap() error { return e.Err }

// NeedsLogin is err as a *LoginError when what ssh said has it that the
// login failed, else err.
func NeedsLogin(said string, err error) error {
	// With the parenthesis, as ssh lists the ways to log in: without it a
	// shell says so of a program it may not run.
	for _, s := range []string{"Permission denied (", "Too many authentication failures", "Host key verification failed"} {
		if strings.Contains(said, s) {
			return &LoginError{err}
		}
	}
	return err
}

// LoginWait is how long to wait before a server that refused the login is
// tried again without asking, last being the wait before the try that
// failed, 0 for the first: long enough that a server which bans those who
// fail to log in again and again (fail2ban, CrowdSec) does not ban the
// user, while a key unlocked later still connects by itself.
func LoginWait(last time.Duration) time.Duration {
	switch {
	case last <= 0:
		return 2 * time.Minute
	case last <= 2*time.Minute:
		return 5 * time.Minute
	}
	return 10 * time.Minute
}
