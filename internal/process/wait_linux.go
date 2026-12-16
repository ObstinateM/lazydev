package process

import "golang.org/x/sys/unix"

// waitEnd blocks until a child has ended, without reading its exit code.
func waitEnd(pid int) {
	for {
		err := unix.Waitid(unix.P_PID, pid, nil, unix.WEXITED|unix.WNOWAIT, nil)
		if err != unix.EINTR {
			return
		}
	}
}
