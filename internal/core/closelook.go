package core

import (
	"slices"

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
// its pull request is merged with that head, MergedHeads, or when nothing
// was done in it (see workspace.Untouched), Untouched; all by the
// worktree's path. Running is what in its panes is at work, Background
// the programs its own started that run in none: closing it stops them.
type CloseInfoMsg struct {
	T                   TabRef
	Dirty, Unpushed     []string
	MergedHeads, Heads  map[string]string
	Untouched           map[string]string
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
		heads, untouched := make(map[string]string), make(map[string]string)
		for _, w := range wts {
			if h := workspace.Head(w); h != "" {
				heads[w.Path] = h
				if workspace.Untouched(w, h) {
					untouched[w.Path] = h
				}
			}
		}
		return CloseInfoMsg{T: q.T, Dirty: workspace.Dirty(wts), Unpushed: workspace.Unpushed(wts),
			MergedHeads: mergedBranchHeads(wts), Heads: heads, Untouched: untouched,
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

// A merged PR's head stays identifiable after squash/rebase merges, when
// Git ancestry alone cannot prove that the local branch's work is safe.
func mergedBranchHeads(wts []workspace.Worktree) map[string]string {
	heads := make(map[string]string)
	for _, w := range wts {
		if w.Branch == "" || git.CurrentBranch(w.Path) != w.Branch {
			continue
		}
		pr, ok := forges.BranchStatus(w.Path)
		if ok && pr.State == "MERGED" && pr.HeadOID != "" && workspace.Head(w) == pr.HeadOID {
			heads[w.Path] = pr.HeadOID
		}
	}
	return heads
}
