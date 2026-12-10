package workspace

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestPlanRefusesABranchInTheWayOfTheName covers a name git cannot make a
// branch of, for one of another name in its way: deps where deps/… is
// wanted, and a/b where a is, here and on origin. The plan says so, as
// BranchClash does, before git is asked to make it and fails with
// "cannot lock ref".
func TestPlanRefusesABranchInTheWayOfTheName(t *testing.T) {
	for _, tc := range []struct {
		name, has, want, says string
		origin                bool
	}{
		{"deps under a local branch", "deps", "deps/charm-v2", "branch deps exists, so no branch can be named deps/…; pick another name, such as deps-charm-v2", false},
		{"deeper under a local branch", "a/b", "a/b/c/d", "branch a/b exists, so no branch can be named a/b/…; pick another name, such as a/b-c/d", false},
		{"over a local branch", "a/b", "a", "branch a/b exists, so no branch can be named a; pick another name", false},
		{"deps under origin's branch", "deps", "deps/charm-v2", "origin has a branch deps, so no branch can be named deps/…; pick another name, such as deps-charm-v2", true},
		{"over origin's branch", "a/b", "a", "origin has a branch a/b, so no branch can be named a; pick another name", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			r, _ := cloneWithOrigin(t, root, "r")
			if tc.origin {
				// Origin's alone: the local branch pushed, then let go of.
				run(t, r.Path, "git", "branch", tc.has)
				run(t, r.Path, "git", "push", "-q", "origin", tc.has)
				run(t, r.Path, "git", "fetch", "-q", "origin")
				run(t, r.Path, "git", "branch", "-q", "-D", tc.has)
			} else {
				run(t, r.Path, "git", "branch", tc.has)
			}
			clash := BranchClash
			if tc.origin {
				clash = OriginBranchClash
				if err := BranchClash(r.Path, tc.want); err != nil {
					t.Fatalf("BranchClash of origin's alone = %v", err)
				}
			}
			if err := clash(r.Path, tc.want); err == nil || err.Error() != tc.says {
				t.Fatalf("clash = %v, want %q", err, tc.says)
			}
			_, err := MakePlan(filepath.Join(root, "worktrees"), tc.want, []Repo{r})
			if err == nil || err.Error() != "r: "+tc.says {
				t.Fatalf("MakePlan = %v, want %q", err, "r: "+tc.says)
			}
		})
	}
}

// TestBranchClashLetsNeighboursBe covers names beside an existing branch,
// which git can make: another under the same folder, one that only starts
// the same, and the branch itself.
func TestBranchClashLetsNeighboursBe(t *testing.T) {
	root := t.TempDir()
	r, _ := cloneWithOrigin(t, root, "r")
	run(t, r.Path, "git", "branch", "deps/one")
	run(t, r.Path, "git", "branch", "fix")
	for _, b := range []string{"deps/two", "deps-two", "depsx", "fix", "fixes/x", "main", "other"} {
		if err := BranchClash(r.Path, b); err != nil {
			t.Errorf("BranchClash(%s) = %v", b, err)
		}
	}
	plan, err := MakePlan(filepath.Join(root, "worktrees"), "deps/two", []Repo{r})
	if err != nil || plan.Items[0].Mode != "new" {
		t.Fatalf("MakePlan = %+v, %v", plan, err)
	}
	// Not a repository: git cannot say, and nothing is in the way.
	if err := BranchClash(root, "deps"); err != nil {
		t.Fatalf("BranchClash outside a repository = %v", err)
	}
}

// TestPlanContinuesOriginsBranchOnlyWithNoLocalOneInTheWay covers origin's
// branch deps/x continued here, where a local branch deps stands in the
// way of checking it out.
func TestPlanContinuesOriginsBranchOnlyWithNoLocalOneInTheWay(t *testing.T) {
	root := t.TempDir()
	r, _ := cloneWithOrigin(t, root, "r")
	run(t, r.Path, "git", "push", "-q", "origin", "HEAD:refs/heads/deps/x")
	plan, err := MakePlan(filepath.Join(root, "worktrees"), "deps/x", []Repo{r})
	if err != nil || plan.Items[0].Mode != "remote" {
		t.Fatalf("MakePlan = %+v, %v", plan, err)
	}
	run(t, r.Path, "git", "update-ref", "-d", "refs/remotes/origin/deps/x")
	run(t, r.Path, "git", "branch", "deps")
	_, err = MakePlan(filepath.Join(root, "worktrees"), "deps/x", []Repo{r})
	if err == nil || !strings.Contains(err.Error(), "branch deps exists, so no branch can be named deps/…") {
		t.Fatalf("MakePlan = %v", err)
	}
}

// TestPlanLetsGoOfOriginsBranchDeletedThere covers origin's copy here of
// a branch deleted on origin since: it is no reason to refuse a name.
func TestPlanLetsGoOfOriginsBranchDeletedThere(t *testing.T) {
	root := t.TempDir()
	r, _ := cloneWithOrigin(t, root, "r")
	run(t, r.Path, "git", "push", "-q", "origin", "HEAD:refs/heads/deps")
	run(t, r.Path, "git", "fetch", "-q", "origin")
	run(t, filepath.Join(root, "others", "r"), "git", "push", "-q", "origin", ":deps")
	if err := OriginBranchClash(r.Path, "deps/x"); err == nil {
		t.Fatal("origin's copy here was not in the way to begin with")
	}
	plan, err := MakePlan(filepath.Join(root, "worktrees"), "deps/x", []Repo{r})
	if err != nil || plan.Items[0].Mode != "new" {
		t.Fatalf("MakePlan = %+v, %v", plan, err)
	}
}

// TestPlanAsksOriginForABranchPushedSince covers a branch in the way that
// another clone pushed to origin, not fetched here: origin is asked, in
// both directions: in the plan's one fetch, or with a git without fetch
// --porcelain, an ls-remote after it.
func TestPlanAsksOriginForABranchPushedSince(t *testing.T) {
	for _, porcelain := range []bool{true, false} {
		if porcelain && !hasPorcelain() {
			continue
		}
		t.Run(map[bool]string{true: "porcelain", false: "older git"}[porcelain], func(t *testing.T) {
			was := hasPorcelain
			hasPorcelain = func() bool { return porcelain }
			t.Cleanup(func() { hasPorcelain = was })
			planAsksOriginForABranchPushedSince(t)
		})
	}
}

func planAsksOriginForABranchPushedSince(t *testing.T) {
	root := t.TempDir()
	r, _ := cloneWithOrigin(t, root, "r")
	other := filepath.Join(root, "others", "r")
	run(t, other, "git", "push", "-q", "origin", "HEAD:refs/heads/deps", "HEAD:refs/heads/a/b")
	for want, says := range map[string]string{
		"deps/x": "r: origin has a branch deps, so no branch can be named deps/…",
		"a":      "r: origin has a branch a/b, so no branch can be named a;",
	} {
		if err := OriginBranchClash(r.Path, want); err != nil {
			t.Fatalf("fetched already: %v", err)
		}
		_, err := MakePlan(filepath.Join(root, "worktrees"), want, []Repo{r})
		if err == nil || !strings.HasPrefix(err.Error(), says) {
			t.Errorf("MakePlan(%s) = %v, want %q", want, err, says)
		}
	}
}
