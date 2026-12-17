package engine

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/supervisor"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// A switch brings a new choice to what runs, in this order:
//
//  1. What becomes necessary starts. Nothing else moves until it is ready.
//  2. The services that would receive something else stop, and start again in
//     the order of their needs. One that needs something of step 1 that did not
//     become ready keeps running as it is. One that does not restart on a change
//     gets its files instead.
//  3. What became useless stops, and so does what left this machine, except for
//     what a service that keeps its old configuration still uses.
//
// A workspace has one switch at a time, which runs aside. A choice made in the
// meantime takes over what is left of it. Each step looks at the choices and at
// the processes of its own moment. So the last choice wins, and a service that
// did not stop yet, or did not start again yet, skips those in between.

// switching is the state of the switches of a workspace. The mu of the engine
// protects it.
type switching struct {
	// turn is the choice under way, or nil. following tells that a goroutine
	// looks after the turns.
	turn      *turn
	following bool
	// halted has the ids of the services that a switch stopped and starts again.
	halted map[string]bool
	// shifts is what the choices changed and did not bring to the services yet,
	// by id.
	shifts map[string]shift
	// stuck says why a service keeps its old configuration, by id.
	stuck map[string]string
}

// turn is the way of one choice to what runs. The mu of the engine protects the
// fields after over.
type turn struct {
	ctx    context.Context
	cancel context.CancelFunc
	// given is the environment of the client, for what starts because of the
	// choice. What starts again keeps the one that it had.
	given api.Environment
	// over is closed when nothing is left to do, or when another turn took the
	// rest.
	over chan struct{}

	// work has the ids of the services that the choice reaches.
	work map[string]bool
	// asked and joined have the ids of those that the request also starts, as in
	// launch.
	asked, joined map[string]bool
	// next is what it is about to do, by id.
	next map[string]api.Next
	// started has the ids of what it started, and steps what it did.
	started   []string
	steps     []api.Step
	failures  []api.Failure
	overtaken bool
}

// begins makes a turn the one of its workspace. The caller holds the workspace.
func (e *Engine) begins(id string, t *turn) *turn {
	t.ctx, t.cancel = context.WithCancel(context.Background())
	t.over, t.next = make(chan struct{}), map[string]api.Next{}
	e.mu.Lock()
	defer e.mu.Unlock()
	o := e.opened[id]
	if last := o.turn; last != nil {
		t.work, t.asked, t.joined = union(t.work, last.work), union(t.asked, last.asked), union(t.joined, last.joined)
		if t.given == nil {
			t.given = last.given
		}
		o.interrupt()
	}
	if e.closing {
		t.end()
		return t
	}
	o.turn = t
	if !o.following {
		o.following = true
		e.followers.Go(func() { e.follow(o) })
	}
	return t
}

// end tells everybody that the turn does nothing more. It is called once.
func (t *turn) end() {
	t.cancel()
	close(t.over)
}

// interrupt ends the switch under way, because another request takes its place.
// e.mu is held.
func (o *opened) interrupt() {
	if o.turn != nil {
		o.turn.overtaken = true
		o.turn.end()
		o.turn = nil
	}
}

func union(a, b map[string]bool) map[string]bool {
	all := map[string]bool{}
	maps.Copy(all, a)
	maps.Copy(all, b)
	return all
}

func set(services []*workspace.Service) map[string]bool {
	all := map[string]bool{}
	for _, s := range services {
		all[s.ID] = true
	}
	return all
}

// follow carries out the turns of a workspace, one after the other.
func (e *Engine) follow(o *opened) {
	for {
		e.mu.Lock()
		t, id := o.turn, o.definition.ID
		o.following = t != nil
		e.mu.Unlock()
		if t == nil {
			return
		}
		e.carry(o, t)
		e.mu.Lock()
		if o.turn == t {
			o.turn = nil
			t.end()
		}
		e.mu.Unlock()
		e.changed(id)
	}
}

// abandon gives up what a switch had left to do for some services, or for all of
// them without any: the user wants something else for them. The caller holds the
// workspace.
func (e *Engine) abandon(id string, services []*workspace.Service) {
	e.mu.Lock()
	defer e.mu.Unlock()
	o := e.opened[id]
	if len(services) == 0 {
		o.interrupt()
		o.forget()
		return
	}
	for _, s := range services {
		delete(o.halted, s.ID)
		delete(o.shifts, s.ID)
		delete(o.stuck, s.ID)
		if o.turn != nil {
			delete(o.turn.work, s.ID)
			delete(o.turn.asked, s.ID)
			delete(o.turn.joined, s.ID)
			delete(o.turn.next, s.ID)
		}
	}
}

// plot is what a turn is about to do, as of one moment.
type plot struct {
	plan  plan
	deeds map[string]deed
	// work, asked, joined and halted are those of the turn and of its workspace.
	work, asked, joined, halted map[string]bool
}

func (e *Engine) plot(o *opened, t *turn) plot {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.planOf(o)
	return plot{
		plan: p, deeds: e.deeds(o, p, o.shifts, t.work),
		work: maps.Clone(t.work), asked: maps.Clone(t.asked), joined: maps.Clone(t.joined), halted: maps.Clone(o.halted),
	}
}

// those returns the services with one of these acts, in the order of the file.
func (w plot) those(acts ...act) []*workspace.Service {
	return w.among(func(s *workspace.Service) bool { return slices.Contains(acts, w.deeds[s.ID].act) })
}

func (w plot) among(keep func(*workspace.Service) bool) []*workspace.Service {
	return slices.DeleteFunc(slices.Clone(w.plan.Services), func(s *workspace.Service) bool { return !keep(s) })
}

// carry does one turn. It gives up when another request took over.
func (e *Engine) carry(o *opened, t *turn) {
	begun, ok := e.prepare(o, t)
	if !ok {
		return
	}
	e.supervisor.Settle(t.ctx, begun)
	again, stuck, ok := e.halt(o, t, begun)
	if !ok {
		return
	}
	// A stop can take long. The choices may change in the meantime, and these
	// services then start with the last ones.
	failed := e.supervisor.Halt(idsOf(again))
	stops, w, ok := e.resume(o, t, stuck, failuresOf(again, failed))
	if !ok {
		return
	}
	e.stop(t, w, stops)

	defer e.hold(w.plan.ID)()
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, s := range stops {
		if t.ctx.Err() == nil {
			delete(o.shifts, s.ID)
		}
	}
}

// enter holds the workspace for one step of a turn, unless the turn does not
// count any more.
func (e *Engine) enter(o *opened, t *turn) (release func(), ok bool) {
	release = e.hold(o.definition.ID)
	if t.ctx.Err() != nil || e.supervisor.Stopping() {
		release()
		return nil, false
	}
	return release, true
}

// prepare starts what becomes necessary, and what the request starts. It returns
// the ids of what must be ready before the rest.
func (e *Engine) prepare(o *opened, t *turn) (begun []string, ok bool) {
	release, ok := e.enter(o, t)
	if !ok {
		return nil, false
	}
	defer release()
	w := e.plot(o, t)
	p := w.plan
	e.lookForGit(p, p.Services)
	if e.refresh(p, w.work, t.given) != nil {
		return nil, false
	}
	moving := w.among(func(s *workspace.Service) bool { return w.deeds[s.ID].act == restart || w.halted[s.ID] && p.starts(s) })
	// What uses a service that restarts comes after it.
	early := w.starting(func(s *workspace.Service) bool {
		return !slices.ContainsFunc(p.reach([]string{s.Name}, func(name string) []string { return used(p, name) }),
			func(other *workspace.Service) bool { return slices.Contains(moving, other) })
	})
	// A mock often has the port of what it replaces. Then both cannot run.
	e.stop(t, w, slices.DeleteFunc(w.those(leave, idle), func(s *workspace.Service) bool {
		port := e.supervisor.Status(s.ID).Spec.Port
		return port == 0 || !slices.ContainsFunc(slices.Concat(early.asked, early.joined), func(other *workspace.Service) bool {
			return other.Port.Value == port
		})
	}))
	if begun, ok = e.launchFor(t, w, early); !ok {
		return nil, false
	}
	e.mu.Lock()
	for _, s := range p.Services {
		switch w.deeds[s.ID].act {
		case restart:
			t.next[s.ID] = api.NextRestart
		case update:
			t.next[s.ID] = api.NextUpdate
		case leave, idle:
			if e.up(o, s) {
				t.next[s.ID] = api.NextStop
			}
		}
	}
	e.mu.Unlock()
	e.changed(p.ID)
	return begun, true
}

// starting returns what a switch starts because it becomes necessary, and what
// the request asked for in addition.
func (w plot) starting(keep func(*workspace.Service) bool) launch {
	return launch{
		asked: w.among(func(s *workspace.Service) bool { return w.asked[s.ID] && w.plan.starts(s) && keep(s) }),
		joined: w.among(func(s *workspace.Service) bool {
			return (w.joined[s.ID] && w.plan.starts(s) || w.deeds[s.ID].act == start) && !w.asked[s.ID] && keep(s)
		}),
	}
}

// launchFor starts services for a turn, and notes those that this brought up.
func (e *Engine) launchFor(t *turn, w plot, l launch) (started []string, ok bool) {
	if len(l.asked)+len(l.joined) == 0 {
		return nil, true
	}
	l.given = t.given
	running := func(s *workspace.Service) bool { return e.supervisor.Status(s.ID).State.Active() }
	down := w.among(func(s *workspace.Service) bool { return !running(s) })
	started, err := e.start(w.plan, l)
	if err != nil {
		return nil, false
	}
	e.mu.Lock()
	t.started = append(t.started, started...)
	for _, id := range started {
		delete(t.asked, id)
		delete(t.joined, id)
	}
	e.mu.Unlock()
	for _, s := range down {
		// The answer to a start already says what starts.
		if len(w.asked)+len(w.joined) == 0 && slices.Contains(started, s.ID) && running(s) {
			e.note(t, s, api.StepStarted, e.whyStarted(w, s))
		}
	}
	return started, true
}

// whyStarted names those that run and use a service.
func (e *Engine) whyStarted(w plot, s *workspace.Service) string {
	var names []string
	for _, other := range w.plan.Services {
		if other != s && w.plan.starts(other) && slices.Contains(used(w.plan, other.Name), s.Name) &&
			(e.isUp(w.plan.ID, other) || w.deeds[other.ID].act == start) {
			names = append(names, other.Name)
		}
	}
	switch len(names) {
	case 0:
		return "because it is local now"
	case 1:
		return "because " + names[0] + " uses it"
	}
	return "because " + joinNames(names) + " use it"
}

// halt chooses the services to restart, and tells that they come back. stuck has
// the ids of those that keep running as they are.
func (e *Engine) halt(o *opened, t *turn, begun []string) (again []*workspace.Service, stuck []string, ok bool) {
	release, ok := e.enter(o, t)
	if !ok {
		return nil, nil, false
	}
	defer release()
	w := e.plot(o, t)
	// What had to be ready can take long, and git may follow a file since then.
	e.lookForGit(w.plan, w.those(restart, update))
	stuck = e.stuckOn(o, t, w, begun)
	again = slices.DeleteFunc(w.those(restart), func(s *workspace.Service) bool { return slices.Contains(stuck, s.ID) })
	e.mu.Lock()
	for _, s := range again {
		o.halted[s.ID] = true
	}
	e.mu.Unlock()
	return again, stuck, true
}

// stuckOn returns the ids of the services that could not start again, so that
// they keep what they have. The failures of the turn say why.
func (e *Engine) stuckOn(o *opened, t *turn, w plot, begun []string) []string {
	var ids []string
	for _, s := range w.those(restart, update) {
		if w.halted[s.ID] {
			continue // it is down already
		}
		reason := e.unstartable(w.plan, s)
		for _, need := range w.plan.reach([]string{s.Name}, func(name string) []string {
			if name == s.Name || slices.Contains(begun, w.plan.Service(name).ID) {
				return used(w.plan, name)
			}
			return nil
		}) {
			if status := e.supervisor.Status(need.ID); need != s && slices.Contains(begun, need.ID) && !status.Ready {
				reason = need.Name + " " + lost(status.State)
			}
		}
		e.mu.Lock()
		delete(o.stuck, s.ID)
		if reason != "" {
			o.stuck[s.ID] = reason
		}
		e.mu.Unlock()
		if reason != "" {
			ids = append(ids, s.ID)
			e.fail(t, s, "still runs with its old configuration, because "+reason)
		}
	}
	return ids
}

// lost says what became of a service that should be ready.
func lost(state api.State) string {
	switch state {
	case api.StateFailed:
		return "failed"
	case api.StateStopped:
		return "was stopped"
	}
	return "is not ready"
}

// resume starts the halted services again, then what had to wait for them, and
// tells the others what changed. It returns the services that can stop now.
func (e *Engine) resume(o *opened, t *turn, stuck []string, unstopped []api.Failure) (stops []*workspace.Service, w plot, ok bool) {
	release, ok := e.enter(o, t)
	if !ok {
		return nil, w, false
	}
	defer release()
	e.mu.Lock()
	for _, failure := range unstopped {
		t.failures = append(t.failures, failure)
		maps.DeleteFunc(o.halted, func(id string, _ bool) bool { return e.supervisor.Status(id).State == api.StateFailed })
	}
	e.mu.Unlock()

	w = e.plot(o, t)
	old := map[string][]string{}
	again := w.among(func(s *workspace.Service) bool {
		status, d := e.supervisor.Status(s.ID), w.deeds[s.ID]
		old[s.ID] = received(outdated(w.plan, s, status.Spec))
		// Somebody else may have started it, or stopped it.
		return w.halted[s.ID] && status.State == api.StateStopping && w.plan.starts(s) && d.act != idle
	})
	e.mu.Lock()
	clear(o.halted)
	e.mu.Unlock()
	if len(again) > 0 {
		if _, ok = e.launchFor(t, w, launch{asked: again, restart: true, keep: true}); !ok {
			return nil, w, false
		}
		for _, s := range again {
			reason := "because its configuration changed"
			if len(old[s.ID]) > 0 {
				reason = "for " + joinNames(old[s.ID])
			}
			e.note(t, s, api.StepRestarted, reason)
		}
	}
	begun := func(s *workspace.Service) bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return slices.Contains(t.started, s.ID)
	}
	if _, ok = e.launchFor(t, w, w.starting(func(s *workspace.Service) bool { return !begun(s) })); !ok {
		return nil, w, false
	}

	for _, s := range w.those(update) {
		if !slices.Contains(stuck, s.ID) {
			e.rewrite(t, w, s)
		}
	}
	for _, s := range w.those(spare) {
		e.note(t, s, api.StepLeft, w.left(s))
	}
	e.adopt(o, w)
	kept := e.inUse(stuck)
	for _, s := range w.among(func(s *workspace.Service) bool {
		return slices.Contains([]act{leave, idle}, w.deeds[s.ID].act) || w.halted[s.ID] && !w.plan.starts(s)
	}) {
		if !kept[s.ID] {
			stops = append(stops, s)
		} else if w.deeds[s.ID].act == leave {
			e.fail(t, s, "still runs on this machine, because a service that keeps its old configuration uses it")
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, s := range w.plan.Services {
		d := w.deeds[s.ID]
		ready := d.act != start || e.supervisor.Status(s.ID).Ready || !slices.Contains(t.started, s.ID)
		if w.work[s.ID] && !slices.Contains(stuck, s.ID) && ready && len(d.rest) == 0 && !slices.Contains([]act{leave, idle, spare}, d.act) {
			delete(o.shifts, s.ID)
		}
	}
	return stops, w, true
}

// rewrite writes the files of a service that does not restart for them.
func (e *Engine) rewrite(t *turn, w plot, s *workspace.Service) {
	shown, secrets := rewritten(w.plan, s, e.supervisor.Status(s.ID).Spec)
	if err := e.supervisor.Rewrite(s.ID, written(w.plan, s), shown, secrets); err != nil {
		e.fail(t, s, "its files are as before: "+err.Error())
		return
	}
	d := w.deeds[s.ID]
	names := slices.DeleteFunc(slices.Clone(d.old), func(name string) bool { return slices.Contains(d.rest, name) })
	e.note(t, s, api.StepUpdated, "wrote "+joinNames(names)+" while it runs")
	if len(d.rest) > 0 {
		e.note(t, s, api.StepLeft, w.left(s))
	}
}

// left says why a service is left to the user.
func (w plot) left(s *workspace.Service) string {
	d := w.deeds[s.ID]
	switch {
	case !s.Volatile():
		return fmt.Sprintf("with its old %s, because its on_change is none", joinNames(d.rest))
	case len(d.old) == 0:
		return "although nothing needs it any more, because it has no data: a stop would lose what it holds"
	}
	return fmt.Sprintf("with its old %s, because it has no data: a restart would lose what it holds", joinNames(d.rest))
}

// adopt gives to the services that go on what their processes do not receive:
// what they need now, and how to find out that they are ready. Otherwise their
// next automatic restart would wait for something that left this machine.
func (e *Engine) adopt(o *opened, w plot) {
	for _, s := range e.led(w.plan.ID, w.plan.Services) {
		e.mu.Lock()
		up, stuck := e.up(o, s), o.stuck[s.ID] != ""
		e.mu.Unlock()
		if !up || stuck || !w.plan.starts(s) {
			continue
		}
		spec, now := e.supervisor.Status(s.ID).Spec, settingsByName(s)
		// Otherwise the file changed, and this waits for the user.
		sameNeeds := spec.Written["depends_on"] == now["depends_on"]
		old := outdated(w.plan, s, spec)
		whole := w.work[s.ID] && len(received(old)) == 0 && !maps.Equal(spec.Written, now)
		waits, uses := waitsFor(w.plan, s), usedIDs(w.plan, s)
		if !whole && (!sameNeeds || slices.Equal(spec.Needs, waits) && slices.Equal(spec.Uses, uses)) {
			continue
		}
		e.supervisor.Amend(s.ID, func(spec *supervisor.Spec) {
			if sameNeeds {
				spec.Needs, spec.Uses = waits, uses
			}
			if whole {
				spec.Written, spec.Ready = now, readiness(s)
			}
		})
	}
}

// refresh gives the new choices to the services that wait, for another one or
// for their next automatic restart. They have received nothing yet, so this
// costs no restart. The caller holds the workspace.
func (e *Engine) refresh(p plan, work map[string]bool, given api.Environment) error {
	var waiting []*workspace.Service
	for _, s := range e.led(p.ID, p.Services) {
		if spec := e.supervisor.Status(s.ID).Spec; e.pending(s) && p.starts(s) &&
			(work[s.ID] && len(outdated(p, s, spec)) > 0 || !slices.Equal(spec.Needs, waitsFor(p, s))) {
			waiting = append(waiting, s)
		}
	}
	if len(waiting) == 0 {
		return nil
	}
	_, err := e.start(p, launch{asked: waiting, given: given, keep: true})
	return err
}

// stop ends the use of services for a turn, and notes those that ended.
func (e *Engine) stop(t *turn, w plot, services []*workspace.Service) {
	if len(services) == 0 {
		return
	}
	failures := e.leave(w.plan.ID, services)
	e.mu.Lock()
	t.failures = append(t.failures, failures...)
	e.mu.Unlock()
	for _, s := range services {
		if e.supervisor.Status(s.ID).State != api.StateStopped {
			continue // it goes on for another workspace, or it resists
		}
		reason := "because nothing needs it any more. To keep it: lazydev up " + s.Name
		if where := elsewhere(w.plan, s); where != "" {
			reason = "because it is " + where + " now"
		} else if skipped := w.plan.skipped(s); skipped != "" {
			reason = "because " + skipped
		}
		e.note(t, s, api.StepStopped, reason)
	}
}

func (e *Engine) note(t *turn, s *workspace.Service, action api.StepAction, reason string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(t.next, s.ID)
	t.steps = append(t.steps, api.Step{Service: s.Name, Action: action, Reason: reason})
	e.log.Info("switch", "service", s.Origin+"/"+s.Name, "action", action, "reason", reason)
}

func (e *Engine) fail(t *turn, s *workspace.Service, message string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(t.next, s.ID)
	t.failures = append(t.failures, api.Failure{Service: s.Name, Message: message})
	e.log.Warn("switch", "service", s.Origin+"/"+s.Name, "failure", message)
}

// outcome waits for the end of a turn, then for what it started, and says where
// everything is. After a moment it answers in any case.
func (e *Engine) outcome(ctx context.Context, target selection, t *turn, waitMS *int) (api.ActionResult, error) {
	ctx, cancel := moment(ctx, waitMS)
	defer cancel()
	select {
	case <-t.over:
	case <-ctx.Done():
	}
	e.mu.Lock()
	started, overtaken := slices.Clone(t.started), t.overtaken
	e.mu.Unlock()
	if overtaken {
		started = nil // the other request answers for them
	}
	e.supervisor.Settle(ctx, started)
	result, err := e.answer(ctx, e.again(target), started)
	if err != nil {
		return result, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	result.Steps, result.Overtaken = append(result.Steps, t.steps...), overtaken
	if !overtaken {
		// The turn knows better what a failure means.
		result.Failures = slices.Concat(t.failures, slices.DeleteFunc(result.Failures, func(f api.Failure) bool {
			return slices.ContainsFunc(t.failures, func(said api.Failure) bool { return said.Service == f.Service })
		}))
	}
	return result, nil
}

func idsOf(services []*workspace.Service) []string {
	ids := make([]string, len(services))
	for i, s := range services {
		ids[i] = s.ID
	}
	return ids
}

// stuckWarning says why a switch left a service as it was, or "".
func stuckWarning(p plan, s *workspace.Service, reason string, status supervisor.Status) string {
	if reason == "" || !status.State.Active() || len(received(outdated(p, s, status.Spec))) == 0 {
		return ""
	}
	return fmt.Sprintf("%s still runs with its old configuration, because %s. To try again: lazydev restart %[1]s",
		s.Name, strings.ReplaceAll(reason, "\n", " "))
}
