package core

import (
	"errors"
	"testing"
	"time"

	"github.com/nerdr-dev/nerdr/internal/attach"
)

// TestSlept: time awake is no sleep.
func TestSlept(t *testing.T) {
	from := time.Now()
	if d := slept(from, from.Add(time.Hour)); d != 0 {
		t.Errorf("an hour awake is %v asleep", d)
	}
	for _, c := range []struct{ wall, awake, want time.Duration }{
		{time.Hour, 500 * time.Millisecond, time.Hour - 500*time.Millisecond},
		{sleptLeast + time.Second, time.Second, sleptLeast},
		{sleptLeast + time.Second - 1, time.Second, 0},
		{time.Second, time.Hour, 0}, // the clock set back
	} {
		if d := asleep(c.wall, c.awake); d != c.want {
			t.Errorf("%v gone by, %v awake: %v asleep, want %v", c.wall, c.awake, d, c.want)
		}
	}
}

// TestQuietCore: a core that gives no sign of life after a sleep holds up
// no Run, one under way or a new one, until it answers after all.
func TestQuietCore(t *testing.T) {
	defer func(w time.Duration) { AnswerWait = w }(AnswerWait)
	AnswerWait = 50 * time.Millisecond
	a, b, err := attach.Pair()
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close("")
	defer b.Close("")
	told := make(chan any, 8)
	cc := Connect(b, &Core{}, func(msg any) { told <- msg })

	ran := make(chan error, 1)
	go func() {
		_, err := cc.Run(StartWaiting{})
		ran <- err
	}()
	cc.checkAnswer(1, b)
	select {
	case err := <-ran:
		if !errors.Is(err, ErrCoreGone) {
			t.Errorf("the Run under way: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the Run under way waits on")
	}
	if !cc.Quiet() || cc.Answers() {
		t.Fatal("not quiet")
	}
	if _, err := cc.Run(StartWaiting{}); !errors.Is(err, ErrCoreGone) {
		t.Errorf("a new Run: %v", err)
	}
	if msg := <-told; msg != (CoreAnswerMsg{}) {
		t.Fatalf("told %#v", msg)
	}

	a.Send("", wire(wireDone, doneWire{ID: 1 << 40}))
	for {
		select {
		case msg := <-told:
			if _, ok := msg.(CoreAnswerMsg); !ok {
				continue
			}
			if !cc.Answers() {
				t.Error("still quiet")
			}
			return
		case <-time.After(5 * time.Second):
			t.Fatal("never told core answers")
		}
	}
}
