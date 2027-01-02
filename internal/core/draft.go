package core

import (
	"bytes"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/nerdr-dev/nerdr/internal/term"
)

// draft is a text put in to an agent without enter (see Core.TypeIn),
// followed until it is sent or cleared: a message from the queue typed in
// after it would be sent with it. Unlike term.Pane.Draft, which guesses at
// what the user types and holds the queue for DraftWait at most, it takes
// the text to be there still when it cannot tell, for as long as that is:
// the user is told of it, and what enter would send is a whole prompt.
type draft struct {
	pane *term.Pane
	// asking is set while the agent asks something: what is typed is for
	// the question then, and the text is there after it.
	asking atomic.Bool
	// fresh is set while the agent has only just started, and may drop an
	// enter with the text left as it was; atPrompt while it waits for one.
	fresh, atPrompt atomic.Bool
	told            bool // the user has been told the queue waits for it

	mu sync.Mutex // Feed is called from where the user's keys come in
	// after is a text that may have been there before this one, asked what
	// is in it as this one is typed in.
	after *draft
	over  bool // sent or cleared: what is typed since is not ours
	// entered is when enter was pressed at the agent's prompt without
	// being sure to send the text, until something else is typed: the agent
	// going to work on it then says it did. See took.
	entered time.Time
	left    int    // characters in it, while sure
	unsure  bool   // edited in ways not followed: erasing proves nothing
	esc     []byte // an escape sequence being read
	inPaste bool
	// before is what is known to stand before the cursor, the last of it
	// last, each character by its first byte: a new line follows an enter
	// after a backslash. Of a paste only its last is kept, and pasted is
	// set while that is the first of before: erasing in a paste may take
	// all of it, one shown as "[Pasted text]", and what stands before the
	// cursor then is not known.
	before []byte
	pasted bool
	slash  bool // a backslash may be somewhere in it
}

// Over reports whether the text has been sent or cleared.
func (d *draft) Over() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.over
}

// Feed takes what is typed into the pane, the text itself first.
func (d *draft) Feed(b []byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if was := d.after; was != nil {
		// Whoever types waits for this, so nothing comes in between.
		d.after = nil
		was.mu.Lock()
		if !was.over {
			d.unsure, d.slash = true, was.slash
		}
		was.mu.Unlock()
	}
	for _, c := range b {
		if d.over {
			return
		}
		d.entered = time.Time{}
		if d.asking.Load() {
			// For the question, or for the text: there is no telling.
			d.lost()
			d.slash = d.slash || c == '\\'
			d.esc, d.inPaste = nil, false
			continue
		}
		d.key(c)
	}
}

// lost notes that the text, or where in it the cursor is, is not known.
func (d *draft) lost() { d.unsure, d.before, d.pasted = true, nil, false }

// breaks reports whether enter now may be a new line, as it is after a
// backslash in Claude for one, and not send the text.
func (d *draft) breaks() bool {
	if n := len(d.before); n > 0 {
		return d.before[n-1] == '\\'
	}
	return d.slash
}

// tookWithin is how soon after enter an agent goes to work on what it was
// sent; work it starts on later may be of its own.
const tookWithin = 10 * time.Second

// took notes that the agent was seen working by a look at it from now on,
// or last said it was at said: an enter that may not have sent the text
// did, when that follows on it. A look begun before the enter says nothing.
func (d *draft) took(working bool, said, now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.entered.IsZero() {
		return
	}
	follows := func(at time.Time) bool {
		return at.After(d.entered) && at.Sub(d.entered) < tookWithin
	}
	if working && follows(now) || follows(said) {
		d.over = true
	}
}

func (d *draft) key(c byte) {
	switch {
	case d.esc != nil:
		d.escape(c)
	case c == 0x1b:
		d.esc = []byte{}
	case d.inPaste:
		d.typed(c)
	case c == '\r':
		fresh, breaks := d.fresh.Load(), d.breaks()
		switch {
		case fresh && breaks:
			// Dropped, the backslash still stands there; else a new line.
			d.lost()
		case breaks:
			d.typed(c)
		case !fresh:
			d.over = true
		}
		if d.atPrompt.Load() {
			d.entered = time.Now()
		}
	case c == 0x03: // ctrl+c
		d.over = true
	case c == 0x7f || c == 0x08:
		// With the cursor at the end all along, each takes one away; or
		// more, a paste shown as one: then the text is gone sooner.
		d.left = max(d.left-1, 0)
		if d.left == 0 && !d.unsure {
			d.over = true
		}
		if n := len(d.before); n > 1 || n == 1 && !d.pasted {
			d.before = d.before[:n-1]
		} else {
			d.before, d.pasted = nil, false
		}
	case c == '\n' || c >= 0x20:
		d.typed(c)
	default:
		// ctrl+u and ctrl+w take a line, or a word, from where the cursor
		// is; tab completes.
		d.lost()
	}
}

// typed counts a character by its first byte.
func (d *draft) typed(c byte) {
	if !utf8.RuneStart(c) {
		return
	}
	d.left++
	d.slash = d.slash || c == '\\'
	if d.inPaste {
		d.before, d.pasted = append(d.before[:0], c), true
	} else {
		d.before = append(d.before, c)
	}
}

// escape takes the next byte of an escape sequence.
func (d *draft) escape(c byte) {
	d.esc = append(d.esc, c)
	n := len(d.esc)
	switch {
	case n == 1 && (c == '[' || c == 'O'):
		return
	case n == 1: // alt and a key: a new line, a word erased
		d.lost()
	case d.esc[0] == '[' && (c < 0x40 || c > 0x7e) && n <= 32:
		return
	case bytes.Equal(d.esc, []byte("[200~")):
		d.inPaste = true
	case bytes.Equal(d.esc, []byte("[201~")):
		d.inPaste = false
	case bytes.Equal(d.esc, []byte("[99;5u")): // ctrl+c, as some terminals say it
		d.over = true
	default: // the cursor moved, for one
		d.lost()
	}
	d.esc = nil
}

// putDraft types b, a paste, in to t's agent and follows it from there.
func (t *Tab) putDraft(b []byte) {
	d := &draft{pane: t.Pane}
	if was := t.PutInto; was != nil && was.pane == t.Pane && !was.Over() {
		// After a text still there: erasing this one leaves that.
		d.after, d.told = was, was.told
	}
	t.PutInto = d
	t.noteDraft(time.Now())
	t.Pane.InputFollowed(d.Feed, b)
}

// keepDraft has the session say whether a text put in to t's agent may
// still be in its input box, for a core started after this one that takes
// the program up from the holder; see followDraft.
func (m *Core) keepDraft(t *Tab) {
	if t.Pane == nil {
		return // not taken up yet, perhaps
	}
	now := ""
	if d, id := t.PutInto, t.Pane.HeldID(); d != nil && d.pane == t.Pane && id != "" {
		if !d.Over() {
			now = id
		}
	}
	if now != t.Draft {
		t.Draft = now
		m.SaveSession()
	}
}

// followDraft follows on, in t's program just taken up from the holder,
// the text the core before put in to it, when it was still there.
func (t *Tab) followDraft() {
	t.PutInto = nil
	if t.Draft == "" || t.Draft != t.Pane.HeldID() {
		return
	}
	// What it is by now is not known, nor whether a backslash is in it:
	// ctrl+c ends it, or enter once the agent works on it.
	d := &draft{pane: t.Pane, unsure: true, slash: true}
	d.asking.Store(true) // perhaps, until its state is known
	t.PutInto = d
	t.Pane.Follow(d.Feed)
}

// freshFor is how long after its start an agent may still drop an enter:
// Claude does in the first second or so of its input box being there.
const freshFor = 10 * time.Second

// noteDraft tells the text put in to t's agent how the agent is now: what
// typed keys mean depends on it.
func (t *Tab) noteDraft(now time.Time) {
	d := t.PutInto
	if d == nil || d.pane != t.Pane {
		return
	}
	// Starting, it may ask something not seen yet.
	d.asking.Store(t.Light == StBlocked || t.Light == StStarting)
	d.fresh.Store(now.Sub(t.StartedAt) < freshFor)
	d.atPrompt.Store(t.AtPrompt())
	d.took(t.Light == StWorking, t.Hook.WorkingAt, now)
}

// draftIn reports whether a text TypeIn put in to t's agent may still be
// in its input box.
func (t *Tab) draftIn() bool {
	d := t.PutInto
	return d != nil && d.pane == t.Pane && !d.Over()
}

// draftHolds reports whether a text TypeIn put in to t's agent may still be
// in its input box, and says once that the queue waits for it.
func (m *Core) draftHolds(t *Tab) bool {
	if !t.draftIn() {
		return false
	}
	if d := t.PutInto; !d.told {
		d.told = true
		m.Toast(t.Name + ": the next task waits for the text put in to " + string(t.Agent) + ": send it, or clear it with ctrl+c")
	}
	return true
}
