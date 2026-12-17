package git

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strconv"
	"time"

	"github.com/nerdr-dev/nerdr/internal/gitsafe"
	"github.com/nerdr-dev/nerdr/internal/proc"
)

// Match is a line of a file that a Grep found its word on.
type Match struct {
	File string // relative to the worktree's root
	Line int
	Text string
}

const (
	maxGrepBytes = 16 << 20
	grepTime     = 20 * time.Second
)

// Grep finds the lines of the worktree's files, tracked and new, ignored
// and binary ones left out, that have word on them as a word of its own.
// partial is set when there were more than it reads, or it took too long.
func Grep(worktreePath, word string) (found []Match, partial bool, err error) {
	return grepLimited(worktreePath, word, maxGrepBytes)
}

func grepLimited(worktreePath, word string, limit int) (found []Match, partial bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), grepTime)
	defer cancel()
	// What the user's grep.* settings could change of the output is said.
	cmd := gitsafe.CommandContext(ctx, worktreePath, "grep", "--untracked", "--no-recurse-submodules",
		"-I", "-n", "-z", "-w", "-F", "--full-name", "--no-color", "--no-column", "--no-heading", "--no-break",
		"--no-textconv", "-e", word)
	out := &cappedBuffer{limit: limit}
	cmd.Stdout = out
	err = proc.Run(cmd)
	var exit *exec.ExitError
	switch {
	case out.full, ctx.Err() != nil:
		partial = true
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return nil, false, nil // found nothing
	case err != nil:
		return nil, false, err
	}
	return parseGrep(out.buf.Bytes()), partial, nil
}

// parseGrep reads `git grep -n -z`: the file, the line's number and its
// text, the first two ended by NUL and the last by a line end. One cut
// short is left out.
func parseGrep(out []byte) []Match {
	var found []Match
	for {
		file, rest, ok := bytes.Cut(out, []byte{0})
		if !ok {
			return found
		}
		num, rest, ok := bytes.Cut(rest, []byte{0})
		if !ok {
			return found
		}
		text, rest, ok := bytes.Cut(rest, []byte{'\n'})
		if !ok {
			return found
		}
		if n, err := strconv.Atoi(string(num)); err == nil {
			found = append(found, Match{File: string(file), Line: n, Text: string(bytes.TrimSuffix(text, []byte{'\r'}))})
		}
		out = rest
	}
}

var errFull = errors.New("more output than is read")

// cappedBuffer keeps what is written to it up to limit bytes, and then
// fails, which ends the program writing. The buffer is not embedded: its
// ReadFrom would be used in place of Write, with no limit.
type cappedBuffer struct {
	buf   bytes.Buffer
	limit int
	full  bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.buf.Len(); len(p) > room {
		b.full = true
		n, _ := b.buf.Write(p[:room])
		return n, errFull
	}
	return b.buf.Write(p)
}
