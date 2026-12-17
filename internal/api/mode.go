package api

// The modes that every service has. The other ones are the names of the remotes
// that the file gives to the service.
const (
	// ModeLocal runs the service on this machine.
	ModeLocal = "local"
	// ModeOff runs nothing, and leaves the service without an address.
	ModeOff = "off"
)

// Mode is one place where a service can run.
type Mode struct {
	Name string `json:"name"`
	// URL is the address of the service in this mode, or "" when it has none.
	URL string `json:"url"`
}

// ModeRequest chooses where services run. The daemon remembers it for this
// workspace, and never writes it to the file.
type ModeRequest struct {
	// Services may only be empty to bring the whole workspace back to the
	// defaults of the file.
	Services []string `json:"services,omitempty"`
	// Mode is one of the modes of each service, or "" for the default one of the
	// file.
	Mode string `json:"mode"`
}

// Config is what a service receives from its workspace file, with the modes of
// this moment. It is the only answer with the values of variables, which may be
// secrets: ask for it when a person wants to see them.
type Config struct {
	Service string `json:"service"`
	// Variables come on top of the environment of the client, by name.
	Variables []Variable `json:"variables"`
}

// Variable is one variable of the workspace file.
type Variable struct {
	Name string `json:"name"`
	// Value is the final value, which a start would give now.
	Value string `json:"value"`
	// Source is the value as the file writes it, with its references.
	Source string `json:"source"`
	// Error says why the variable has no value now. The service cannot start
	// then. It is empty otherwise.
	Error string `json:"error"`
	// Running is the value that the service received when it started, or null
	// when it does not run or did not receive the variable.
	Running *string `json:"running"`
}
