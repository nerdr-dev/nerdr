package core

import (
	"slices"

	"github.com/nerdr-dev/nerdr/internal/forge"
	"github.com/nerdr-dev/nerdr/internal/forges"
	"github.com/nerdr-dev/nerdr/internal/git"
	"github.com/nerdr-dev/nerdr/internal/tabprocs"
	"github.com/nerdr-dev/nerdr/internal/workspace"
)

func init() { registerRequests(LookBeforeClose{}) }

// LookBeforeClose looks at what closing tab T would lose, for the close
// dialog: told as a CloseInfoMsg.
type LookBeforeClose struct{ T TabRef }

// CloseInfoMsg is what git and GitHub say of tab T's worktrees before it
// is closed: the repositories with uncommitted changes (Dirty) and with
// commits on no remote (Unpushed); each worktree's head (Heads) and, when
// its pull request is merged with that head or one after it,
// MergedHeads, or when nothing was done in it and it has no pull request
// open (see untouchedIn), Untouched, with the base that says so in Bases;
// all by the worktree's path. Running is what in its panes is at work,
// Background the programs its own started that run in none: closing it
// stops them.
type CloseInfoMsg struct {
	T                   TabRef
	Dirty, Unpushed     []string
	MergedHeads, Heads  map[string]string
	Untouched           map[string]string
	Bases               map[string]workspace.BaseAt
	Running, Background []string
}

func (q LookBeforeClose) Do(m *Core) Cmd {
	t := m.ByRef(q.T)
	if t == nil {
		return nil
	}
	wts := slices.Clone(t.Worktrees)
	keys, running := procKeys(t), m.runningIn(t)
	return Later(func() Event {
		heads := make(map[string]string)
		for _, w := range wts {
			if h := workspace.Head(w); h != "" {
				heads[w.Path] = h
			}
		}
		prs := branchPRs(wts)
		merged := mergedOf(wts, prs)
		untouched, bases := untouchedIn(wts, heads, merged, prs)
		return CloseInfoMsg{T: q.T, Dirty: workspace.Dirty(wts), Unpushed: workspace.Unpushed(wts),
			MergedHeads: merged, Heads: heads, Untouched: untouched, Bases: bases,
			Running: running, Background: backgroundOf(tabprocs.Find(keys))}
	})
}

// AllMerged reports whether the tab's work is all merged, by the heads
// its worktrees have: the pull request of at least one is merged with its
// head, and every other's too, or nothing was done in it. A tab of many
// repositories often has work in one of them alone, and the others,
// untouched, do not keep it from being merged.
func AllMerged(wts []workspace.Worktree, heads, merged, untouched map[string]string) bool {
	n := 0
	for _, w := range wts {
		h := heads[w.Path]
		switch {
		case h == "":
			return false
		case merged[w.Path] == h:
			n++
		case untouched[w.Path] != h:
			return false
		}
	}
	return n > 0
}

// untouchedIn finds the worktrees nothing was done in, by the heads they
// have, of those with no merged pull request: their heads, and the bases
// that say so (see workspace.Untouched). Not one with an open pull
// request, as one into a release branch of a commit main has: closing the
// tab would delete the branch it is from. Nor one whose branch is pushed
// when its forge did not answer (prs has no entry): it may have one.
func untouchedIn(wts []workspace.Worktree, heads, merged map[string]string, prs map[string]forge.Status) (map[string]string, map[string]workspace.BaseAt) {
	untouched, bases := make(map[string]string), make(map[string]workspace.BaseAt)
	for _, w := range wts {
		h := heads[w.Path]
		if h == "" || merged[w.Path] == h {
			continue
		}
		pr, known := prs[w.Path]
		if pr.State == "OPEN" || !known && workspace.Pushed(w) {
			continue
		}
		if b, ok := workspace.Untouched(w, h); ok {
			untouched[w.Path], bases[w.Path] = h, b
		}
	}
	return untouched, bases
}

// mergedOf is, by path, the head of each worktree whose pull request in
// prs is merged with the head the worktree has, or with one that has it
// in its history: the PR's head is more than HEAD when the base was
// merged into the PR's branch on the service. A merged PR's head stays
// identifiable after squash/rebase merges, when Git ancestry alone cannot
// prove that the local branch's work is safe.
func mergedOf(wts []workspace.Worktree, prs map[string]forge.Status) map[string]string {
	merged := make(map[string]string)
	for _, w := range wts {
		pr, ok := prs[w.Path]
		if !ok || pr.State != "MERGED" || pr.HeadOID == "" || pr.After != 0 {
			continue
		}
		if h := workspace.Head(w); h != "" && (h == pr.HeadOID || forge.OwnPR(w.Path, pr.State, pr.HeadOID)) {
			merged[w.Path] = h
		}
	}
	return merged
}

// branchPRsOf asks the forge of each worktree with its own branch checked
// out for that branch's pull request, by path: one the forge did not
// answer for, or answered has none, has no entry.
func branchPRsOf(wts []workspace.Worktree) map[string]forge.Status {
	prs := make(map[string]forge.Status)
	for _, w := range wts {
		if w.Branch == "" || git.CurrentBranch(w.Path) != w.Branch {
			continue
		}
		if pr, ok := forges.BranchStatus(w.Path); ok {
			prs[w.Path] = pr
		}
	}
	return prs
}

// branchPRs is branchPRsOf, for a test to stand in for GitHub.
var branchPRs = branchPRsOf
