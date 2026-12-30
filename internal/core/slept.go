package core

import (
	"encoding/json"
	"time"

	"github.com/nerdr-dev/nerdr/internal/attach"
)

// A machine that sleeps leaves its connections over the network open, and
// often dead: ssh takes the better part of a minute to see it, and what
// waits for core (Run), the TUI with it, waits meanwhile. So the client
// sees by itself that its machine slept, and asks each core on another
// machine for a sign of life. One that gives none in AnswerWait is quiet:
// nothing waits for it, and the client connects anew, the old connection
// left open, for it may come to life first.

// sleptEvery is how often a connection looks whether the machine slept,
// and sleptLeast the least sleep that counts: less is the clock set right.
const (
	sleptEvery = 500 * time.Millisecond
	sleptLeast = 2 * time.Second
)

// AnswerWait is how long a core has to give a sign of life once the
// client's machine has slept.
var AnswerWait = time.Second

// CoreAnswerMsg tells the client that core has gone quiet or answers
// again: Quiet and Answers say which, as it is by the time they are asked.
type CoreAnswerMsg struct{}

// slept is how long the machine slept between two times read from the
// clock: the wall clock goes on in a sleep, the monotonic one does not.
func slept(from, to time.Time) time.Duration {
	return asleep(to.Round(0).Sub(from.Round(0)), to.Sub(from))
}

// asleep is how much of wall, the time gone by, the machine was not awake,
// awake being the time it was; 0 when that is less than sleptLeast.
func asleep(wall, awake time.Duration) time.Duration {
	if d := wall - awake; d >= sleptLeast {
		return d
	}
	return 0
}

// watchSleep asks core for a sign of life over conn each time the machine
// has slept, until conn closes.
func (cc *CoreConn) watchSleep(gen int, conn *attach.Conn) {
	tick := time.NewTicker(sleptEvery)
	defer tick.Stop()
	last := time.Now()
	for {
		select {
		case <-conn.Done():
			return
		case <-tick.C:
		}
		now := time.Now()
		woke := slept(last, now) > 0
		last = now
		if woke {
			Debugf("core: the machine slept: asking for a sign of life")
			cc.checkAnswer(gen, conn)
		}
	}
}

// CheckAnswer asks core for a sign of life, as after a sleep, and waits
// AnswerWait at most.
func (cc *CoreConn) CheckAnswer() {
	cc.mu.Lock()
	gen, conn := cc.gen, cc.conn
	cc.mu.Unlock()
	cc.checkAnswer(gen, conn)
}

// checkAnswer asks core, over conn, the connection of gen, for a sign of
// life, and has it be quiet when none comes in AnswerWait.
func (cc *CoreConn) checkAnswer(gen int, conn *attach.Conn) {
	b, err := cc.encode(noRequest{})
	if err != nil {
		return
	}
	cc.mu.Lock()
	if gen != cc.gen {
		cc.mu.Unlock()
		return
	}
	id := cc.ask(b)
	if id != 0 {
		cc.probe = id
	}
	cc.mu.Unlock()
	if id == 0 {
		return
	}
	select {
	case <-conn.Done():
		return
	case <-time.After(AnswerWait):
	}
	cc.mu.Lock()
	quiet := gen == cc.gen && cc.probe != 0
	if quiet {
		cc.quiet.Store(true)
	}
	cc.mu.Unlock()
	if quiet {
		cc.wakeRun()
		cc.tell(CoreAnswerMsg{})
	}
}

// answered takes b, a message of core's, as the sign of life asked for,
// when it is; it reports whether core was quiet until now. cc.mu is held.
func (cc *CoreConn) answered(b []byte) bool {
	if cc.probe == 0 || len(b) == 0 {
		return false
	}
	var done int64
	switch b[0] {
	case wireDone:
		var d doneWire
		if json.Unmarshal(b[1:], &d) == nil {
			done = d.ID
		}
	case wireBehind:
		var bw behindWire
		if json.Unmarshal(b[1:], &bw) == nil {
			done = bw.Done
		}
	}
	if done < cc.probe {
		return false
	}
	cc.probe = 0
	return cc.quiet.Swap(false)
}

// wakeRun has a Run under way look again at what it waits for.
func (cc *CoreConn) wakeRun() {
	select {
	case cc.more <- struct{}{}:
	default:
	}
}

// Open reports whether the connection has not closed; no connection, nil,
// is not open.
func (cc *CoreConn) Open() bool {
	if cc == nil {
		return false
	}
	conn := cc.current()
	if conn == nil {
		return false
	}
	select {
	case <-conn.Done():
		return false
	default:
		return true
	}
}

// Quiet reports whether core, its connection open, gave no sign of life
// since the machine slept.
func (cc *CoreConn) Quiet() bool { return cc.Open() && cc.isQuiet() }

// Answers reports whether the connection is open and core not quiet.
func (cc *CoreConn) Answers() bool { return cc.Open() && !cc.isQuiet() }

// Drop closes the connection, if there is one: the client goes on over
// another.
func (cc *CoreConn) Drop() {
	if cc != nil {
		cc.Close("")
	}
}

// TakenOver reports whether the connection closed as another client took
// core over: another nerdr, or this one over a new connection.
func (cc *CoreConn) TakenOver() bool {
	return cc != nil && !cc.Open() && cc.current() != nil && cc.current().Why() == attach.ByeTakenOver
}

func (cc *CoreConn) isQuiet() bool {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	return cc.quiet.Load()
}

// Past reports whether g tells of a connection before the one the client
// goes on over now.
func (cc *CoreConn) Past(g CoreGoneMsg) bool {
	if cc == nil {
		return false
	}
	cc.mu.Lock()
	defer cc.mu.Unlock()
	return g.gen != 0 && g.gen != cc.gen
}
