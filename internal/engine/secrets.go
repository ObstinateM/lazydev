package engine

import (
	"cmp"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/expand"
	"github.com/ObstinateM/lazydev/internal/git"
	"github.com/ObstinateM/lazydev/internal/secret"
	"github.com/ObstinateM/lazydev/internal/supervisor"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// Everything that a view, an event or a log can show goes through the masked
// form of a value, which is made here together with the value. Only Config with
// its reveal gives the value itself.

// environmentOf returns what a service gets from outside its workspace, and what
// its ${env.NAME} read. latest is the environment of the last client that asked
// something about the workspace, or nil.
//
// What runs keeps the environment of its own start. So a look from another
// terminal, where a variable may have another value, changes nothing about it:
// only a restart does. The same goes for a task that is done: otherwise a switch
// from another terminal would run a migration again.
func (e *Engine) environmentOf(service string, latest api.Environment) api.Environment {
	status := e.supervisor.Status(service)
	switch {
	case keepsItsOwn(status):
		return status.Spec.Inherited
	case latest != nil:
		return latest
	case status.Spec.Inherited != nil:
		return status.Spec.Inherited
	}
	return cleaned(os.Environ())
}

func keepsItsOwn(status supervisor.Status) bool {
	return status.State.Active() || status.State == api.StateDone
}

// with returns the plan of a start that a client asked for: every service of it
// gets the environment of this client. Without one, each service has the one
// that environmentOf tells.
func (p plan) with(given api.Environment) plan {
	if given != nil {
		given = cleaned(given)
		p.environment, p.keeps = func(string) api.Environment { return given }, nil
	}
	return p
}

// received keeps the environment of the last client of a workspace, in memory
// only.
func (e *Engine) received(id string, given api.Environment) {
	if given == nil {
		return
	}
	given = cleaned(given)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.latest = given
	if o := e.opened[id]; o != nil {
		o.latest = given
	}
}

func cleaned(given api.Environment) api.Environment {
	return slices.DeleteFunc(slices.Clone(given), func(variable string) bool {
		name, _, _ := strings.Cut(variable, "=")
		return personal(name)
	})
}

// outside gives the value of a ${env.NAME}. As in a shell, a default value also
// replaces an empty one. Without a default, an empty value is a value.
func (p plan) outside(service string, r expand.Reference) (string, error) {
	value, found := "", false
	for _, variable := range p.environment(service) {
		if rest, same := strings.CutPrefix(variable, r.Field+"="); same {
			value, found = rest, true
		}
	}
	switch {
	case r.Default != nil && value == "":
		return *r.Default, nil
	case found:
		return value, nil
	case personal(r.Field):
		return "", fmt.Errorf("LazyDev does not pass %s on to the services", r.Field)
	}
	if p.keeps != nil && p.keeps(service) {
		return "", fmt.Errorf("%s was not set in the terminal that started it", r.Field)
	}
	return "", fmt.Errorf("%s is not set in your environment", r.Field)
}

// mask fills what may be shown of a variable. Around a ${env.NAME}, the rest of
// the text stays readable: the host in an address is what a person looks for. A
// variable that is listed under secrets is hidden as a whole.
func (p plan) mask(s *workspace.Service, v *variable, text expand.Text) {
	v.shown, _ = text.Resolve(func(r expand.Reference) (string, error) {
		if r.IsEnvironment() {
			return secret.Mask, nil
		}
		return p.lookup(s, r)
	})
	if v.problem != "" {
		v.shown = ""
	}
	v.shown, v.shownSource = secret.Address(v.shown), secret.Source(text.Hidden(secret.Mask))
	listed := p.Secret(v.name)
	if listed {
		if v.problem == "" {
			v.shown = secret.Mask
		}
		if !text.OnlyReferences() {
			v.shownSource = secret.Mask
		}
	}
	v.secret = listed || v.shown != v.value
	for _, r := range text.References() {
		if !r.IsEnvironment() {
			continue
		}
		v.secret = true
		if value, err := p.outside(s.ID, r); err == nil && !ordinary[r.Field] && (r.Default == nil || value != *r.Default) {
			v.secrets = append(v.secrets, value)
		}
	}
	if listed {
		v.secrets = append(v.secrets, v.value)
	}
}

// ordinary has the variables of every terminal. They are hidden like the others
// where LazyDev shows a configuration. But what a service prints is full of
// paths, which nobody could use any more without the folder of the user.
var ordinary = map[string]bool{
	"HOME": true, "PWD": true, "OLDPWD": true, "PATH": true, "SHELL": true, "TMPDIR": true, "USER": true, "LOGNAME": true,
}

// shownKey names a value of a service in what the supervisor keeps. target is
// the file that has it, or "" for a variable.
func shownKey(target, name string) string { return target + "\x00" + name }

// hidden returns what may be shown of the values of a service that have a
// secret, and the secrets to hide in the texts of its programs.
func hidden(p plan, s *workspace.Service) (shown map[string]string, secrets []string) {
	shown = map[string]string{}
	keep := func(target string, all []variable) {
		for _, v := range all {
			if v.secret {
				shown[shownKey(target, v.name)] = v.shown
				secrets = append(secrets, v.secrets...)
			}
		}
	}
	keep("", variables(p, s))
	for _, g := range generatedFiles(p, s) {
		keep(g.file.Target, g.values)
	}
	return shown, secrets
}

// rewritten returns the same for a service that gets new files while it runs: its
// variables are still those that it started with.
func rewritten(p plan, s *workspace.Service, received supervisor.Spec) (shown map[string]string, secrets secret.Values) {
	shown, now := hidden(p, s)
	ofVariable := func(key, _ string) bool { return strings.HasPrefix(key, shownKey("", "")) }
	maps.DeleteFunc(shown, ofVariable)
	for key, value := range received.Shown {
		if ofVariable(key, value) {
			shown[key] = value
		}
	}
	return shown, secret.NewValues(now)
}

// lack is a ${env.NAME} without a value, and where it is.
type lack struct {
	place workspace.Pos
	// what names the text that has the reference.
	what, variable string
}

// lacks finds the variables of the environment that a service needs and that
// are not set.
func (p plan) lacks(s *workspace.Service) []lack {
	var all []lack
	look := func(what string, text expand.Text, at func(expand.Reference) workspace.Pos) {
		for _, r := range text.References() {
			if !r.IsEnvironment() {
				continue
			}
			if _, err := p.outside(s.ID, r); err != nil {
				all = append(all, lack{at(r), what, r.Field})
			}
		}
	}
	fixed := func(pos workspace.Pos) func(expand.Reference) workspace.Pos {
		return func(expand.Reference) workspace.Pos { return pos }
	}
	for _, name := range slices.Sorted(maps.Keys(s.Env)) {
		look("variable "+name+" of "+s.Name, s.Env[name].Value, fixed(s.Env[name].Pos))
	}
	for _, f := range s.Files {
		switch f.Source() {
		case "set":
			for _, setting := range f.Set {
				look(setting.Name+" in "+f.Target.Value+" of "+s.Name, setting.Value.Value, fixed(setting.Value.Pos))
			}
		case "content":
			look(f.Target.Value+" of "+s.Name, f.Content.Value, fixed(f.Content.Pos))
		default:
			text := p.template(s, f).text
			look(f.Target.Value+" of "+s.Name, text, func(r expand.Reference) workspace.Pos {
				before := text.String()[:r.Offset]
				start := strings.LastIndexByte(before, '\n') + 1
				return workspace.Pos{File: f.Template.Value, Line: strings.Count(before, "\n") + 1, Column: utf8.RuneCountInString(before[start:]) + 1}
			})
		}
	}
	if s.Seed != nil {
		all = append(all, p.lacks(s.Seed)...)
	}
	return all
}

// incomplete refuses a request as a whole when something that it would start needs
// a variable that the user has not set. It comes before any change, also the one
// of a preset, so nobody has to find out later why half of the services run.
func (e *Engine) incomplete(target selection, request api.UpRequest, restart bool) error {
	p, whole := target.plan, len(request.Services) == 0
	if request.Preset != "" {
		c := choiceOfPreset(request.Preset)
		if chosen, err := c.change(target); err == nil { // another place says why not
			e.mu.Lock()
			p = e.planAfter(e.opened[p.ID], p, c, chosen)
			e.mu.Unlock()
		}
	}
	p = p.with(request.Env)
	runs := func(s *workspace.Service) bool { return e.supervisor.Status(s.ID).State.Active() }
	// again has what would stop and start.
	var first, again []*workspace.Service
	for _, s := range p.Services {
		if named := slices.Contains(request.Services, s.Name); p.starts(s) && (named || whole && runs(s) && !p.shared[s.ID]) && restart {
			again = append(again, s)
		} else if p.starts(s) && named {
			first = append(first, s)
		}
	}
	if whole {
		first = useful(p)
	}
	return p.complete(slices.DeleteFunc(withNeeds(p, slices.Concat(first, again)), func(s *workspace.Service) bool {
		return runs(s) && !slices.Contains(again, s)
	}))
}

// complete finds what incomplete refuses.
func (p plan) complete(starting []*workspace.Service) error {
	refused := &api.Error{Code: api.CodeMissingVariable}
	var lines []string
	first := ""
	for _, s := range starting {
		for _, l := range p.lacks(s) {
			message := fmt.Sprintf("%s needs %s, which is not set in your environment", l.what, l.variable)
			refused.Problems = append(refused.Problems, api.Problem{
				File: l.place.File, Line: l.place.Line, Column: l.place.Column, Message: message, IncludedBy: []api.Place{},
			})
			lines = append(lines, l.place.String()+": "+message)
			if first == "" {
				first = l.variable
			}
		}
	}
	if len(lines) == 0 {
		return nil
	}
	lines = append(lines, fmt.Sprintf("Nothing was started. Set it in this terminal, or write a default value in the file: ${env.%s:-value}", first))
	refused.Message = strings.Join(lines, "\n")
	return refused
}

// secretTargets returns the files of a service that receive a secret, each with
// the names of these values.
func secretTargets(p plan, s *workspace.Service) map[string][]string {
	all := map[string][]string{}
	for _, g := range generatedFiles(p, s) {
		for _, v := range g.values {
			if v.secret {
				all[g.file.Target] = append(all[g.file.Target], v.label())
			}
		}
	}
	return all
}

// receivedSecrets is secretTargets for what a service has now.
func receivedSecrets(received supervisor.Spec) map[string][]string {
	all := map[string][]string{}
	for _, key := range slices.Sorted(maps.Keys(received.Shown)) {
		target, name, _ := strings.Cut(key, "\x00")
		if target == "" {
			continue
		}
		if text, err := expand.Parse(name); err == nil {
			name = text.Hidden(secret.Mask)
		}
		all[target] = append(all[target], name)
	}
	return all
}

// lookForGit asks git about the files that receive a secret, before a start
// decides whether to write them.
func (e *Engine) lookForGit(p plan, services []*workspace.Service) {
	e.askGit(slices.DeleteFunc(slices.Clone(services), func(s *workspace.Service) bool { return len(secretTargets(p, s)) == 0 }))
}

// exposed says why a service must not write one of its files, or "": git tracks
// it, so the next commit could take the secret that it receives. A warning would
// come too late for a person who commits everything.
func (e *Engine) exposed(p plan, s *workspace.Service) string {
	var reasons []string
	targets := secretTargets(p, s)
	for _, target := range slices.Sorted(maps.Keys(targets)) {
		if e.gitState(e.files.Status(s.Dir, target).Path) != git.Tracked {
			continue
		}
		reasons = append(reasons, fmt.Sprintf("%s would receive a secret (%s), and git tracks this file, so a commit could take it. "+
			"Take it out of git with git rm --cached and add it to .gitignore, or tell git to leave your changes out: git update-index --skip-worktree %[1]s",
			target, joinNames(targets[target])))
	}
	return strings.Join(reasons, "\n")
}

// localWarnings says when a local file can end up in a commit.
func (e *Engine) localWarnings(ws *workspace.Workspace) []string {
	all := []string{}
	for _, path := range ws.Locals {
		switch e.gitState(path) {
		case git.Tracked:
			all = append(all, fmt.Sprintf("git tracks %s, which is for your own values and can have secrets. "+
				"Take it out of git with git rm --cached, then add *.local.yaml to .gitignore", path))
		case git.Untracked:
			all = append(all, fmt.Sprintf("git does not ignore %s, which is for your own values and can have secrets. "+
				"Add *.local.yaml to .gitignore, or it can end up in a commit", path))
		}
	}
	return all
}

// started is what a service received when it started, or nothing when it does not
// run.
type started struct {
	spec    supervisor.Spec
	running bool
	// reveal gives the secrets too.
	reveal bool
}

// values returns the variables of the service, or the values of one of its
// files.
func (w started) values(target string) map[string]string {
	if !w.running {
		return nil
	}
	if target == "" {
		return values(w.spec.Env)
	}
	for _, f := range w.spec.Files {
		if f.Target == target {
			return f.Values
		}
	}
	return nil
}

// view is the public form of a variable, or of a value of a file.
func (w started) view(target string, v variable) api.Variable {
	view := api.Variable{Name: v.label(), Value: v.shown, Source: v.shownSource, Error: v.problem, Secret: v.secret}
	if w.reveal {
		view.Name, view.Value, view.Source = v.name, v.value, v.source
	}
	if value, found := w.values(target)[v.name]; found {
		view.Changed = v.problem != "" || value != v.value
		now := ""
		if v.secret {
			now = cmp.Or(v.shown, secret.Mask)
		}
		view.Running, view.Secret = w.shown(target, v.name, value, now)
	}
	return view
}

// shown returns what may be seen of a value that the service has, and whether it
// hides something. now is the masked form of the value that a start would give,
// or "" when that one is no secret: a value that became a secret in the file is
// hidden at once, also where the service got it before.
func (w started) shown(target, name, value, now string) (*string, bool) {
	masked, was := w.spec.Shown[shownKey(target, name)]
	if now == secret.Mask || now != "" && !was {
		masked = secret.Mask
	} else if !was {
		masked = secret.Address(value)
	}
	hides := was || now != "" || masked != value
	if w.reveal {
		return &value, hides
	}
	return &masked, hides
}
