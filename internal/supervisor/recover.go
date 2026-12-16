package supervisor

import (
	"errors"
	"sync"
	"time"

	"github.com/ObstinateM/lazydev/internal/process"
)

// recoverLimit is how long the start of the daemon waits for Docker. After
// that the cleanup goes on, and only the services that it is about wait for it.
const recoverLimit = 10 * time.Second

// Recover ends what a daemon that crashed left behind. Nothing is adopted: the
// output and the exit code of these processes are lost, so a clean stop is the
// only state that can be told truthfully.
func (s *Supervisor) Recover() error {
	log := s.options.Log
	left, err := s.records.all(func(path string, err error) {
		log.Error("unreadable record, its processes cannot be found", "file", path, "error", err)
	})
	if err != nil {
		return err
	}
	var processes, containers sync.WaitGroup
	for _, rec := range left {
		if rec.Container != nil {
			_, release := s.hold([]string{rec.Container.Owner.Service})
			containers.Go(func() {
				defer release()
				s.recoverContainer(rec)
			})
			continue
		}
		processes.Go(func() { s.recoverProcess(rec) })
	}
	processes.Wait()
	cleaned := make(chan struct{})
	go func() {
		defer close(cleaned)
		containers.Wait()
	}()
	select {
	case <-cleaned:
	case <-time.After(min(recoverLimit, s.options.DockerLimit)):
		log.Warn("Docker is slow to stop the containers of the previous daemon")
	}
	return nil
}

func (s *Supervisor) recoverProcess(rec record) {
	log := s.options.Log
	found, err := process.Leftover{Leader: rec.Leader, Mark: rec.Run}.Stop(s.options.StopGrace)
	switch {
	case errors.Is(err, process.ErrNotOurs):
		log.Warn("cannot clean up after the previous daemon", "service", rec.Label, "error", err)
	case err != nil:
		// The record stays, so that the next daemon tries again.
		log.Error("cannot clean up after the previous daemon", "service", rec.Label, "error", err)
		return
	case found > 0:
		log.Info("stopped processes of the previous daemon", "service", rec.Label, "count", found)
	}
	if err := s.records.remove(rec.Service); err != nil {
		log.Error("cannot remove a record", "service", rec.Label, "error", err)
	}
}

// recoverContainer stops and removes a container, and keeps its data. When
// Docker is not there, the container does not run either: its record stays,
// and the next start of the service removes it.
func (s *Supervisor) recoverContainer(rec record) {
	found, err := s.removeLeft(rec.Container.Owner.Service)
	if err != nil {
		s.options.Log.Error("cannot clean up after the previous daemon", "service", rec.Label, "error", err)
	} else if found {
		s.options.Log.Info("stopped the container of the previous daemon", "service", rec.Label)
	}
}
