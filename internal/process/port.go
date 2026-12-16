package process

import (
	"errors"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unicode"
)

// forking keeps PortTaken and the start of a process apart. Between its fork and
// its exec, a child holds a copy of everything that is open here. A copy of a
// listener of PortTaken would make the next address look taken on Linux.
var forking sync.RWMutex

// Launch starts a command. Whatever the daemon runs on Linux must start here, or
// a free port can look taken.
func Launch(cmd *exec.Cmd) error {
	forking.RLock()
	defer forking.RUnlock()
	return cmd.Start() // returns after the exec
}

// PortTaken tells whether something listens on a port of this machine. It
// tries each address that a dev server may use, because macOS lets two
// processes share a port when their addresses differ.
func PortTaken(port int) bool {
	forking.Lock()
	defer forking.Unlock()
	for _, address := range []struct{ network, host string }{
		{"tcp4", "127.0.0.1"}, {"tcp6", "::1"}, {"tcp4", "0.0.0.0"}, {"tcp6", "::"},
	} {
		listener, err := net.Listen(address.network, net.JoinHostPort(address.host, strconv.Itoa(port)))
		if err == nil {
			listener.Close()
		} else if errors.Is(err, syscall.EADDRINUSE) {
			return true
		}
	}
	return false
}

// PortHolder returns the process that listens on a port, or 0 when the system
// does not tell, which is the case for the processes of other users.
func PortHolder(port int) int { return portHolder(port) }

// CommandLine returns the command of a process on one short line.
func CommandLine(pid int) string {
	const limit = 100
	arguments, _ := details(pid)
	line := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.Join(arguments, " "))
	if runes := []rune(line); len(runes) > limit {
		return string(runes[:limit]) + "..."
	}
	return line
}
