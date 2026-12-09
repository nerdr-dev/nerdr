package term

import (
	"io"
	"strings"
	"time"
)

// OSC 7501 is the program status protocol: an agent says what it is doing,
// as ESC ] 7501 ; state=working : app=copilot ST, with state one of
// working, blocked, idle, done, error or clear (it no longer says), and
// with blocked a kind, permission or question. Copilot sends it unasked;
// claude asks first, with ESC ] 7501 ; ? ST, and sends it only once the
// terminal has answered with what it understands (statusReply). A status
// for one of the program's children, with an id, is not the program's own
// and is left out, as herdr does.
const (
	statusQuery = "7501;?"
	statusReply = "\x1b]7501;?:states=idle,working,done,blocked,error:kinds=permission,question,auth"
)

// statusMax is the longest status taken, as herdr: a longer one is dropped.
const statusMax = 4096

// parseStatus is the state an OSC 7501 report, data without "7501;", says,
// "" for clear, and whether it is a report of the program's own state.
func parseStatus(data string) (string, bool) {
	if len(data) > statusMax {
		return "", false
	}
	state, ok := "", false
	for _, pair := range strings.Split(data, ":") {
		key, value, found := strings.Cut(pair, "=")
		if !found {
			continue
		}
		switch key, value = strings.TrimSpace(key), strings.TrimSpace(value); key {
		case "id":
			if value != "" {
				return "", false
			}
		case "state":
			state, ok = value, true
		}
	}
	switch state {
	case "working", "blocked", "idle", "done", "error":
		return state, ok
	case "clear":
		return "", ok
	}
	return "", false
}

// onStatus is the emulator's handler of OSC 7501: a query is answered, in
// its place among the other replies, ending as it did; a report is kept for
// Snapshot. s.mu is held, as the emulator runs within feed.
func (s *Screen) onStatus(data []byte) bool {
	if string(data) == statusQuery {
		bel := false
		if len(s.osc.queries) > 0 {
			bel, s.osc.queries = s.osc.queries[0], s.osc.queries[1:]
		}
		end := "\x1b\\"
		if bel {
			end = "\x07"
		}
		_, _ = io.WriteString(s.emu.InputPipe(), statusReply+end)
		return true
	}
	if state, ok := parseStatus(strings.TrimPrefix(string(data), "7501;")); ok {
		s.status, s.statusAt = state, time.Now()
	}
	return true
}
