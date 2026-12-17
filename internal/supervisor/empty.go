package supervisor

import (
	"context"
	"fmt"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/docker"
)

// Empty destroys the data that a service keeps. It stops the service first,
// and starts it again when it ran. The tasks are those that need the service:
// what they did is gone with the data, so their success is forgotten. Those
// that ran, or had succeeded, run again if the service does. Those that must
// not run now are given by their ids only. refuse is asked once no start is under
// way, and its error leaves everything as it is.
//
// Nothing else in LazyDev removes a volume. It returns the ids of what it
// started, and after an error the service is down with the data that is left.
func (s *Supervisor) Empty(spec Spec, tasks []Spec, idle []string, refuse func() error) (started []string, err error) {
	all := append(idsOf([]Spec{spec}, tasks), idle...)
	held, release := s.hold(all)
	defer release()
	if s.Stopping() {
		return nil, ErrStopping
	}
	if err := refuse(); err != nil {
		return nil, err
	}
	var again []Spec
	if s.Status(spec.ID).State.Active() {
		again = append(again, spec)
		for _, task := range tasks {
			if state := s.Status(task.ID).State; state.Active() || state == api.StateDone {
				again = append(again, task)
			}
		}
	}
	for _, err := range s.stop(held, all, s.stopped) {
		return nil, fmt.Errorf("the data was not removed, because a stop failed: %w", err)
	}
	if err := s.removeData(spec); err != nil {
		return nil, fmt.Errorf("the data was not removed: %w", err)
	}
	s.options.Log.Info("data removed on request", "service", spec.Label)
	return idsOf(again), s.start(held, again, nil)
}

func (s *Supervisor) removeData(spec Spec) error {
	ctx := context.Background()
	d, err := docker.Connect(ctx, spec.Inherited, s.options.DockerLimit)
	if err != nil {
		return err
	}
	// A container that a crash left would still hold the volumes.
	if _, err := s.removeContainer(d, s.owner(spec)); err != nil {
		return err
	}
	volumes := s.owner(spec).Volumes(spec.Image.Data)
	if err := d.RemoveVolumes(ctx, s.owner(spec), volumes); err != nil {
		return err
	}
	for _, volume := range volumes {
		s.volumes.forget(volume)
	}
	return nil
}
