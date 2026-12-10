package forge

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nerdr-dev/nerdr/internal/gitsafe"
	"github.com/nerdr-dev/nerdr/internal/proc"
)

// Recheck works out again, with git alone, whether st, a PR the service
// found for the branch checked out in dir, is the branch's, and how many
// commits the branch has after it, for a branch that moved since the
// service was asked.
func Recheck(dir string, st Status) (Status, bool) {
	st.After = 0
	if st.State != "OPEN" {
		HaveHead(dir, st.HeadOID, st.Kind.HeadRef(st.Number))
	}
	if OwnPR(dir, st.State, st.HeadOID) {
		return st, true
	}
	if st.After = CommitsAfter(dir, st.HeadOID, st.Base); st.After == 0 {
		return Status{}, false
	}
	return st, true
}

// OwnPR reports whether a PR that the service found by the name of the
// branch checked out in dir is this branch's. The service also finds a
// merged or closed PR from an earlier branch of the same name, deleted
// since, and a new branch from main must not show as merged for it. A
// finished PR is this branch's only when the branch has nothing the PR
// did not: HEAD is its head commit, or behind it. An open PR is always
// the branch's.
func OwnPR(dir, state, head string) bool {
	if state == "OPEN" {
		return true
	}
	if head == "" {
		return false
	}
	return isAncestor(dir, "HEAD", head)
}

// CommitsAfter is, for a finished PR that OwnPR turned down, how many
// commits the branch checked out in dir has on top of the PR's head that
// base has not got: the branch went on after the PR was merged or closed.
// It is 0 when the branch did not, or it cannot be told: git does not
// know the head or base. The head has to be on HEAD's first-parent line,
// which a branch that went on from it keeps when it merges base in. A
// merge commit puts the head into base too, and so into every branch
// made from base since, the new branch of the same name among them; but
// in those it is the merge commit's second parent, off that line. Squash
// and rebase merges leave it out of base altogether.
func CommitsAfter(dir, head, base string) int {
	if head == "" || base == "" {
		return 0
	}
	var bases []string
	for _, ref := range []string{"refs/remotes/origin/" + base, "refs/heads/" + base} {
		if proc.Run(gitsafe.Command(dir, "rev-parse", "--verify", "--quiet", ref+"^{commit}")) == nil {
			bases = append(bases, "^"+ref)
		}
	}
	if len(bases) == 0 {
		return 0
	}
	line, err := revCount(dir, "--first-parent", "HEAD", "^"+head+"^{commit}")
	if err != nil || line == 0 || revParse(dir, "HEAD~"+strconv.Itoa(line)) != revParse(dir, head+"^{commit}") {
		return 0
	}
	n, err := revCount(dir, append([]string{"HEAD", "^" + head + "^{commit}"}, bases...)...)
	if err != nil {
		return 0
	}
	return n
}

// FetchHead fetches ref, where the service keeps a pull request's head,
// from origin into the repository dir is in, without a ref of its own:
// for the commit alone. core sets it; nil, nothing is fetched.
var FetchHead func(dir, ref string) error

// fetchAgain is how long a head that could not be fetched is not asked
// for again: Recheck runs at every look at a tab, and a fetch that fails,
// offline or from a fork's origin without the PR, would fail as often.
const fetchAgain = 10 * time.Minute

var fetches = struct {
	sync.Mutex
	failed  map[string]time.Time
	running map[string]chan struct{}
}{failed: map[string]time.Time{}, running: map[string]chan struct{}{}}

// HaveHead makes sure git has head, a finished pull request's last head,
// in the repository dir is in, fetching it from ref when it has not, so
// OwnPR and CommitsAfter can tell where the branch stands from it. git
// has not got it when the head was made on the service — "Update branch"
// merging the base into the PR's branch — and never pulled: the branch is
// often deleted on the service once the PR is merged, so only the PR's
// ref has it still. A second call for the same head while one fetches it
// waits for that fetch rather than starting its own.
func HaveHead(dir, head, ref string) {
	if head == "" || ref == "" || FetchHead == nil || hasCommit(dir, head) {
		return
	}
	key := dir + "\x00" + ref + "\x00" + head
	fetches.Lock()
	if wait, ok := fetches.running[key]; ok {
		fetches.Unlock()
		<-wait
		return
	}
	if at, ok := fetches.failed[key]; ok && time.Since(at) < fetchAgain {
		fetches.Unlock()
		return
	}
	done := make(chan struct{})
	fetches.running[key] = done
	fetches.Unlock()

	// A fetch that ended between the look above and the lock may have
	// brought the head already.
	ok := hasCommit(dir, head) || FetchHead(dir, ref) == nil && hasCommit(dir, head)

	fetches.Lock()
	delete(fetches.running, key)
	if ok {
		delete(fetches.failed, key)
	} else {
		fetches.failed[key] = time.Now()
	}
	fetches.Unlock()
	close(done)
}

// hasCommit says whether git has commit c in the repository dir is in,
// looking only here. In a partial clone git would fetch an object it has
// not got from the promisor remote, behind every look at a tab and around
// the way nerdr fetches from origin: GIT_NO_LAZY_FETCH (git 2.44 on)
// stops that. An older git cannot be stopped, and there a partial clone's
// commit is taken as here: nothing is fetched for it, as before HaveHead.
func hasCommit(dir, c string) bool {
	if !hasNoLazyFetch() && partialClone(dir) {
		return true
	}
	cmd := gitsafe.Command(dir, "cat-file", "-e", c+"^{commit}")
	cmd.Env = append(cmd.Env, "GIT_NO_LAZY_FETCH=1")
	return proc.Run(cmd) == nil
}

// partialClone says whether the repository dir is in is a partial clone,
// one that git fetches missing objects into when they are asked for.
// It is taken as one when extensions.partialClone, or a remote's promisor
// or partialCloneFilter, is set at all, to any value: git reads more than
// "true" as true, and knows a promisor remote by its filter alone. Taking
// one too many only keeps a fetch from being started, as before HaveHead.
func partialClone(dir string) bool {
	out, err := proc.Output(gitsafe.Command(dir, "config", "--get-regexp",
		`^(extensions\.partialclone|remote\..*\.(promisor|partialclonefilter))$`))
	return err == nil && strings.TrimSpace(string(out)) != ""
}

// hasNoLazyFetch says whether git heeds GIT_NO_LAZY_FETCH, which came
// with git 2.44.
var hasNoLazyFetch = sync.OnceValue(func() bool {
	out, err := proc.Output(proc.Detach(exec.Command("git", "version")))
	if err != nil {
		return false
	}
	var major, minor int
	if n, _ := fmt.Sscanf(string(out), "git version %d.%d", &major, &minor); n != 2 {
		return false
	}
	return major > 2 || major == 2 && minor >= 44
})

// Commits is "1 commit" or "n commits".
func Commits(n int) string {
	if n == 1 {
		return "1 commit"
	}
	return strconv.Itoa(n) + " commits"
}

// Unowned is what is said of a PR that OwnPR turned down for the branch
// checked out in dir: that it is finished, and the branch went on after
// it, or that it is an earlier branch's of the same name.
func Unowned(dir string, pr PR) string {
	word := pr.Kind.PRWord()
	if n := CommitsAfter(dir, pr.Head, pr.Base); n > 0 {
		return "no open " + word + " for this branch; " + pr.Ref() + " is " +
			strings.ToLower(pr.State) + ", and the branch has " + Commits(n) + " after it"
	}
	return "no " + word + " for this branch; " + pr.Ref() + " is from an earlier branch of the same name"
}

// revCount is how many commits git rev-list lists for args.
func revCount(dir string, args ...string) (int, error) {
	out, err := proc.Output(gitsafe.Command(dir, append([]string{"rev-list", "--count"}, args...)...))
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}

// revParse is the commit rev names, "" when git does not know it.
func revParse(dir, rev string) string {
	out, err := proc.Output(gitsafe.Command(dir, "rev-parse", "--verify", "--quiet", rev))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// isAncestor says whether commit a is in b's history, a itself included.
func isAncestor(dir, a, b string) bool {
	return proc.Run(gitsafe.Command(dir, "merge-base", "--is-ancestor", a, b)) == nil
}
