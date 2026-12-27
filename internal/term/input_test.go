package term

import (
	"os"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// TestInputIf: typed into from another goroutine all the while, what is to
// be typed only after nothing else is never typed after something else, and
// a follower hears of all of it in order.
func TestInputIf(t *testing.T) {
	p, err := Start([]string{"sh", "-c", "stty -echo; cat >/dev/null"}, t.TempDir(), os.Environ(), 40, 10, func() {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	heard := "" // guarded by the pane, which is what is tested
	p.InputFollowed(func(b []byte) { heard += string(b) }, []byte("p"))
	did, not := 0, 0
	for range 2000 {
		n := p.Inputs()
		at := int(n) // where in heard the next is, a byte each
		var wg sync.WaitGroup
		wg.Go(func() { p.Input([]byte("x")) })
		ok := p.InputIf(n, []byte("!"))
		wg.Wait()
		if ok {
			did++
			if heard[at:at+2] != "!x" {
				t.Fatalf("typed after something else: %q", heard[at:])
			}
		} else {
			not++
			if heard[at:] != "x" {
				t.Fatalf("turned down, though typed: %q", heard[at:])
			}
		}
	}
	t.Logf("typed %d times, turned down %d", did, not)
}

// TestClicksAreFollowed: who follows what is typed hears of a click, as an
// escape sequence whatever the program's encoding, but not of the wheel.
func TestClicksAreFollowed(t *testing.T) {
	p, err := Start([]string{"sh", "-c", "printf '\\033[?1000h'; sleep 30"}, t.TempDir(), nil, 40, 10, func() {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	for end := time.Now().Add(5 * time.Second); !p.WantsMouse(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the mouse was not asked for")
		}
	}
	var got string
	p.Follow(func(b []byte) { got += string(b) })
	p.SendMouse(wheelEvent(true, 40, 10))
	if got != "" {
		t.Fatalf("told %q of the wheel", got)
	}
	p.SendMouse(MouseEvent{Kind: MousePress, Button: ansi.MouseLeft, X: 2, Y: 3})
	if got != "\x1b[<0;3;4M" {
		t.Fatalf("told %q of a click", got)
	}
}
