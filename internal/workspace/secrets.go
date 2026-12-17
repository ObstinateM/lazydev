package workspace

import (
	"slices"

	"go.yaml.in/yaml/v4"
)

// Secret tells whether a variable, or a key of set, is listed under secrets.
func (ws *Workspace) Secret(name string) bool {
	return slices.ContainsFunc(ws.Secrets, func(secret Field[string]) bool { return secret.Value == name })
}

func decodeSecrets(d *decoder, ws *Workspace, value *yaml.Node) {
	if value.Kind != yaml.SequenceNode {
		d.fail(value, "secrets must be a list of names, such as [DB_PASSWORD]")
		return
	}
	for _, item := range value.Content {
		if name := d.text(follow(item), "a name in secrets"); name.IsSet() && !ws.Secret(name.Value) {
			ws.Secrets = append(ws.Secrets, name)
		}
	}
}

// owns tells whether a place is in this file or in its local one, and not in one
// that it includes.
func (d *decoder) owns(pos Pos) bool {
	return pos.File == d.file || d.local != nil && pos.File == d.local.path
}

// secrets refuses a name that nothing has. With a typo, the value that it is
// meant to hide would be on the screen.
func (d *decoder) secrets(ws *Workspace) {
	names := map[string]bool{}
	for _, service := range ws.Services {
		for _, config := range service.Configs {
			for name := range config.Service.Env {
				names[name] = true
			}
		}
		for _, file := range service.allFiles() {
			for _, setting := range file.Set {
				names[setting.Name] = true
			}
		}
		if service.Seed != nil {
			for name := range service.Seed.Env {
				names[name] = true
			}
		}
	}
	for _, secret := range ws.Secrets {
		if d.owns(secret.Pos) && !d.incomplete && !names[secret.Value] {
			d.add(secret.Pos, "secrets has %q, but no service has a variable with this name, nor a key of set. "+
				"LazyDev shows none of the others, so they need no entry", secret.Value)
		}
	}
}
