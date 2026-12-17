package supervisor

import (
	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/files"
	"github.com/ObstinateM/lazydev/internal/secret"
)

// specOf returns the spec of a life, with its amendments.
func (s *Supervisor) specOf(l *life) Spec {
	s.mu.Lock()
	defer s.mu.Unlock()
	return l.spec
}

// Amend changes what is known of a service that goes on, without touching its
// process. It is for what the process did not receive, such as its needs. The
// next automatic restart uses it.
func (s *Supervisor) Amend(id string, change func(*Spec)) {
	held, release := s.hold([]string{id})
	defer release()
	if l := held[id].life; l != nil {
		s.update(id, func(status *Status) {
			change(&l.spec)
			change(&status.Spec)
		})
	}
}

// Rewrite gives the files of a service their new content while it runs. One that
// is already right is not written. After an error, the service still counts as
// having its old files. shown and secrets are for the spec with these files: they
// count from before the write, since the program can print at once what it reads.
func (s *Supervisor) Rewrite(id string, now []files.File, shown map[string]string, secrets secret.Values) error {
	held, release := s.hold([]string{id})
	defer release()
	l := held[id].life
	if l == nil || s.Stopping() {
		return nil
	}
	old := s.specOf(l)
	set := func(status *Status, files []files.File, shown map[string]string) {
		for _, spec := range []*Spec{&l.spec, &status.Spec} {
			spec.Files, spec.Shown, spec.Secrets = files, shown, old.Secrets.And(secrets)
		}
	}
	// Right before its process exists, a run writes the files that it began with.
	// After that, only the next run writes, and it takes what is set here. Both
	// the question and the answer are under the same lock, so no run fits in
	// between.
	if s.until(l.ctx, func() bool {
		status := &held[id].status
		if status.State == api.StateStarting && status.PID == 0 {
			return false
		}
		set(status, now, shown)
		return true
	}) != nil {
		return nil // it is over
	}
	s.options.Output.Hide(id, secrets)
	err := s.options.Files.Write(now)
	s.update(id, func(status *Status) {
		if err != nil {
			set(status, old.Files, old.Shown)
		}
	})
	return err
}
