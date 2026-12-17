package engine

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/ObstinateM/lazydev/internal/supervisor"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// outdated names what a service was started with and would not be any more now,
// or the other way round. Only what comes from the workspace counts: the
// environment of two terminals is never the same.
func outdated(p plan, s *workspace.Service, received supervisor.Spec) []string {
	if !p.local(s) {
		return []string{"mode"}
	}
	was, now := cmp.Or(received.Image, &supervisor.Image{}), cmp.Or(image(s), &supervisor.Image{})
	written := settingsByName(s)
	var names []string
	for _, part := range []struct {
		name string
		same bool
	}{
		{"command", received.Command == s.Command.Value},
		{"path", received.Dir == s.Dir},
		{"port", received.Port == s.Port.Value},
		{"shell", received.Shell == s.Shell.Value},
		{"image", was.Name == now.Name},
		{"container_port", was.Port == now.Port},
		{"data", slices.Equal(slices.Sorted(slices.Values(was.Data)), slices.Sorted(slices.Values(now.Data)))},
		{"depends_on", received.Written["depends_on"] == written["depends_on"]},
		{"ready", received.Written["ready"] == written["ready"]},
	} {
		if !part.same {
			names = append(names, part.name)
		}
	}

	before := values(received.Env)
	var changed []string
	for _, v := range variables(p, s) {
		if value, found := before[v.name]; !found || v.problem != "" || value != v.value {
			changed = append(changed, v.name)
		}
		delete(before, v.name)
	}
	changed = slices.AppendSeq(changed, maps.Keys(before))
	slices.Sort(changed)
	return slices.Concat(names, changed, outdatedFiles(p, s, received.Files))
}

// warnings says what may surprise about the services of a selection. Those about
// git come apart, one per service at most.
func (e *Engine) warnings(target selection, sharing map[string]sharing) (all, git []string) {
	p := target.plan
	all, git = append(e.localWarnings(p.Workspace), presetGone(p)...), []string{}
	for _, s := range target.services {
		if p.Service(s.Name) != s {
			continue // it left the file
		}
		if chosen := p.choices.Services[s.Name].Mode; chosen != "" && chosen != p.wanted(s) {
			all = append(all, fmt.Sprintf("the mode %s that was chosen for %s is not in the file any more, so its default applies: %s",
				chosen, s.Name, p.wanted(s)))
		}
		if chosen := p.choices.Services[s.Name].Config; chosen != "" && chosen != s.Using.Name {
			all = append(all, fmt.Sprintf("the config %s that was chosen for %s is not in the file any more, so its default applies: %s",
				chosen, s.Name, s.Using.Name))
		}
		all = append(all, e.sharedWarnings(p, s, sharing[s.ID])...)
		all = append(all, e.fileWarnings(p, s)...)
		if warning := e.gitWarning(p, s); warning != "" {
			git = append(git, warning)
		}
		if !p.starts(s) {
			continue
		}
		status := e.supervisor.Status(s.ID)
		if stuck := stuckWarning(p, s, sharing[s.ID].stuck, status); stuck != "" {
			all = append(all, stuck)
		}
		if problem := e.unstartable(p, s); problem != "" && status.Error != problem {
			all = append(all, fmt.Sprintf("%s cannot start: %s", s.Name, problem))
		}
		if status.State.Active() && sharing[s.ID].uses && len(outdated(p, s, status.Spec)) == 0 {
			all = append(all, e.absent(p, s)...)
		}
		if seed := viewSeed(p, s, status); seed != nil && seed.Skipped != "" && status.Seed.Untold {
			all = append(all, fmt.Sprintf("the seed of %s did not run: %s%s", s.Name, seed.Skipped, seedAdvice(p, s, sharing[s.ID])))
		}
	}
	// The last valid version of a file does not say what the next one will.
	if target.problem == nil && len(target.services) >= len(p.Services) {
		for _, f := range e.leftFiles(p.Workspace) {
			all = append(all, fmt.Sprintf("LazyDev changed %s, and the workspace file does not mention it any more. "+
				"To put the original back: lazydev files restore", f.Path))
		}
	}
	return all, git
}

// absent looks for the services whose address a running one received, and that
// do not run. Those in depends_on are left out, because the state already
// shows them as missing.
//
// A reference without depends_on is no mistake by itself. Two services may use
// each other, and a cycle in depends_on is refused. So only its effect is worth
// a warning.
func (e *Engine) absent(p plan, s *workspace.Service) []string {
	var seen, all []string
	for _, r := range references(p, s) {
		other := p.Service(r.Name)
		if other == s || slices.Contains(seen, r.Name) || slices.Contains(declared(s), r.Name) {
			continue
		}
		seen = append(seen, r.Name)
		if p.local(other) && !e.supervisor.Status(other.ID).State.Active() {
			all = append(all, fmt.Sprintf("%s uses %s, and %s does not run. With %[3]s in its depends_on, they would start together",
				s.Name, r, r.Name))
		}
	}
	return all
}

// values reads variables written as name=value.
func values(env []string) map[string]string {
	all := make(map[string]string, len(env))
	for _, variable := range env {
		name, value, _ := strings.Cut(variable, "=")
		all[name] = value
	}
	return all
}
