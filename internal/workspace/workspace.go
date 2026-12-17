package workspace

import (
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/ObstinateM/lazydev/internal/expand"
)

// A dot is refused in service names because it separates the service from the
// field in references such as ${billing.url}.
var (
	workspaceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	serviceName   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)
)

var workspaceKeys = []key[Workspace]{
	{"name", decodeName},
	{"shell", func(d *decoder, ws *Workspace, v *yaml.Node) { ws.Shell = d.shell(v, "shell of the workspace") }},
	{"include", decodeInclude},
	{"services", decodeServices},
	{"presets", decodePresets},
	{"preset", func(d *decoder, ws *Workspace, v *yaml.Node) { ws.Preset = d.text(v, "preset") }},
	{"secrets", decodeSecrets},
}

func (d *decoder) workspace(ws *Workspace, root *yaml.Node) {
	decodeKeys(d, ws, root, "the workspace", workspaceKeys)
	for _, service := range ws.Services {
		for _, config := range service.Configs {
			s := config.Service
			s.Origin, s.scope = ws.Name, d.scope()
			if !s.Shell.IsSet() && !s.IsImage() {
				s.Shell = ws.Shell
			}
		}
		if seed := service.Seed; seed != nil {
			seed.scope = d.scope()
			if !seed.Shell.IsSet() {
				seed.Shell = ws.Shell
			}
		}
	}
	d.include(ws)
	d.secrets(ws)
	d.dependencies(ws)
	d.references(ws)
	d.targets(ws)
	d.presets(ws)
	if len(ws.Services) == 0 && len(d.problems) == 0 && !d.incomplete {
		d.fail(root, "the workspace has no services")
	}
}

func decodeName(d *decoder, ws *Workspace, value *yaml.Node) {
	name := d.text(value, "the name of the workspace")
	if !name.IsSet() {
		return
	}
	if !workspaceName.MatchString(name.Value) {
		d.fail(value, "the workspace name %q may only use letters, digits, dots, dashes and underscores", name.Value)
		return
	}
	ws.Name = name.Value
}

func decodeServices(d *decoder, ws *Workspace, value *yaml.Node) {
	// Names become file names, and the disk of a Mac ignores case.
	folded := map[string]string{}
	for _, e := range d.entries(value, "services") {
		name := e.key.Value
		if !serviceName.MatchString(name) {
			d.fail(e.key, "the service name %q may only use letters, digits, dashes and underscores", name)
			continue
		}
		if name == expand.Environment {
			d.fail(e.key, "no service can be named %q, because ${%[1]s.NAME} reads the environment", name)
			continue
		}
		lower := strings.ToLower(name)
		if other, taken := folded[lower]; taken {
			d.fail(e.key, "services %q and %q differ only by upper and lower case", other, name)
			continue
		}
		folded[lower] = name
		ws.Services = append(ws.Services, d.service(ws.File, e))
	}
}
