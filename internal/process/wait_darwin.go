package process

import (
	"syscall"
	"unsafe"
)

// waitEnd blocks until a child has ended, without reading its exit code.
// golang.org/x/sys has no waitid for macOS, so this is the call that the os
// package makes itself.
func waitEnd(pid int) {
	const byPID = 1
	var result [128]byte // a siginfo_t, which takes 104 bytes
	for {
		_, _, errno := syscall.Syscall6(syscall.SYS_WAITID, byPID, uintptr(pid),
			uintptr(unsafe.Pointer(&result)), syscall.WEXITED|syscall.WNOWAIT, 0, 0)
		if errno != syscall.EINTR {
			return
		}
	}
}
