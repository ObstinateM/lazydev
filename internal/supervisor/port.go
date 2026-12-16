package supervisor

import (
	"fmt"

	"github.com/ObstinateM/lazydev/internal/process"
)

// portError names the process that holds a port, and its service when it is
// one of ours.
func (s *Supervisor) portError(port int) error {
	holder := process.PortHolder(port)
	if holder == 0 {
		return fmt.Errorf("port %d is already used, by a process of another user that LazyDev cannot name", port)
	}
	owner := ""
	for _, service := range s.snapshot() {
		if label := service.labelOf(holder); label != "" {
			owner = ", which belongs to the service " + label
		}
	}
	return fmt.Errorf("port %d is already used by process %d (%s)%s", port, holder, process.CommandLine(holder), owner)
}

// labelOf returns the label of the service when the process is one of its own.
func (s *service) labelOf(pid int) string {
	status := s.current()
	if status.PID != 0 && process.SameSession(pid, status.PID) {
		return status.Spec.Label
	}
	return ""
}
