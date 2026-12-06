package tabprocs

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// list is the processes of this user, from /proc: another's environment
// cannot be read, and is no tab's of this nerdr.
func list() []Proc {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var out []Proc
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dir := "/proc/" + e.Name()
		p, ok := stat(pid)
		if !ok {
			continue
		}
		if env, err := os.ReadFile(dir + "/environ"); err == nil {
			for _, kv := range bytes.Split(env, []byte{0}) {
				if v, ok := bytes.CutPrefix(kv, []byte("NERDR_TAB=")); ok {
					p.Key = string(v)
				}
			}
		}
		if p.Key != "" {
			if cmd, err := os.ReadFile(dir + "/cmdline"); err == nil {
				p.Args = strings.TrimSpace(string(bytes.ReplaceAll(cmd, []byte{0}, []byte{' '})))
			}
		}
		out = append(out, p)
	}
	return out
}

// stat reads pid's parent, terminal, start and state from /proc/<pid>/stat,
// after the command's name in parentheses, which may hold any character
// but the last ")".
func stat(pid int) (Proc, bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return Proc{}, false
	}
	i := bytes.LastIndexByte(b, ')')
	if i < 0 {
		return Proc{}, false
	}
	f := strings.Fields(string(b[i+1:]))
	if len(f) < 20 || f[0] == "Z" {
		return Proc{}, false // ended, waiting to be reaped
	}
	p := Proc{Pid: pid, Detached: f[4] == "0"}
	p.PPid, _ = strconv.Atoi(f[1])
	p.Start, _ = strconv.ParseUint(f[19], 10, 64)
	return p, true
}

// handle is a process found, held by a pidfd: signals sent by it reach
// that process, never another given its pid after it ended.
type handle struct{ fd int }

// open holds p, when it is still the process found.
func open(p Proc) (handle, bool) {
	fd, err := unix.PidfdOpen(p.Pid, 0)
	if err != nil {
		return handle{}, false
	}
	// Opened by pid: the process the fd holds is the one found only if
	// it started when that one did.
	if now, ok := stat(p.Pid); !ok || now.Start != p.Start {
		unix.Close(fd)
		return handle{}, false
	}
	return handle{fd}, true
}

func (h handle) signal(sig syscall.Signal) bool {
	return unix.PidfdSendSignal(h.fd, sig, nil, 0) == nil
}

func (h handle) term() bool { return h.signal(syscall.SIGTERM) }
func (h handle) kill()      { h.signal(syscall.SIGKILL) }
func (h handle) close()     { unix.Close(h.fd) }

// alive reports whether the process has not ended: its pidfd is readable
// once it has.
func (h handle) alive() bool {
	fds := []unix.PollFd{{Fd: int32(h.fd), Events: unix.POLLIN}}
	n, err := unix.Poll(fds, 0)
	return err == nil && n == 0
}
