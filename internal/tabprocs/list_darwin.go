package tabprocs

import (
	"bytes"
	"encoding/binary"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// list is the processes of this user, from sysctl: kern.procargs2 has each
// one's arguments and environment apart, in strings of their own.
func list() []Proc {
	kps, err := unix.SysctlKinfoProcSlice("kern.proc.uid", os.Getuid())
	if err != nil {
		return nil
	}
	var out []Proc
	for _, kp := range kps {
		p := fromKinfo(&kp)
		if p.Pid <= 0 {
			continue
		}
		if argv, env, ok := procArgs(p.Pid); ok {
			for _, kv := range env {
				if v, ok := strings.CutPrefix(kv, "NERDR_TAB="); ok {
					p.Key = v
				}
			}
			if p.Key != "" {
				p.Args = strings.Join(argv, " ")
			}
		}
		out = append(out, p)
	}
	return out
}

// noDev is a process's terminal when it has none; sZomb the state of one
// ended, waiting to be reaped (sys/proc.h).
const (
	noDev = -1
	sZomb = 5
)

func fromKinfo(kp *unix.KinfoProc) Proc {
	tv := kp.Proc.P_starttime
	return Proc{Pid: int(kp.Proc.P_pid), PPid: int(kp.Eproc.Ppid), Detached: kp.Eproc.Tdev == noDev,
		Start: uint64(tv.Sec)*1e6 + uint64(tv.Usec)}
}

// procArgs reads pid's arguments and environment from kern.procargs2: its
// count of arguments, the path it was started by, then each argument and
// each variable, every one ended by a NUL, padded with more.
func procArgs(pid int) (argv, env []string, ok bool) {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(b) < 4 {
		return nil, nil, false
	}
	argc := int(binary.LittleEndian.Uint32(b[:4]))
	b = b[4:]
	i := bytes.IndexByte(b, 0) // the path started by
	if i < 0 {
		return nil, nil, false
	}
	b = b[i:]
	for len(b) > 0 && b[0] == 0 {
		b = b[1:]
	}
	for _, s := range bytes.Split(b, []byte{0}) {
		switch {
		case len(argv) < argc:
			argv = append(argv, string(s))
		case len(s) == 0:
			return argv, env, true // the end of the variables
		default:
			env = append(env, string(s))
		}
	}
	return argv, env, true
}

// handle is a process found. With no pidfd to hold it by, each signal goes
// only once its start is checked to be the one found.
type handle struct{ p Proc }

func open(p Proc) (handle, bool) { return handle{p}, true }

func (h handle) same() bool {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", h.p.Pid)
	return err == nil && kp.Proc.P_stat != sZomb && fromKinfo(kp).Start == h.p.Start
}

func (h handle) signal(sig syscall.Signal) bool {
	return h.same() && syscall.Kill(h.p.Pid, sig) == nil
}

func (h handle) term() bool  { return h.signal(syscall.SIGTERM) }
func (h handle) kill()       { h.signal(syscall.SIGKILL) }
func (h handle) close()      {}
func (h handle) alive() bool { return h.same() }
