package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/edit"
	"github.com/ObstinateM/lazydev/internal/expand"
	"github.com/ObstinateM/lazydev/internal/files"
	"github.com/ObstinateM/lazydev/internal/git"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// templates reads each template once, so that a plan never uses two versions of
// the same one.
type templates struct {
	mu   sync.Mutex
	read map[[2]string]template
}

type template struct {
	text expand.Text
	// problem says why the template cannot be used, or "".
	problem string
}

func newTemplates() *templates { return &templates{read: map[[2]string]template{}} }

// maxMistakes is how many mistakes of a template are told at once. A model of a
// shell script can have many ${...} of its own.
const maxMistakes = 10

func (all *templates) get(path string, s *workspace.Service) template {
	all.mu.Lock()
	defer all.mu.Unlock()
	// Services of two files do not see the same names.
	key := [2]string{path, s.File}
	found, known := all.read[key]
	if !known {
		found = readTemplate(path, s)
		all.read[key] = found
	}
	return found
}

func readTemplate(path string, s *workspace.Service) template {
	text, err := s.ReadTemplate(path)
	var problems workspace.Problems
	switch {
	case err == nil:
		return template{text: text}
	case !errors.As(err, &problems):
		return template{problem: err.Error()}
	}
	var mistakes []string
	for _, problem := range problems[:min(len(problems), maxMistakes)] {
		mistakes = append(mistakes, problem.String())
	}
	if more := len(problems) - maxMistakes; more > 0 {
		mistakes = append(mistakes, fmt.Sprintf("and %d more", more))
	}
	return template{problem: strings.Join(mistakes, "\n")}
}

// texts returns what the content of a file comes from. A template that cannot
// be used has none.
func (p plan) texts(s *workspace.Service, f *workspace.File) []expand.Text {
	if f.Template.IsSet() {
		return []expand.Text{p.template(s, f).text}
	}
	return f.Texts()
}

func (p plan) template(s *workspace.Service, f *workspace.File) template {
	return p.templates.get(f.Template.Value, s)
}

// generated is a file of a service, with its values in the current modes.
type generated struct {
	*workspace.File
	// file is what a start writes. It is of no use with a problem.
	file files.File
	// values are the keys of set, or the references of a whole content.
	values []variable
	// problem is why the template cannot be used, or "". The values have their
	// own problems.
	problem string
	// shown is the content with the masked form of each value, for a view.
	shown string
}

// broken tells whether a start would fail before it looks at the target.
func (g generated) broken() bool {
	return g.problem != "" || slices.ContainsFunc(g.values, func(v variable) bool { return v.problem != "" })
}

// generatedFiles returns the files that a service needs in the current modes.
func generatedFiles(p plan, s *workspace.Service) []generated {
	all := make([]generated, len(s.Files))
	for i, f := range s.Files {
		g := generated{File: f, file: files.File{
			Service: s.ID, Dir: s.Dir, Target: f.Target.Value, Format: f.Format, Values: map[string]string{},
		}}
		resolve := func(name string, text expand.Text) string {
			v := p.resolve(s, name, text)
			if !slices.ContainsFunc(g.values, func(other variable) bool { return other.name == name }) {
				g.values = append(g.values, v)
				g.file.Values[name] = v.value
			}
			return v.value
		}
		if f.Source() == "set" {
			for _, setting := range f.Set {
				g.file.Changes = append(g.file.Changes, edit.Change{
					Key: setting.Key, Value: resolve(setting.Name, setting.Value.Value), Kind: setting.Kind, Strict: setting.Strict,
				})
			}
		} else {
			if f.Template.IsSet() {
				g.problem = p.template(s, f).problem
			}
			text := p.texts(s, f)[0]
			// A template can repeat an address thousands of times, for one value.
			seen := map[string]bool{}
			for _, r := range text.References() {
				name := r.String()
				if seen[name] {
					continue
				}
				seen[name] = true
				only, _ := expand.Parse(name)
				resolve(name, only)
			}
			content, _ := text.Resolve(func(r expand.Reference) (string, error) { return p.lookup(s, r) })
			g.file.Content = &content
			g.shown, _ = text.Resolve(func(r expand.Reference) (string, error) {
				for _, v := range g.values {
					if v.name == r.String() {
						return v.shown, nil
					}
				}
				return p.lookup(s, r)
			})
		}
		g.file.Private = slices.ContainsFunc(g.values, func(v variable) bool { return v.secret })
		all[i] = g
	}
	return all
}

// written returns what a start does with the files of a service, also with those
// that only its other configs write.
func written(p plan, s *workspace.Service) []files.File {
	var list []files.File
	for _, g := range generatedFiles(p, s) {
		list = append(list, g.file)
	}
	for _, f := range s.OtherFiles() {
		list = append(list, files.File{Service: s.ID, Dir: s.Dir, Target: f.Target.Value, Original: true})
	}
	return list
}

func targets(all []*workspace.File) []string {
	names := make([]string, len(all))
	for i, f := range all {
		names[i] = f.Target.Value
	}
	return names
}

// unresolved says why a service cannot get what the workspace file gives to it,
// or "". What a start finds in the project is another matter: see unstartable.
func unresolved(p plan, s *workspace.Service) string {
	var problems []string
	all := variables(p, s)
	for _, g := range generatedFiles(p, s) {
		if g.problem != "" && !slices.Contains(problems, g.problem) {
			problems = append(problems, g.problem)
		}
		for _, v := range g.values {
			v.name += " in " + g.file.Target
			all = append(all, v)
		}
	}
	if without := withoutValue(all); without != "" {
		problems = slices.Insert(problems, 0, without)
	}
	return strings.Join(problems, "\n")
}

// unstartable says why a service could not start now, or "".
func (e *Engine) unstartable(p plan, s *workspace.Service) string {
	if problem := unresolved(p, s); problem != "" {
		return problem
	}
	if err := e.files.Check(written(p, s)); err != nil && !errors.Is(err, files.ErrNoFolder) {
		return err.Error()
	}
	return e.exposed(p, s)
}

// outdatedFiles names the files that a start would write in another way than
// the last one, or not any more.
func outdatedFiles(p plan, s *workspace.Service, received []files.File) []string {
	before := map[string]files.File{}
	for _, f := range received {
		if !f.Original {
			before[f.Target] = f
		}
	}
	var names []string
	for _, g := range generatedFiles(p, s) {
		was, found := before[g.file.Target]
		if !found || g.broken() || !was.Equal(g.file) {
			names = append(names, g.file.Target)
		}
		delete(before, g.file.Target)
	}
	return slices.Concat(names, slices.Sorted(maps.Keys(before)))
}

func (e *Engine) viewFile(s *workspace.Service, f *workspace.File, source api.FileSource) api.File {
	status := e.files.Status(s.Dir, f.Target.Value)
	return api.File{
		Target: f.Target.Value, Path: filepath.Join(s.Dir, f.Target.Value), Source: source,
		State: api.FileState(status.State), Git: api.GitState(e.gitState(status.Path)),
	}
}

// viewFiles describes the files of a service, and those that still have
// something from another config.
func (e *Engine) viewFiles(s *workspace.Service) []api.File {
	all := []api.File{}
	for _, f := range s.Files {
		all = append(all, e.viewFile(s, f, api.FileSource(f.Source())))
	}
	for _, f := range s.OtherFiles() {
		if view := e.viewFile(s, f, api.SourceOriginal); view.State != api.FileUntouched {
			all = append(all, view)
		}
	}
	return all
}

// configFiles describes the files of a service with their values. from is the
// config that gives them.
func (e *Engine) configFiles(p plan, s *workspace.Service, from string, was started) []api.ConfigFile {
	all := []api.ConfigFile{}
	for _, view := range e.viewFiles(s) {
		all = append(all, api.ConfigFile{File: view, Values: []api.Variable{}})
	}
	for i, g := range generatedFiles(p, s) {
		file := &all[i] // the others come after
		file.Template, file.Error = g.Template.Value, g.problem
		if !g.broken() {
			if err := e.files.Check([]files.File{g.file}); err != nil {
				file.Error = err.Error()
			}
		}
		if !g.broken() && g.file.Content != nil {
			content := g.shown
			if was.reveal {
				content = *g.file.Content
			}
			file.Content = &content
		}
		for _, v := range g.values {
			value := was.view(g.file.Target, v)
			value.From = from
			file.Values = append(file.Values, value)
		}
	}
	return all
}

// gitWarning says in one line which generated files of a service git may put
// in a commit, or "". A file that receives a secret has a louder warning of its
// own, among the others: see fileWarnings.
func (e *Engine) gitWarning(p plan, s *workspace.Service) string {
	var tracked, untracked []string
	secrets := e.secretsOf(p, s)
	for _, f := range slices.Concat(s.Files, s.OtherFiles()) {
		status := e.files.Status(s.Dir, f.Target.Value)
		if status.State != files.Generated && status.State != files.Edited || len(secrets[f.Target.Value]) > 0 {
			continue
		}
		switch e.gitState(status.Path) {
		case git.Tracked:
			tracked = append(tracked, f.Target.Value)
		case git.Untracked:
			untracked = append(untracked, f.Target.Value)
		}
	}
	switch {
	case len(tracked) > 0 && len(untracked) > 0:
		return fmt.Sprintf("%s: git tracks %s and does not ignore %s, which LazyDev writes, so their values can end up in a commit. "+
			"See: lazydev files %[1]s", s.Name, joinNames(tracked), joinNames(untracked))
	case len(tracked) > 0:
		return fmt.Sprintf("%s: git tracks %s, which LazyDev writes, so the values can end up in a commit. "+
			"To put the originals back before that: lazydev files restore %[1]s", s.Name, joinNames(tracked))
	case len(untracked) > 0:
		them := "it"
		if len(untracked) > 1 {
			them = "them"
		}
		return fmt.Sprintf("%s: git does not ignore %s, which LazyDev writes. Add %s to .gitignore, or the values can end up in a commit",
			s.Name, joinNames(untracked), them)
	}
	return ""
}

// secretsOf returns the files of a service that receive a secret: those of what
// runs, or else those of a start.
func (e *Engine) secretsOf(p plan, s *workspace.Service) map[string][]string {
	if status := e.supervisor.Status(s.ID); status.State.Active() && status.Spec.Problem == "" {
		return receivedSecrets(status.Spec)
	}
	return secretTargets(p, s)
}

// fileWarnings says what else the generated files of a service may do to its
// project.
func (e *Engine) fileWarnings(p plan, s *workspace.Service) []string {
	var all []string
	targets := e.secretsOf(p, s)
	for _, f := range slices.Concat(s.Files, s.OtherFiles()) {
		target, status := f.Target.Value, e.files.Status(s.Dir, f.Target.Value)
		if status.State != files.Generated && status.State != files.Edited {
			continue
		}
		names, state := joinNames(targets[target]), e.gitState(status.Path)
		if names != "" && (state == git.Tracked || state == git.Untracked) {
			// .gitignore alone does nothing for a file that git already follows.
			does, advice := "tracks it", "Take it out of git with git rm --cached and add it to .gitignore"
			if state == git.Untracked {
				does, advice = "does not ignore it", "Add it to .gitignore"
			}
			all = append(all, fmt.Sprintf("%s: A SECRET CAN END UP IN A COMMIT. LazyDev writes %s in %s, and git %s. "+
				"%s before you commit anything", s.Name, names, target, does, advice))
		}
		if !slices.Contains(s.Files, f) && status.State == files.Edited {
			all = append(all, fmt.Sprintf("%s: %s can still have values of another config, because somebody changed it since. "+
				"To put the original back: lazydev files restore %[1]s %[2]s --yes", s.Name, target))
		}
		if status.Replaced != "" {
			instead := "the workspace file"
			if f.Template.IsSet() {
				instead = "its template " + f.Template.Value
			}
			all = append(all, fmt.Sprintf("%s: somebody had changed %s, which LazyDev generates, and the last start replaced these changes. "+
				"A copy is in %s. To change the file for good, edit %s", s.Name, target, status.Replaced, instead))
		}
	}
	return append(all, e.clashes(s)...)
}

// clashes says where two services that run want something else in the same file.
// The loader refuses this inside one workspace. But two workspaces may know
// nothing of each other, or have different modes.
func (e *Engine) clashes(s *workspace.Service) []string {
	var all []string
	here := e.supervisor.Status(s.ID)
	for _, id := range e.files.Sharing(s.ID) {
		there := e.supervisor.Status(id)
		if !here.State.Active() || !there.State.Active() || here.StartedAt.IsZero() || there.StartedAt.IsZero() {
			continue
		}
		for _, f := range here.Spec.Files {
			if !slices.ContainsFunc(there.Spec.Files, f.Clashes) {
				continue
			}
			if here.StartedAt.Before(there.StartedAt) {
				all = append(all, fmt.Sprintf("%s: %s has other values than the ones that it started with, because %s writes the same file, "+
					"and started later. Two targets would give each one its own", s.Name, f.Target, e.otherWriter(s, id, there.Spec.Label)))
			} else {
				all = append(all, fmt.Sprintf("%s: %s had other values for %s, which still runs. Two targets would give each one its own",
					s.Name, f.Target, e.otherWriter(s, id, there.Spec.Label)))
			}
		}
	}
	return all
}

// otherWriter names a service of another workspace file. Two of these often have
// the same names, such as the one of a project and a personal one. The place in
// the file then tells them apart.
func (e *Engine) otherWriter(from *workspace.Service, id, label string) string {
	origin, name, _ := strings.Cut(label, "/")
	text := name + " of the workspace " + origin
	if origin != from.Origin {
		return text
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, o := range e.opened {
		for _, s := range slices.Concat(o.definition.Services, o.removed) {
			if s.ID == id {
				return text + " (" + s.File + ")"
			}
		}
	}
	return text
}

// leftFiles are those that LazyDev changed for a workspace, or for a file that
// it includes, and that no known workspace mentions any more.
func (e *Engine) leftFiles(ws *workspace.Workspace) []files.Status {
	left := e.files.Changed(func(service string) bool {
		from := func(id string) bool { return strings.HasPrefix(service, id+".") }
		return from(ws.ID) || slices.ContainsFunc(ws.Includes, func(i workspace.Include) bool { return from(i.ID) })
	})
	if len(left) == 0 {
		return nil
	}
	all := ws.Services
	e.mu.Lock()
	for _, o := range e.opened {
		if o.definition.ID != ws.ID && (!o.missing || e.running(o)) {
			all = slices.Concat(all, o.definition.Services)
		}
	}
	e.mu.Unlock()
	declared := map[string]bool{}
	for _, s := range all {
		for _, f := range slices.Concat(s.Files, s.OtherFiles()) {
			declared[e.files.Status(s.Dir, f.Target.Value).Path] = true
		}
	}
	return slices.DeleteFunc(left, func(f files.Status) bool { return declared[f.Path] })
}

// Restore gives files their original content back.
func (e *Engine) Restore(id string, request api.RestoreRequest) (api.RestoreResult, error) {
	defer e.hold(id)()
	target, err := e.selection(id, request.Services, false)
	if err != nil {
		return api.RestoreResult{}, err
	}
	result := api.RestoreResult{Files: []api.RestoredFile{}}
	restore := func(service, name string, status files.Status, running bool) {
		if status.State == files.Untouched {
			return
		}
		one := api.RestoredFile{Service: service, Target: name, Path: status.Path, Outcome: api.OutcomeRestored, Running: running}
		done, err := e.files.Restore(status.Path, request.Force)
		switch one.Copy = done.Copy; {
		case errors.Is(err, files.ErrEdited):
			one.Outcome, one.Message = api.OutcomeEdited, err.Error()
		case err != nil:
			one.Outcome, one.Message = api.OutcomeFailed, err.Error()
		case done.Removed:
			one.Outcome = api.OutcomeRemoved
		}
		result.Files = append(result.Files, one)
	}
	var names []string
	for _, s := range target.services {
		for _, f := range slices.Concat(s.Files, s.OtherFiles()) {
			names = append(names, f.Target.Value)
			if request.Target == "" || filepath.Clean(request.Target) == f.Target.Value {
				restore(s.Name, f.Target.Value, e.files.Status(s.Dir, f.Target.Value), e.supervisor.Status(s.ID).State.Active())
			}
		}
	}
	if request.Target != "" && !slices.Contains(names, filepath.Clean(request.Target)) {
		return api.RestoreResult{}, &api.Error{Code: api.CodeBadRequest, Message: fmt.Sprintf(
			"LazyDev writes no file %s there, its files are: %s", strconv.Quote(request.Target), joinNames(names))}
	}
	if len(request.Services) == 0 && request.Target == "" {
		for _, status := range e.leftFiles(target.plan.Workspace) {
			restore("", status.Path, status, false)
		}
	}
	e.changes.add(id)
	return result, nil
}

// askGit looks at what git does with the files of some services, and with other
// paths. The answers
// are kept, because a view must not wait for git.
func (e *Engine) askGit(services []*workspace.Service, others ...string) {
	paths := slices.Clone(others)
	for _, s := range services {
		for _, f := range slices.Concat(s.Files, s.OtherFiles()) {
			if path := e.files.Status(s.Dir, f.Target.Value).Path; path != "" && !slices.Contains(paths, path) {
				paths = append(paths, path)
			}
		}
	}
	if len(paths) == 0 {
		return
	}
	states := git.States(context.Background(), paths)
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, path := range paths {
		e.git[path] = states[path]
	}
}

func (e *Engine) gitState(path string) git.State {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.git[path]
}
