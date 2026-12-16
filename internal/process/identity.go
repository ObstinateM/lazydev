// Package process starts commands that LazyDev owns, and stops them with all
// the processes that they started. It never signals a process without proof
// that it belongs to such a command.
package process

import (
	"fmt"
	"syscall"
)

// Identity designates one process for good. A process id alone is not enough,
// because the system gives it to another process later.
type Identity struct {
	PID int `json:"pid"`
	// Start is the start time, in a unit of the system. It only means
	// something next to another one of the same boot.
	Start int64 `json:"start"`
	// Boot changes each time the machine starts.
	Boot string `json:"boot"`
}

// Identify returns the identity of a running process.
func Identify(pid int) (Identity, error) {
	boot, err := bootID()
	if err != nil {
		return Identity{}, fmt.Errorf("cannot identify this boot: %w", err)
	}
	table, err := readTable()
	if err != nil {
		return Identity{}, err
	}
	info, ok := table[pid]
	if !ok {
		return Identity{}, fmt.Errorf("process %d: %w", pid, syscall.ESRCH)
	}
	return Identity{PID: pid, Start: info.start, Boot: boot}, nil
}

// Alive tells whether this very process still runs.
func (id Identity) Alive() bool {
	now, err := Identify(id.PID)
	return err == nil && now == id
}
