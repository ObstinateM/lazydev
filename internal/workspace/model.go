// Package workspace finds and reads workspace files. The model it returns
// keeps the position of what it read, so that a later check can point at the
// right line.
package workspace

import "github.com/ObstinateM/lazydev/internal/expand"

// Workspace is the content of one workspace file, with that of the files that it
// includes.
type Workspace struct {
	// ID depends only on the path of the file, so it survives a change of
	// name and separates two workspaces that share one.
	ID   string
	Name string
	// File is the absolute path of the file, with symbolic links resolved.
	File string
	// Shell is a prefix for the commands of the services of this file, or "".
	Shell Field[string]
	// Services are in the order of the file, then come those of the includes.
	// Their names are all different.
	Services []*Service
	// Includes has every other file that the services come from.
	Includes []Include
	// Presets are in the order of the file too.
	Presets []*Preset
	// Preset is the name of the default one, or not set. See DefaultPreset.
	Preset Field[string]
	// Locals are the local files that were read: the one of this file, then those
	// of the includes.
	Locals []string
	// Secrets names the variables, and the keys of set, whose values are hidden.
	// Those of the includes are there too.
	Secrets []Field[string]
}

// Service is one entry of `services`.
type Service struct {
	// ID is made of the file that defines the service and of its name. So it is
	// the same in every workspace that includes this file.
	ID   string
	Name string
	// File is the workspace file that the service belongs to, which may be an
	// included one.
	File string
	// Pos is where the service is defined: in File, or in the local file of it.
	Pos Pos
	// Origin is the name of the workspace in that file.
	Origin string

	// Dir is the absolute folder that the command runs in, or "" for an image.
	Dir     string
	Path    Field[string]
	Command Field[string]
	// Shell is the one of the workspace when the service does not set its own.
	Shell Field[string]
	Port  Field[int]
	// Env has the variables, whose values may refer to other services.
	Env map[string]Field[expand.Text]
	// Files are written before each start.
	Files []*File
	// scope is what its texts can refer to.
	scope scope
	// Container is empty for a service that runs a command of this machine.
	Container

	// Config is the default config, or not set.
	Config Field[string]
	// Configs has Default, then those of the file in its order. Every definition
	// of the service has them all.
	Configs []*Config
	// Using is the config that this definition has.
	Using *Config

	// Mode is the default mode, or not set.
	Mode Field[string]
	// Remotes are in the order of the file.
	Remotes []Remote

	// Type is "service", "task", "seed" for a Seed, or not set.
	Type Field[string]
	// AllowRemote lets a task run when it uses something remote.
	AllowRemote Field[bool]
	// Infra puts the service with the infrastructure, or with the apps when it
	// is false. See IsInfra.
	Infra Field[bool]
	// DependsOn has the names of services of the same workspace.
	DependsOn []Field[string]
	// Serves tells whether another service has this one in its depends_on, with
	// at least one of its configs.
	Serves bool
	Ready  Ready
	// Restart is "no", "on-failure" or not set.
	Restart Field[string]
	// OnChange is "restart", "none" or not set. See RestartsOnChange.
	OnChange Field[string]
}

// IsTask tells whether the command is meant to end.
func (s *Service) IsTask() bool { return s.Type.Value == task || s.Type.Value == seed }

// RestartsOnFailure tells whether LazyDev starts the service again by itself
// after a failure.
func (s *Service) RestartsOnFailure() bool { return s.Restart.Value == onFailure }

// Field is a value read from a file, with its position.
type Field[T any] struct {
	Value T
	Pos   Pos
}

// IsSet tells whether the file gave this value.
func (f Field[T]) IsSet() bool { return f.Pos.Line > 0 }

// Service returns the service with this name, or nil.
func (w *Workspace) Service(name string) *Service {
	for _, service := range w.Services {
		if service.Name == name {
			return service
		}
	}
	return nil
}
