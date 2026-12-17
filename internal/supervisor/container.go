package supervisor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"time"

	"github.com/ObstinateM/lazydev/internal/docker"
	"github.com/ObstinateM/lazydev/internal/process"
)

const (
	// downloadLimit is how long an image may take. A stop ends it at any time.
	downloadLimit = time.Hour
	// followGrace is how long the docker command that follows a container has to
	// end after it, or the other way round.
	followGrace = 5 * time.Second
	// releaseLimit is how long Docker has to release the port of a container that
	// is gone. It takes some milliseconds, or seconds when Docker is busy.
	releaseLimit = 20 * time.Second
	// stopReleaseLimit is the part of it that a stop waits for, so that another
	// service can take the port right after.
	stopReleaseLimit = 2 * time.Second
)

// Image is what a service runs in a container, instead of a command of this
// machine.
type Image struct {
	Name string
	// Arguments replace the default ones of the image, if there are any.
	Arguments []string
	// Port is the one inside the container that Spec.Port leads to.
	Port int
	// Data has the folders of the container that outlive it.
	Data []string
}

// container is one run of an image. It runs on its own, and a docker command
// follows it: that one prints the output and ends with the container. Killing
// it would not stop the container, so every end goes through Docker itself.
type container struct {
	follower   *process.Process
	docker     *docker.Docker
	owner      docker.Owner
	id         string
	port       int
	grace      time.Duration
	supervisor *Supervisor
	// requested and stopError are written before the end of the follower.
	requested bool
	stopError error
}

func (c *container) Ended() <-chan struct{} { return c.follower.Ended() }
func (c *container) Done() <-chan struct{}  { return c.follower.Done() }
func (c *container) show(status *Status)    { status.Container = c.owner.Container() }

func (c *container) Stop() error {
	c.requested = true
	c.stopError = c.docker.Stop(context.Background(), c.id, c.grace)
	if c.stopError == nil {
		select {
		case <-c.follower.Done():
		case <-time.After(followGrace):
		}
	}
	_ = c.follower.Stop()
	return c.stopError
}

// Result reads how the container ended, then removes it. The data stays.
func (c *container) Result() (exit process.Exit, reason string, err error) {
	exit, err = c.follower.Result()
	exit.Requested = c.requested
	if err == nil {
		// This is the record of the follower. The container has its own.
		err = c.supervisor.records.remove(c.owner.Service)
	}
	if err != nil {
		return exit, "", err
	}
	// The other requests would only wait again.
	if errors.Is(c.stopError, docker.ErrNoAnswer) {
		return exit, "", c.stopError
	}
	state, err := c.docker.State(context.Background(), c.id)
	if err == nil && state.Running {
		// Docker takes the logs away from a container that somebody removes while
		// it still runs.
		state, err = c.docker.Wait(context.Background(), c.id, followGrace)
	}
	switch {
	case err != nil:
		reason = "the container is lost: " + err.Error()
	case state.Running:
		reason = "the docker command that followed the container ended"
	default:
		exit.Code = state.ExitCode
	}
	found, err := c.supervisor.removeContainer(c.docker, c.owner)
	switch {
	case errors.Is(err, docker.ErrNotRunning):
		return exit, "Docker stopped, and the container with it", nil
	case err == nil && !found:
		reason = "the container was removed outside LazyDev"
		c.supervisor.released(c.owner.Service)
	}
	c.awaitPort()
	return exit, reason, err
}

// awaitPort returns once the port of the container is free, or after a short
// time. The next start of the service waits longer, see awaitRelease.
func (c *container) awaitPort() {
	for limit := time.Now().Add(stopReleaseLimit); c.port != 0 && process.PortTaken(c.port) && time.Now().Before(limit); {
		time.Sleep(10 * time.Millisecond)
	}
}

// owner is who the containers and the volumes of a service belong to.
func (s *Supervisor) owner(spec Spec) docker.Owner {
	return docker.Owner{Home: s.options.Home, Service: spec.ID, Name: spec.Label}
}

// launchContainer does all that a container needs, then starts it. Once the
// context ends it stops between two steps, never in the middle of one that
// changes something.
func (s *Supervisor) launchContainer(ctx context.Context, spec Spec) (*launched, error) {
	printed := s.options.Output.Open(spec.ID, "", spec.Secrets)
	fail := func(err error) (*launched, error) {
		printed.End(notStarted(err))
		return nil, err
	}
	steady := context.WithoutCancel(ctx)
	d, err := docker.Connect(ctx, spec.Inherited, s.options.DockerLimit)
	if err != nil {
		return fail(err)
	}
	// A crash may have left one at a time when Docker did not answer either.
	owner := s.owner(spec)
	if _, err := s.remove(steady, d, owner); err != nil {
		return fail(err)
	}
	if spec.Port != 0 && process.PortTaken(spec.Port) {
		if publisher := d.Publisher(ctx, spec.Port); publisher != "" {
			return fail(fmt.Errorf("port %d is already used by %s", spec.Port, publisher))
		}
		if err := s.awaitRelease(ctx, spec); err != nil {
			return fail(err)
		}
	}
	if here, err := d.HasImage(ctx, spec.Image.Name); err != nil {
		return fail(err)
	} else if !here {
		if err := s.download(ctx, d, spec, printed.Output()); err != nil {
			return fail(err)
		}
	}
	data, err := s.openData(steady, d, owner, spec)
	if err != nil {
		return fail(err)
	}
	if ctx.Err() != nil {
		return fail(ctx.Err())
	}

	// The record comes first, so a crash can never leave an unknown container.
	if err := s.records.save(record{
		Service: containerRecord(spec.ID), Label: spec.Label, Container: &leftContainer{Address: d.Address(), Owner: owner},
	}); err != nil {
		return fail(err)
	}
	abandon := func(err error) (*launched, error) {
		if _, stuck := s.removeContainer(d, owner); stuck != nil && !errors.Is(stuck, docker.ErrNotRunning) {
			err = &stuckError{fmt.Errorf("%w, and its container cannot be removed: %w", err, stuck)}
		}
		return fail(err)
	}
	id, err := d.Create(steady, docker.Container{
		Owner: owner, Image: spec.Image.Name, Arguments: spec.Image.Arguments, Env: spec.Env,
		Port: spec.Port, InnerPort: spec.Image.Port, Volumes: data.volumes,
	})
	if err == nil {
		err = d.Start(steady, id)
	}
	if err != nil {
		return abandon(fmt.Errorf("the container did not start: %w", err))
	}
	check := s.check(spec, process.Spec{Command: d.Exec(id, spec.Ready.Command), Dir: "/", Env: d.Env()})
	out, errs := outputs(printed, check)
	follower, err := s.startProcess(spec.ID, spec.Label, process.Spec{
		Command: d.Follow(id), Dir: "/", Env: d.Env(), Output: out, Errors: errs, StopGrace: s.options.StopGrace,
	})
	if err != nil {
		return abandon(err)
	}
	s.options.Log.Info("service started", "service", spec.Label, "container", owner.Container())
	return &launched{
		runner: &container{follower: follower, docker: d, owner: owner, id: id, port: spec.Port, grace: s.options.StopGrace, supervisor: s},
		id:     spec.ID, check: check, printed: printed, data: data,
	}, nil
}

// download gets the image of a service. The state follows the progress, and
// the output only gets the two ends of it. After an error, the end of the run
// says why.
func (s *Supervisor) download(ctx context.Context, d *docker.Docker, spec Spec, output io.Writer) error {
	fmt.Fprintf(output, "lazydev: downloading %s\n", spec.Image.Name)
	began := time.Now()
	limited, cancel := context.WithTimeout(ctx, downloadLimit)
	defer cancel()
	progress := docker.NewProgress(spec.Image.Name, func(text string) {
		if s.Status(spec.ID).NotReady != text {
			s.update(spec.ID, func(status *Status) { status.NotReady = text })
		}
	})
	var said lastLine
	exit, err := s.execute(limited, spec.ID+".pull", spec.Label+" (download)", process.Spec{
		Command: d.Pull(spec.Image.Name), Dir: "/", Env: d.Env(), Output: io.MultiWriter(progress, &said),
	})
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
	case limited.Err() != nil:
		err = fmt.Errorf("it took more than %s", downloadLimit)
	case exit.Code != 0:
		err = errors.New(docker.Reason(said.text))
	}
	if err != nil {
		return fmt.Errorf("cannot download %s: %w", spec.Image.Name, err)
	}
	fmt.Fprintf(output, "lazydev: downloaded in %s\n", time.Since(began).Round(time.Second))
	s.update(spec.ID, func(status *Status) { status.NotReady = "" })
	return nil
}

// awaitRelease waits for a port that is taken while no container has it. When
// the one of the service went away just now, Docker is probably the program that
// still holds the port. Otherwise the error says at once who does.
func (s *Supervisor) awaitRelease(ctx context.Context, spec Spec) error {
	for time.Since(s.removedAt(spec.ID)) < releaseLimit {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
		if !process.PortTaken(spec.Port) {
			return nil
		}
	}
	return s.portError(spec.Port)
}

// remove stops and removes a container, and keeps the time for awaitRelease.
func (s *Supervisor) remove(ctx context.Context, d *docker.Docker, owner docker.Owner) (found bool, err error) {
	found, err = d.Remove(ctx, owner, s.options.StopGrace)
	if found {
		s.released(owner.Service)
	}
	return found, err
}

// released keeps the time when the container of a service went away.
func (s *Supervisor) released(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if service := s.services[id]; service != nil {
		service.removedAt = time.Now()
	}
}

// removedAt is when the last container of a service went away, as far as this
// daemon knows.
func (s *Supervisor) removedAt(id string) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.services[id].removedAt
}

// removeContainer stops and removes the container of a service. The record
// stays after an error, so that the next start, stop or daemon tries again.
func (s *Supervisor) removeContainer(d *docker.Docker, owner docker.Owner) (found bool, err error) {
	if found, err = s.remove(context.Background(), d, owner); err != nil {
		return found, err
	}
	return found, s.records.remove(containerRecord(owner.Service))
}

// removeLeft removes the container that a service may have left when Docker
// did not answer.
func (s *Supervisor) removeLeft(service string) (found bool, err error) {
	rec, err := s.records.read(containerRecord(service))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err == nil && rec.Container == nil {
		err = fmt.Errorf("the record %s names no container", s.records.path(containerRecord(service)))
	}
	if err != nil {
		return false, err
	}
	d := docker.Reach(rec.Container.Address, os.Environ(), s.options.DockerLimit)
	if found, err = s.remove(context.Background(), d, rec.Container.Owner); err != nil {
		return found, err
	}
	return found, s.records.remove(containerRecord(service))
}

// containerRecord is the record of a container, next to the one of the docker
// command that follows it. A name has no dot, so this id belongs to no service.
func containerRecord(service string) string { return service + ".container" }
