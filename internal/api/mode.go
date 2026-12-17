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
	SwitchOptions
}
