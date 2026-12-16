package process

import (
	"golang.org/x/sys/unix"
)

// zombieState is SZOMB in sys/proc.h.
const zombieState = 5

func readTable() (table, error) {
	all, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	processes := make(table, len(all))
	for _, p := range all {
		pid := int(p.Proc.P_pid)
		session, _ := unix.Getsid(pid)
		processes[pid] = info{
			pid:     pid,
			parent:  int(p.Eproc.Ppid),
			group:   int(p.Eproc.Pgid),
			session: session,
			start:   p.Proc.P_starttime.Nano(),
			zombie:  p.Proc.P_stat == zombieState,
		}
	}
	return processes, nil
}

func bootID() (string, error) { return unix.Sysctl("kern.bootsessionuuid") }
