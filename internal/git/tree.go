package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/nerdr-dev/nerdr/internal/denied"
	"github.com/nerdr-dev/nerdr/internal/gitsafe"
	"github.com/nerdr-dev/nerdr/internal/proc"
	"github.com/nerdr-dev/nerdr/internal/statedir"
)

// WorkTree is the id of the tree git would commit if everything in the
// worktree were added, new files too: the same work gives the same id,
// committed or not. The worktree's own index is left alone; a copy of it
// is used, so files git already knows are not read again.
func WorkTree(worktreePath string) (string, error) {
	out, err := proc.Output(gitsafe.Command(worktreePath, "rev-parse", "--path-format=absolute", "--git-path", "index"))
	if err != nil {
		return "", err
	}
	tmp, err := statedir.MkdirTemp("nerdr-index-")
	if denied.Err(err) != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	name := filepath.Join(tmp, "index")
	if err := CopyIndex(strings.TrimSpace(string(out)), name); err != nil {
		return "", err
	}
	index := "GIT_INDEX_FILE=" + filepath.Clean(name)
	if err := AddAll(context.Background(), worktreePath, index); err != nil {
		return "", err
	}
	write := gitsafe.Command(worktreePath, "write-tree")
	write.Env = append(write.Env, index)
	tree, err := proc.Output(write)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(tree)), nil
}

// TreeOf is the id of the tree of commit ref, or "" when there is none.
func TreeOf(worktreePath, ref string) string {
	out, err := proc.Output(gitsafe.Command(worktreePath, "rev-parse", "--verify", "-q", "--end-of-options", ref+"^{tree}"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// AddAll is `git add -A` of the whole worktree, with env added to git's
// (GIT_INDEX_FILE, for one), but for the submodules: each gitlink in the
// index is left as it is.
//
// To learn whether a gitlink's folder has changes of its own, git add runs
// `git status` inside it, with that folder's own .git and config. An agent
// can make any folder of its worktree a repository of its own, with a
// filter driver for every file in its config, and put it in the index as
// a gitlink; the status would run the filter, as the user. git add has no
// option to skip that, nor heeds diff.ignoreSubmodules, so the gitlinks are
// kept out with exclude pathspecs. They are read from the same index file
// the add then works on, so env should name a copy of the index nerdr made
// (as WorkTree and StageAll do): one the agent could change in between
// could gain a gitlink after it was read. Listing the index runs nothing
// in the gitlinks' folders.
//
// A submodule moved to another commit is therefore not staged; nor is one
// removed from the work tree. A folder with a .git of its own that is not
// yet in the index is added as a gitlink, which runs nothing in it either.
func AddAll(ctx context.Context, worktreePath string, env ...string) error {
	ls := gitsafe.CommandContext(ctx, worktreePath, "ls-files", "--stage", "--full-name", "-z")
	ls.Env = append(ls.Env, env...)
	var stderr bytes.Buffer
	ls.Stderr = &stderr
	out, err := proc.Output(ls)
	if err != nil {
		return gitError("ls-files", &stderr, err)
	}
	var spec bytes.Buffer
	spec.WriteString(":/\x00")
	for _, entry := range strings.Split(string(out), "\x00") {
		// "<mode> <object> <stage>\t<path>"
		meta, path, ok := strings.Cut(entry, "\t")
		if ok && strings.HasPrefix(meta, "160000 ") {
			spec.WriteString(":(exclude,top,literal)" + path + "\x00")
		}
	}
	// From stdin rather than as arguments: a repository may have more
	// submodules than a command line holds.
	add := gitsafe.CommandContext(ctx, worktreePath, "add", "-A", "--pathspec-from-file=-", "--pathspec-file-nul")
	add.Env = append(add.Env, env...)
	add.Stdin = &spec
	stderr.Reset()
	add.Stderr = &stderr
	if err := proc.Run(add); err != nil {
		return gitError("add", &stderr, err)
	}
	return nil
}

// gitError is err of git's subcommand op, with the last line git wrote to
// stderr: why it failed, which "exit status 128" does not say.
func gitError(op string, stderr *bytes.Buffer, err error) error {
	lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		return errors.New("git " + op + ": " + last)
	}
	return errors.New("git " + op + ": " + err.Error())
}

// StageAll stages every change in the worktree, new files too, in its own
// index, as `git add -A` would, by way of AddAll. The add is made on a
// copy of the index in a folder of nerdr's, so the gitlinks left out are
// those of the index added to, and the copy then replaces the worktree's
// index the way git replaces it: written to index.lock, which fails if
// another git holds it, and renamed over.
func StageAll(ctx context.Context, worktreePath string) error {
	out, err := proc.Output(gitsafe.CommandContext(ctx, worktreePath, "rev-parse", "--path-format=absolute", "--git-path", "index"))
	if err != nil {
		return err
	}
	real := strings.TrimSpace(string(out))
	tmp, err := statedir.MkdirTemp("nerdr-index-")
	if denied.Err(err) != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	copied := filepath.Join(tmp, "index")
	if err := CopyIndex(real, copied); err != nil {
		return err
	}
	if err := AddAll(ctx, worktreePath, "GIT_INDEX_FILE="+copied); err != nil {
		return err
	}
	data, stat, err := readIndex(copied)
	if err != nil {
		return err
	}
	lock := real + ".lock"
	f, err := os.OpenFile(lock, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return errors.New("the index is locked by another git (" + lock + ")")
		}
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chtimes(lock, stat.ModTime(), stat.ModTime())
	}
	if err == nil {
		err = os.Rename(lock, real)
	}
	if err != nil {
		os.Remove(lock)
	}
	return err
}

// maxIndexSize allows large indexes (roughly a million ordinary entries),
// while bounding memory consumed by an agent-controlled index. Larger
// repositories must reduce their index size before snapshotting or staging.
const maxIndexSize int64 = 128 << 20

// readIndex obtains bytes and their timestamp from the same open file, even
// if another Git process replaces the index in the meantime.
func readIndex(path string) ([]byte, os.FileInfo, error) {
	// Nonblocking open prevents an agent's FIFO from hanging before Stat.
	// NOFOLLOW rejects a symlink at the index itself without a check/open race.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !stat.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("index %q is not a regular file", path)
	}
	if stat.Size() > maxIndexSize {
		return nil, nil, fmt.Errorf("index %q exceeds the %d-byte limit", path, maxIndexSize)
	}
	data, err := readIndexData(f, maxIndexSize)
	return data, stat, err
}

func readIndexData(r io.Reader, limit int64) ([]byte, error) {
	// Stat is only an early rejection: the file can grow after it was checked.
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("index exceeds the %d-byte limit", limit)
	}
	return data, nil
}

// CopyIndex copies a regular, bounded Git index to dst, preserving its
// timestamp. A missing or empty index leaves dst absent; dst must not exist.
// Git uses the index mtime to detect racy-clean entries: cached file stats
// matching the index's timestamp still need their content checked. Giving a
// copy a newer timestamp can silently hide same-size edits. Preserve it on
// every copy, including StageAll's final replacement of the real index.
func CopyIndex(src, dst string) error {
	data, stat, err := readIndex(src)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	// Git creates a missing index but rejects an empty one.
	if len(data) == 0 {
		return nil
	}
	if err := os.WriteFile(dst, data, 0o600); err != nil {
		return err
	}
	return os.Chtimes(dst, stat.ModTime(), stat.ModTime())
}

// ChangedBetween is the paths that differ between trees from and to, as
// WorkTree gives them, in the worktree at worktreePath: what changed in it
// between two looks at it.
func ChangedBetween(worktreePath, from, to string) ([]string, error) {
	out, err := proc.Output(gitsafe.Command(worktreePath, "diff-tree", "-r", "--name-only", "--no-renames", "-z", "--end-of-options", from, to))
	if err != nil {
		return nil, err
	}
	var files []string
	for _, f := range strings.Split(string(out), "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	return files, nil
}
