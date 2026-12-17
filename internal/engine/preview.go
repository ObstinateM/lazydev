package engine

import (
	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// Options says what each mode and each config of a service would change now.
func (e *Engine) Options(id, service string) (api.Options, error) {
	target, err := e.selection(id, []string{service}, false)
	if err != nil {
		return api.Options{}, err
	}
	p, s := target.plan, target.services[0]
	list := func(names []string, choiceOf func(names []string, name string) choice) api.OptionList {
		options := api.OptionList{
			Options:           []api.Option{},
			DefaultChanges:    e.preview(p, choiceOf([]string{service}, "")),
			AllDefaultChanges: e.preview(p, choiceOf(nil, "")),
		}
		for _, name := range names {
			options.Options = append(options.Options, api.Option{Name: name, Changes: e.preview(p, choiceOf([]string{service}, name))})
		}
		return options
	}
	return api.Options{Mode: list(s.Modes(), choiceOfMode), Config: list(s.ConfigNames(), choiceOfConfig)}, nil
}

// preview says what a choice would do to the services now. It changes nothing.
func (e *Engine) preview(now plan, c choice) []api.Change {
	changes := []api.Change{}
	chosen, err := c.change(selection{plan: now, services: now.about(c)})
	if err != nil {
		return changes
	}
	// Also of the services that the choice is not about.
	sharing := e.sharing(selection{plan: now, services: now.Services})
	e.mu.Lock()
	o := e.opened[now.ID]
	if o == nil { // forgotten since
		e.mu.Unlock()
		return changes
	}
	then := e.planAfter(o, now, c, chosen)
	shifts, work := e.shifts(o, now, then, c)
	deeds := e.deeds(o, then, shifts, work)
	e.mu.Unlock()

	for i, s := range now.Services {
		after, shared := then.Services[i], sharing[s.ID]
		from, to, d := now.settled(s), then.settled(after), deeds[s.ID]
		others := []string{}
		for _, user := range shared.users {
			if user.ID != now.ID {
				others = append(others, user.Name)
			}
		}
		change := api.Change{
			Service: s.Name, FromMode: from.Mode, Mode: to.Mode, FromConfig: from.Config, Config: to.Config,
			Outdated: append([]string{}, d.old...), Keeps: append([]string{}, d.rest...), AlsoFor: []string{}, StaysFor: []string{},
			Starts: d.act == start, Updates: d.act == update, Restarts: d.act == restart,
			Unneeded: d.act == idle || d.act == spare && len(d.old) == 0,
			// With other users, it goes on for them.
			Stops: (d.act == leave || d.act == idle) && len(others) == 0,
		}
		if d.act == restart || d.act == update {
			if change.Problem = e.unstartable(then, after); change.Problem == "" && change.Restarts {
				change.AlsoFor = others
			}
		}
		concerned := from != to || change.Stops || d.act != nothing && d.act != leave && d.act != idle
		status := e.supervisor.Status(s.ID)
		runs := status.State.Active() && status.State != api.StateStopping
		if !runs {
			if what := skips(then, after); what != "" && (from != to || skips(now, s) == "") {
				change.Skips, concerned = what, true
			}
		}
		if then.mode(after) != to.Mode {
			change.StaysFor = others
		} else if runs && from != to && then.starts(after) && shared.starter != nil {
			if _, differs := shared.changes(then, after, status.Spec); len(differs) > 0 {
				change.RunsAs = shared.starter.Name
			}
		}
		if concerned {
			changes = append(changes, change)
		}
	}
	return changes
}

// about returns the services that a choice is about.
func (p plan) about(c choice) []*workspace.Service {
	if len(c.names) == 0 {
		return p.Services
	}
	return p.named(c.names)
}
