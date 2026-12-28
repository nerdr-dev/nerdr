package review

import (
	"testing"
)

// TestAskWithNoWorktreeDoesNothing covers "?" on an empty worktree list,
// which used to index it to say what the change is compared with.
func TestAskWithNoWorktreeDoesNothing(t *testing.T) {
	m := Model{src: Local{}}
	if cmd := m.askSelected(false); cmd != nil {
		t.Fatal("asked about a worktree that is not there")
	}
}
