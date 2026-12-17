package api

import "github.com/ObstinateM/lazydev/internal/secret"

// DefaultConfig is the name of the base definition of a service, without any
// of the configs that the file gives it.
const DefaultConfig = "default"

// NamedConfig is one way to set a service up.
type NamedConfig struct {
	Name string `json:"name"`
	// Changes names what the config sets instead of the base: command, files,
	// depends_on, ready, then variables by their name. It is empty for default.
	Changes []string `json:"changes"`
}

// HasConfigs tells whether there is something to choose: every service has
// default.
func (s Service) HasConfigs() bool { return len(s.Configs) > 1 }

// ConfigRequest chooses the config of services. The daemon remembers it for
// this workspace, and never writes it to the file.
type ConfigRequest struct {
	// Services may only be empty to bring the whole workspace back to the
	// defaults of the file.
	Services []string `json:"services,omitempty"`
	// Config is one of the configs of each service, or "" for the default one of
	// the file.
	Config string `json:"config"`
	SwitchOptions
}

// Mask takes the place of a secret in an answer.
const Mask = secret.Mask

// Config is what a service receives from its workspace file, with the modes and
// the configs of this moment. It is the only answer with the values of
// variables. The secrets among them have a mask, unless the request says
// reveal=true: do so when a person asks to see them, and do not keep the answer.
type Config struct {
	Service string `json:"service"`
	// Config is the name of the config that gives these values.
	Config string `json:"config"`
	// Settings are the keys that a config can change besides env, in a fixed
	// order. Those that neither the base nor the config sets are left out.
	Settings []Setting `json:"settings"`
	// Variables come on top of the environment of the client, by name.
	Variables []Variable `json:"variables"`
	// Removed has the variables that the service would not receive now: those of
	// the base that the config takes away, and those that only the running process
	// still has, with "" in From. They have no value.
	Removed []Variable `json:"removed"`
	// Files are written before each start, in the order of the workspace file.
	Files []ConfigFile `json:"files"`
}

// Setting is a key of the service other than env.
type Setting struct {
	// Name is command, files, depends_on or ready.
	Name string `json:"name"`
	// Value is a text for a person.
	Value string `json:"value"`
	// From is the config that sets it, which is default for the base.
	From string `json:"from"`
	// Running is the value that the service started with, or null when it does
	// not run.
	Running *string `json:"running"`
}

// Variable is one variable of the workspace file.
type Variable struct {
	Name string `json:"name"`
	// Value is the final value, which a start would give now.
	Value string `json:"value"`
	// Source is the value as the file writes it, with its references.
	Source string `json:"source"`
	// From is the config that sets it, which is default for the base.
	From string `json:"from"`
	// Error says why the variable has no value now. The service cannot start
	// then. It is empty otherwise.
	Error string `json:"error"`
	// Running is the value that the service received when it started, or null
	// when it does not run or did not receive the variable.
	Running *string `json:"running"`
	// Secret tells that Value, Source or Running has something to hide. Without
	// reveal, they have a mask there.
	Secret bool `json:"secret"`
	// Changed tells that Running is not what a start would give now, which two
	// masks do not show.
	Changed bool `json:"changed"`
}
