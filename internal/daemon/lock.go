package daemon

import (
	"errors"
	"os"
	"syscall"
)

// ErrAlreadyRunning is returned by Run when another daemon has the same home.
var ErrAlreadyRunning = errors.New("a daemon is already running")

// lock takes the lock of the home until the returned function is called. The
// system releases it when the process dies, however it dies. The file stays:
// removing it would let two daemons lock two different files.
func lock(path string) (unlock func(), err error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrAlreadyRunning
		}
		return nil, err
	}
	return func() { file.Close() }, nil
}
