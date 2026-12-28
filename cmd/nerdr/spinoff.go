package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nerdr-dev/nerdr/internal/hooks"
	"github.com/nerdr-dev/nerdr/internal/spinoff"
	"github.com/nerdr-dev/nerdr/internal/workspace"
)

// spinoffUsage is written for the agent, as whyUsage is.
const spinoffUsage = `usage: nerdr spinoff FILE                  (or - to read the plan from stdin)
       nerdr spinoff --prompt PART FILE    (or - to read the prompt from stdin)

Hands parts of your work to new nerdr tabs, one tab and branch per part.
Only when the user asks for it. The plan is JSON:

  {"parts": [
    {"branch":  "fix/parser-nil",
     "summary": "a few lines for the user: what this part is",
     "commits": ["a1b2c3d"],
     "repos":   ["api"]}
  ]}

  branch   the branch name you propose; the user may change it
  summary  shown to the user when they make the tab; under 600 bytes
  commits  optional: commits in your branch with this part's work and
           nothing else, oldest or newest first; the user chooses whether
           the new branch starts with them (nerdr cherry-picks them onto a
           branch from main) or writes it anew. Leave it out for a part
           with no code yet
  repos    optional: the repositories this part changes. In a tab with
           several (a folder each in yours), the folders of those it
           changes; or, when the user asks for another repository, its
           name, which your commits cannot go to: say in the prompt what
           was done and where. The user picks in the end. Left out, the
           new tab has those the commits are in, or all of the tab's
  prompt   optional here: what the new agent is given, which knows
           nothing of your conversation. nerdr adds a note after it saying
           which tab it came from and whether your commits are already on
           its branch

Send the plan without the prompts first: nerdr asks the user about the
first part at once, and prints the id it gave each part. Then write each
part's prompt and send it with --prompt and that id, as the command it
prints; the user goes through the parts meanwhile, and the agent of a tab
made waits for its prompt. Send every part's prompt, even for a part the
user may skip.

The plan is checked first — branch names, and that no branch stands in
their way (git can have no deps/… beside a branch deps, nor a beside
a/b), empty fields, that the commits exist — and a refused plan is not sent: fix what the message says and send
it again. Sent, nerdr asks the user about each part in turn and then tells
you, as a new message, which tabs were made and which parts were skipped.
`

// runSpinoff is the "spinoff" subcommand: it checks the plan while the
// agent can still fix it, and sends it to the nerdr the agent runs in.
func runSpinoff(args []string) int {
	if len(args) == 3 && args[0] == "--prompt" {
		return runSpinoffPrompt(args[1], args[2])
	}
	if len(args) != 1 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(os.Stderr, spinoffUsage)
		return 2
	}
	var data []byte
	var err error
	if args[0] == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(args[0])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "nerdr spinoff:", err)
		return 1
	}
	plan, err := spinoff.Parse(data, workspace.ValidBranch)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerdr spinoff: %v\n\n%s", err, spinoffUsage)
		return 2
	}
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "nerdr spinoff:", err)
		return 1
	}
	if err := resolveCommits(cwd, plan.Parts); err != nil {
		fmt.Fprintln(os.Stderr, "nerdr spinoff:", err)
		return 2
	}
	notes, err := branchClashes(cwd, plan.Parts)
	if err != nil {
		fmt.Fprintln(os.Stderr, "nerdr spinoff:", err)
		return 2
	}

	tab, sock, ok := tabSocket("nerdr spinoff", "not running in a nerdr tab, so there is no nerdr to make the tabs")
	if !ok {
		return 1
	}
	answer, err := request(sock, hooks.Spinoff, map[string]any{"pane_id": tab, "parts": plan.Parts})
	if err != nil {
		fmt.Fprintln(os.Stderr, "nerdr spinoff:", err)
		return 1
	}
	// The id nerdr gave each part taken, a line each: "id\tbranch"; a line
	// with no tab is a note.
	ids := map[string]string{}
	for _, line := range strings.Split(answer, "\n") {
		if id, branch, ok := strings.Cut(line, "\t"); ok {
			ids[branch] = id
		} else if line != "" {
			notes = append(notes, line)
		}
	}
	parts := "1 part"
	if n := len(plan.Parts); n != 1 {
		parts = fmt.Sprintf("%d parts", n)
	}
	fmt.Printf("sent %s to nerdr. The user names each branch and makes the tabs;\n"+
		"you get a message saying what became of each part once they are through.\n"+
		"Until then, leave those parts alone.\n", parts)
	for _, n := range notes {
		fmt.Printf("\nNote: %s.\n", n)
	}
	if cmds := promptCommands(plan.Parts, ids); cmds != "" {
		fmt.Printf("\nThe user is making the tabs now, and each new agent waits for its prompt: write each\n"+
			"part's prompt and send it at once, one command each, before you do anything else:\n\n%s", cmds)
	}
	return 0
}

// resolveCommits replaces each part's commits with their full ids, from the
// repository the agent stands in, or, in a tab with several repositories,
// from the one under it that has the commit.
func resolveCommits(cwd string, parts []spinoff.Part) error {
	dirs := []string{cwd}
	if entries, err := os.ReadDir(cwd); err == nil {
		for _, e := range entries {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				dirs = append(dirs, filepath.Join(cwd, e.Name()))
			}
		}
	}
	var errs []string
	for i := range parts {
		for j, c := range parts[i].Commits {
			full := ""
			for _, d := range dirs {
				if id, err := workspace.ResolveCommit(d, c); err == nil {
					full = id
					break
				}
			}
			if full == "" {
				errs = append(errs, fmt.Sprintf("%s: %s is not a commit in this worktree", parts[i].Branch, c))
				continue
			}
			parts[i].Commits[j] = full
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "\n"))
	}
	return nil
}

// branchClashes refuses the parts whose branch could not be made in the
// repositories of the tab's they are for, for a local branch of another
// name in its way (see workspace.BranchClash), or another part's in the
// same one: the agent can name it anew at once, where the user, asked to
// make the tab, may not see why git will not. One of origin's in the way,
// as last fetched here, is only noted: it may be gone from origin since,
// and nerdr asks origin when the tab is made.
func branchClashes(cwd string, parts []spinoff.Part) (notes []string, err error) {
	repos := tabRepos(cwd)
	var errs []string
	claimed := map[string][]string{} // branches of the parts before, by repository
	for _, pt := range parts {
		in := partRepos(repos, pt)
		// The repositories it names that are none of the tab's are
		// another's, not looked at here, but two parts named for the same
		// one clash there as in the tab's.
		for _, n := range pt.Repos {
			n = strings.TrimSpace(n)
			if !slices.ContainsFunc(repos, func(d string) bool { return n == filepath.Base(d) || n == mainRepoName(d) }) {
				in = append(in, "repo:"+n)
			}
		}
		for _, d := range in {
			name, other := strings.CutPrefix(d, "repo:")
			where := ""
			switch {
			case other:
				where = " in " + name
			case len(repos) > 1:
				where = " in " + filepath.Base(d)
			}
			if !other {
				if err := workspace.BranchClash(d, pt.Branch); err != nil {
					errs = append(errs, fmt.Sprintf("%s: branch%s: %v", pt.Branch, where, err))
					break
				}
			}
			if i := slices.IndexFunc(claimed[d], func(b string) bool {
				return strings.HasPrefix(pt.Branch, b+"/") || strings.HasPrefix(b, pt.Branch+"/")
			}); i >= 0 {
				errs = append(errs, fmt.Sprintf("%s: branch%s: an earlier part's is %s, and git cannot have both a branch and one under it of the same name; pick another name", pt.Branch, where, claimed[d][i]))
				break
			}
			claimed[d] = append(claimed[d], pt.Branch)
			if other {
				continue
			}
			if err := workspace.OriginBranchClash(d, pt.Branch); err != nil {
				notes = append(notes, fmt.Sprintf("%s%s: %v, as last fetched here; unless it is gone from origin, the tab cannot be made", pt.Branch, where, err))
			}
		}
	}
	if len(errs) > 0 {
		return notes, fmt.Errorf("%s", strings.Join(errs, "\n"))
	}
	return notes, nil
}

// tabRepos are the repositories of the tab the agent runs in: its
// worktrees, as nerdr gave them the agent in NERDR_WORKTREES, wherever the
// agent stands; without, cwd's, or in a tab with several, those in the
// folders under it.
func tabRepos(cwd string) []string {
	var wts []string
	if err := json.Unmarshal([]byte(os.Getenv("NERDR_WORKTREES")), &wts); err == nil && len(wts) > 0 {
		return wts
	}
	if _, err := os.Lstat(filepath.Join(cwd, ".git")); err == nil {
		return []string{cwd}
	}
	var out []string
	if entries, err := os.ReadDir(cwd); err == nil {
		for _, e := range entries {
			d := filepath.Join(cwd, e.Name())
			if _, err := os.Lstat(filepath.Join(d, ".git")); e.IsDir() && err == nil {
				out = append(out, d)
			}
		}
	}
	if len(out) == 0 {
		return []string{cwd} // below a worktree's top, say
	}
	return out
}

// partRepos are those of repos part pt is to be made in, as nerdr picks
// them at first (see core.SpinoffRepos): those it names, by folder or the
// repository's own name, none when it names only others; else, in a tab
// with several, those its commits are in; else all.
func partRepos(repos []string, pt spinoff.Part) []string {
	if len(pt.Repos) > 0 {
		var out []string
		for _, d := range repos {
			if slices.ContainsFunc(pt.Repos, func(n string) bool {
				n = strings.TrimSpace(n)
				return n == filepath.Base(d) || n == mainRepoName(d)
			}) {
				out = append(out, d)
			}
		}
		return out
	}
	if len(repos) > 1 && len(pt.Commits) > 0 {
		var out []string
		for _, d := range repos {
			if slices.ContainsFunc(pt.Commits, func(c string) bool {
				_, err := workspace.ResolveCommit(d, c)
				return err == nil
			}) {
				out = append(out, d)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return repos
}

// mainRepoName is the name of the repository worktree d is of: its main
// checkout's folder. "" when git cannot say.
func mainRepoName(d string) string {
	out, err := exec.Command("git", "-C", d, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		return ""
	}
	common := filepath.Clean(strings.TrimSpace(string(out)))
	if filepath.Base(common) == ".git" {
		return filepath.Base(filepath.Dir(common))
	}
	return strings.TrimSuffix(filepath.Base(common), ".git")
}

// promptCommands are the commands that send the prompts of parts sent
// without one, by the ids nerdr gave them (by branch), the prompt to be
// written in place of the … line; "" when none is to come.
func promptCommands(parts []spinoff.Part, ids map[string]string) string {
	var b strings.Builder
	for _, pt := range parts {
		if id := ids[pt.Branch]; pt.Prompt == "" && id != "" {
			// The heredoc's end at the start of its line, as the shell
			// wants it.
			fmt.Fprintf(&b, "%s:\n\"${NERDR_BIN:-nerdr}\" spinoff --prompt %s - <<'PROMPT'\n…\nPROMPT\n\n", pt.Branch, id)
		}
	}
	return b.String()
}

// runSpinoffPrompt is "spinoff --prompt PART FILE": the prompt, read
// from FILE or stdin, of the part nerdr gave the id PART.
func runSpinoffPrompt(part, file string) int {
	var data []byte
	var err error
	if file == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(file)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "nerdr spinoff:", err)
		return 1
	}
	prompt := strings.TrimSpace(string(data))
	switch err := spinoff.CheckPrompt(prompt); {
	case prompt == "":
		fmt.Fprintln(os.Stderr, "nerdr spinoff: the prompt is empty")
		return 2
	case err != nil:
		fmt.Fprintln(os.Stderr, "nerdr spinoff:", err)
		return 2
	}
	tab, sock, ok := tabSocket("nerdr spinoff", "not running in a nerdr tab, so there is no nerdr to make the tabs")
	if !ok {
		return 1
	}
	answer, err := request(sock, hooks.SpinoffPrompt, map[string]any{"pane_id": tab, "part": part, "text": prompt})
	if err != nil {
		fmt.Fprintln(os.Stderr, "nerdr spinoff:", err)
		return 1
	}
	fmt.Println(answer)
	return 0
}
