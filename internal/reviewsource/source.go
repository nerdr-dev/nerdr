// Package reviewsource is what nerdr's review panel reads of the
// repositories it shows (Source): read where they are (Local), or asked of
// core over the client's connection (Asker), as the panel may run on
// another machine than they do.
package reviewsource

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/nerdr-dev/nerdr/internal/analysis"
	"github.com/nerdr-dev/nerdr/internal/codereview"
	"github.com/nerdr-dev/nerdr/internal/forge"
	"github.com/nerdr-dev/nerdr/internal/forges"
	"github.com/nerdr-dev/nerdr/internal/git"
	"github.com/nerdr-dev/nerdr/internal/order"
	"github.com/nerdr-dev/nerdr/internal/safefile"
	"github.com/nerdr-dev/nerdr/internal/walkthrough"
	"github.com/nerdr-dev/nerdr/internal/why"
)

// Source is all the review panel reads of the repositories it shows: git,
// gh and the worktrees' files. The panel may run on another machine than
// they do, so it reads them through a Source and nothing else, which
// review's TestReviewReadsThroughSource holds it to. Its methods may be
// called from any goroutine.
type Source interface {
	// ListWorktrees lists repo's worktrees.
	ListWorktrees(repo string) ([]git.Worktree, error)
	// DetectBase is the branch worktree wt's branch left, or "".
	DetectBase(wt string) string

	// Files lists c's changed files, and on success the lines added and
	// removed in each.
	Files(c git.Comparison) ([]git.FileStatus, map[string]git.LineCount, error)
	// Diff is the unified diff of file's change in c; original is the
	// path it had before a rename, or file.
	Diff(c git.Comparison, file string, untracked bool, original string) (string, error)
	// OldFile is file as c's change found it, formatted for the diff pane.
	OldFile(c git.Comparison, file string) (string, error)
	// OldSource is file's content as c's change found it.
	OldSource(c git.Comparison, file string) (string, error)
	// FullNewFile is file in worktree wt whole, with diff's changes marked.
	FullNewFile(wt, file, diff string) (string, error)
	// ReadFile is file's content in worktree wt.
	ReadFile(wt, file string) (string, error)
	// Summary counts worktree wt's uncommitted changes: the files, and the
	// lines added and removed.
	Summary(wt string) (files, add, del int)
	// Stamps is a stamp of each of paths in worktree wt that changes when
	// the file does; a file that cannot be read has none.
	Stamps(wt string, paths []string) map[string]string

	// GhAvailable reports whether the gh CLI is installed.
	GhAvailable() bool
	// CurrentPR is the pull request for worktree wt's branch; see
	// forges.CurrentPR.
	CurrentPR(wt string) (pr forge.PR, ok bool, msg string)
	// FailedRunLogs are the logs of the failed jobs behind checks; see
	// forges.FailedRunLogs.
	FailedRunLogs(wt string, checks []forge.Check, limit int) (string, error)

	// Notes are worktree wt's why notes, with the findings of its latest
	// code review added (see internal/codereview).
	Notes(wt string) why.Index
	// Order is the reading order of branch in worktree wt.
	Order(wt, branch string) order.Index
	// Walkthrough is the walkthrough of branch in worktree wt, if there is
	// one (ok), and whether one of files, the change's, was edited after
	// it was written (older).
	Walkthrough(wt, branch string, files []string) (w walkthrough.Walkthrough, ok, older bool)
	// WalkthroughPage draws the page of branch's walkthrough in worktree
	// wt, from the change as it is now: a page of its own, for the client
	// to write where it runs and open. ok is false when there is no
	// walkthrough.
	WalkthroughPage(wt, branch string) (page []byte, ok bool, err error)

	// LoadProject reads worktree wt's code anew, for Imports, and gives
	// its version: another once the code has changed. It walks the whole
	// tree: the slow part.
	LoadProject(wt string) (version int)
	// Imports is the import graph among paths in wt's code, as
	// LoadProject last read it (see analysis.Project.Imports); nil before.
	Imports(wt string, paths []string) map[string][]string
	// Find is where name is in wt's files as they are now, in any
	// language: the lines that define it, and those that use it, the ones
	// in file first.
	Find(wt, file, name string) (analysis.Found, error)
}

// Local is the Source that reads the repositories on this machine.
type Local struct{}

func (Local) ListWorktrees(repo string) ([]git.Worktree, error) { return git.ListWorktrees(repo) }

func (Local) DetectBase(wt string) string { return git.DetectBase(wt) }

func (Local) Files(c git.Comparison) ([]git.FileStatus, map[string]git.LineCount, error) {
	files, err := c.Files()
	if err != nil {
		return files, nil, err
	}
	return files, c.NumStat(), nil
}

func (Local) Diff(c git.Comparison, file string, untracked bool, original string) (string, error) {
	return c.Diff(file, untracked, original)
}

func (Local) OldFile(c git.Comparison, file string) (string, error) { return c.OldFile(file) }

func (Local) OldSource(c git.Comparison, file string) (string, error) { return c.OldSource(file) }

func (Local) FullNewFile(wt, file, diff string) (string, error) {
	return git.FullNewFileWithMarkers(wt, file, diff)
}

func (Local) ReadFile(wt, file string) (string, error) { return git.ReadWorktreeFile(wt, file) }

func (Local) Summary(wt string) (files, add, del int) {
	if fs, err := git.ChangedFiles(wt); err == nil {
		files = len(fs)
	}
	_, add, del = git.ShortStat(wt)
	return files, add, del
}

func (Local) Stamps(wt string, paths []string) map[string]string {
	out := make(map[string]string, len(paths))
	// Of the files in the worktree, not of what a link in it points at.
	root, err := os.OpenRoot(wt)
	if err != nil {
		return out
	}
	defer root.Close()
	for _, p := range paths {
		if fi, err := safefile.Lstat(root, filepath.FromSlash(p)); err == nil {
			out[p] = fmt.Sprintf("%d/%d", fi.ModTime().UnixNano(), fi.Size())
		}
	}
	return out
}

func (Local) GhAvailable() bool { return forges.Available() }

func (Local) CurrentPR(wt string) (forge.PR, bool, string) { return forges.CurrentPR(wt) }

func (Local) FailedRunLogs(wt string, checks []forge.Check, limit int) (string, error) {
	return forges.FailedRunLogs(wt, checks, limit)
}

func (Local) Notes(wt string) why.Index {
	recs, read := codereview.Latest(wt)
	var extra []why.Note
	for _, rec := range recs {
		extra = append(extra, codereview.Notes(rec)...)
	}
	return why.Load(wt).With(extra, read)
}

func (Local) Order(wt, branch string) order.Index { return order.Load(wt, branch) }

func (Local) Walkthrough(wt, branch string, files []string) (walkthrough.Walkthrough, bool, bool) {
	w, ok := walkthrough.Load(wt, branch)
	return w, ok, ok && walkthrough.Older(wt, w, files)
}

func (Local) WalkthroughPage(wt, branch string) ([]byte, bool, error) {
	w, ok := walkthrough.Load(wt, branch)
	if !ok {
		return nil, false, nil
	}
	page, err := walkthrough.Render(wt, w)
	return page, true, err
}

// projects are the worktrees' code as LoadProject last read it, the
// worktrees read last kept.
var projects struct {
	sync.Mutex
	byWt map[string]*loaded
	used []string // the worktrees, the one read last at the end
	next int      // the version the next new read gets
}

// projectsKept is how many worktrees' code is kept.
const projectsKept = 4

// loaded is a worktree's code as read; mu is held while it is used, as a
// project fills in what it reads as it goes.
type loaded struct {
	mu      sync.Mutex
	p       *analysis.Project
	version int
}

func (Local) LoadProject(wt string) int {
	p := analysis.LoadProject(wt)
	projects.Lock()
	defer projects.Unlock()
	if projects.byWt == nil {
		projects.byWt = map[string]*loaded{}
	}
	projects.used = append(slices.DeleteFunc(projects.used, func(w string) bool { return w == wt }), wt)
	for len(projects.used) > projectsKept {
		delete(projects.byWt, projects.used[0])
		projects.used = projects.used[1:]
	}
	// Same reads only what loading set, which Imports does not change, so
	// the project's own mu is not needed for it.
	if was := projects.byWt[wt]; was != nil && was.p.Same(p) {
		return was.version
	}
	projects.next++
	projects.byWt[wt] = &loaded{p: p, version: projects.next}
	return projects.next
}

// project is wt's code as LoadProject last read it, held for use (its mu
// to be let go), or nil.
func project(wt string) *loaded {
	projects.Lock()
	l := projects.byWt[wt]
	projects.Unlock()
	if l != nil {
		l.mu.Lock()
	}
	return l
}

func (Local) Imports(wt string, paths []string) map[string][]string {
	l := project(wt)
	if l == nil {
		return nil
	}
	defer l.mu.Unlock()
	if len(paths) == 0 {
		return nil
	}
	return l.p.Imports(paths)
}

// maxUses is how many of the lines that use a name Find gives, and
// maxRefText how much of each line, in runes.
const (
	maxUses    = 200
	maxRefText = 200
)

func (Local) Find(wt, file, name string) (analysis.Found, error) {
	lines, partial, err := git.Grep(wt, name)
	if err != nil {
		return analysis.Found{}, err
	}
	slices.SortStableFunc(lines, func(a, b git.Match) int {
		switch {
		case a.File == b.File:
			return 0
		case a.File == file:
			return -1
		case b.File == file:
			return 1
		}
		return 0
	})
	found := analysis.Found{Partial: partial}
	decls := 0
	for _, l := range lines {
		// git's words are of ASCII letters alone.
		if !analysis.HasWord(l.Text, name) {
			continue
		}
		r := analysis.Ref{File: l.File, Line: l.Line}
		if r.Decl, r.Local = analysis.Declares(l.File, l.Text, name); r.Decl {
			if decls++; decls > maxUses {
				found.Partial = true
				continue
			}
		} else if found.Uses++; found.Uses > maxUses {
			continue
		}
		r.Text = strings.TrimSpace(l.Text)
		if t := []rune(r.Text); len(t) > maxRefText {
			r.Text = string(t[:maxRefText]) + "…"
		}
		found.Refs = append(found.Refs, r)
	}
	return found, nil
}
