package supervisor

import (
	"errors"
	"sync"

	"github.com/ObstinateM/lazydev/internal/process"
)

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
	var all sync.WaitGroup
	for _, rec := range left {
		all.Go(func() {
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
		})
	}
	all.Wait()
	return nil
}
