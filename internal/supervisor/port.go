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
	if label := s.labelOf(holder); label != "" {
		owner = ", which belongs to the service " + label
	}
	return fmt.Errorf("port %d is already used by process %d (%s)%s", port, holder, process.CommandLine(holder), owner)
}

// labelOf returns the label of the service that a process belongs to, or "".
func (s *Supervisor) labelOf(pid int) string {
	s.mu.Lock()
	leaders := map[int]string{}
	for _, service := range s.services {
		leaders[service.status.PID] = service.status.Spec.Label
	}
	s.mu.Unlock()
	delete(leaders, 0)
	for leader, label := range leaders {
		if process.SameSession(pid, leader) {
			return label
		}
	}
	return ""
}
