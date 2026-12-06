// Package tabprocs finds the processes a nerdr tab's programs started, by
// the NERDR_TAB they run with, and stops them: the agents', the
// terminals', and what those left running in the background, as a dev
// server started in a session of its own, which outlives the program
// that started it.
package tabprocs

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"time"
)

// Mark is what tells NERDR_TAB value key, kept in its place: the value is
// an agent's secret, which nerdr keeps nowhere.
func Mark(key string) string {
	sum := sha256.Sum256([]byte("nerdr-tab:" + key))
	return hex.EncodeToString(sum[:16])
}

// Proc is a process found.
type Proc struct {
	Pid  int
	PPid int
	// Start is when it started, as spawn.ProcInfo has it: what tells it
	// from another given its pid once it has ended.
	Start uint64
	// Key is the NERDR_TAB in its environment, "" when none.
	Key string
	// Args is its command line, as the program set it: its own to say.
	Args string
	// Detached is set on one with no terminal: started in a session of its
	// own, or by a program that has since ended, it is in no pane.
	Detached bool
}

// Find is the processes that run with a NERDR_TAB value whose Mark is one
// of marks, those a tab's programs have run with, but this one and those
// it runs in.
func Find(marks map[string]bool) []Proc {
	all := list()
	ppid := make(map[int]int, len(all))
	for _, p := range all {
		ppid[p.Pid] = p.PPid
	}
	mine := map[int]bool{}
	for pid := os.Getpid(); pid > 1 && !mine[pid]; pid = ppid[pid] {
		mine[pid] = true
	}
	var out []Proc
	for _, p := range all {
		if p.Key != "" && marks[Mark(p.Key)] && !mine[p.Pid] {
			out = append(out, p)
		}
	}
	return out
}

// StopAll stops the processes of marks (see Find and Stop), looking again
// after each time, as one may have started another as it ended, up to
// tries times. It returns those still there.
func StopAll(marks map[string]bool, grace time.Duration, tries int) []Proc {
	var ps []Proc
	for range tries {
		if ps = Find(marks); len(ps) == 0 {
			return nil
		}
		Stop(ps, grace)
	}
	return Find(marks)
}

// Stop ends ps: SIGTERM, then SIGKILL to those still there after grace.
// Each is signalled only while it is the process found, not another that
// has its pid since (see handle).
func Stop(ps []Proc, grace time.Duration) {
	var left []handle
	for _, p := range ps {
		if h, ok := open(p); ok {
			if h.term() {
				left = append(left, h)
			} else {
				h.close()
			}
		}
	}
	deadline := time.Now().Add(grace)
	for len(left) > 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		still := left[:0]
		for _, h := range left {
			if h.alive() {
				still = append(still, h)
			} else {
				h.close()
			}
		}
		left = still
	}
	for _, h := range left {
		h.kill()
		h.close()
	}
}
