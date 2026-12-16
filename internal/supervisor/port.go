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
		if label := s.labelOf(port, 0); label != "" {
			return fmt.Errorf("port %d is already used by the service %s", port, label)
		}
		return fmt.Errorf("port %d is already used, by a process of another user that LazyDev cannot name", port)
	}
	owner := ""
	if label := s.labelOf(port, holder); label != "" {
		owner = ", which belongs to the service " + label
	}
	return fmt.Errorf("port %d is already used by process %d (%s)%s", port, holder, process.CommandLine(holder), owner)
}

// labelOf returns the label of the service that holds a port through this
// process, or "". The port of a container is held by a process of Docker.
func (s *Supervisor) labelOf(port, pid int) string {
	s.mu.Lock()
	leaders := map[int]string{}
	published := ""
	for _, service := range s.services {
		leaders[service.status.PID] = service.status.Spec.Label
		if service.status.Container != "" && service.status.Spec.Port == port {
			published = service.status.Spec.Label
		}
	}
	s.mu.Unlock()
	if published != "" {
		return published
	}
	delete(leaders, 0)
	for leader, label := range leaders {
		if process.SameSession(pid, leader) {
			return label
		}
	}
	return ""
}
