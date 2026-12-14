package core

import (
	"testing"

	"github.com/nerdr-dev/nerdr/internal/spinoff"
	"github.com/nerdr-dev/nerdr/internal/workspace"
)

// A part sent again is known by the repositories it is for, named or
// worked out from its commits.
func TestSentAgain(t *testing.T) {
	wts := []workspace.Worktree{{Repo: "/r/api", Path: "/w/api"}, {Repo: "/r/web", Path: "/w/web"}}
	part := func(repos, in []string) spinoff.Part {
		return spinoff.Part{Branch: "fix", From: "1", Repos: repos, InRepos: in}
	}
	api, web := []string{"api"}, []string{"web"}
	for _, tc := range []struct {
		name string
		a, b spinoff.Part
		want bool
	}{
		{"commits in different ones", part(nil, api), part(nil, web), false},
		{"worked out, then named", part(nil, api), part(api, nil), true},
		{"all, then all named", part(nil, nil), part([]string{"web", "api"}, nil), true},
		{"all, then one", part(nil, nil), part(api, nil), false},
		{"the same one elsewhere", part([]string{"docs"}, nil), part([]string{"docs"}, nil), true},
		{"others elsewhere", part([]string{"docs"}, nil), part([]string{"site"}, nil), false},
		{"elsewhere, and all here", part([]string{"docs"}, nil), part(nil, nil), false},
		{"one here, and elsewhere too", part(api, nil), part([]string{"api", "docs"}, nil), false},
	} {
		if got := sentAgain(wts, tc.a, tc.b); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
	other := part(api, nil)
	other.From = "2"
	if sentAgain(wts, part(api, nil), other) {
		t.Error("another agent's")
	}
}
