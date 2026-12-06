package tabprocs

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"
)

// helperEnv has the test binary, started again, wait to be stopped: a
// program of the test's own, whose environment macOS lets be read, as it
// may not a system program's.
const helperEnv = "TABPROCS_TEST_HELPER"

func TestMain(m *testing.M) {
	if os.Getenv(helperEnv) == "1" {
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// start starts the helper, with env and args, in a session of its own.
func start(t *testing.T, env []string, args ...string) (*exec.Cmd, chan struct{}) {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(append(os.Environ(), helperEnv+"=1"), env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	return cmd, done
}

// TestFindAndStopADetachedProcess: a program started with the tab's key
// in a session of its own, as a dev server an agent leaves running, is
// found, and stopped; one with the key only among its arguments is not
// the tab's.
func TestFindAndStopADetachedProcess(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("no process list here")
	}
	key := "test-" + filepath.Base(t.TempDir())
	marks := map[string]bool{Mark(key): true}
	cmd, done := start(t, []string{"NERDR_TAB=" + key})
	_, argDone := start(t, nil, "NERDR_TAB="+key)

	var ps []Proc
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ps = Find(marks); len(ps) > 0 {
			break
		}
	}
	select {
	case <-argDone:
		t.Fatal("the program with the key among its arguments ended: it proves nothing")
	default:
	}
	if len(ps) != 1 || ps[0].Pid != cmd.Process.Pid || !ps[0].Detached || ps[0].Start == 0 {
		t.Fatalf("found %+v, want pid %d alone, detached, with its start", ps, cmd.Process.Pid)
	}
	if len(Find(map[string]bool{Mark("another"): true})) != 0 {
		t.Fatal("found with another tab's key")
	}
	if left := StopAll(marks, 2*time.Second, 3); len(left) != 0 {
		t.Fatalf("left %+v", left)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("not stopped")
	}
}

// TestStopLeavesAnotherWithThePid: a process found that has ended is not
// signalled: another may have its pid by then, told apart by its start.
func TestStopLeavesAnotherWithThePid(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("no process list here")
	}
	cmd, done := start(t, nil)
	p := Proc{Pid: cmd.Process.Pid, Start: 1} // as a process started long ago with its pid
	Stop([]Proc{p}, 100*time.Millisecond)
	select {
	case <-done:
		t.Fatal("a process with another's pid was stopped")
	case <-time.After(200 * time.Millisecond):
	}
}
