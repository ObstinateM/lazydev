package api

// SwitchOptions say how a new mode, config or preset reaches what runs.
//
// What becomes necessary starts first, and is ready before anything else moves.
// Then the services that would receive something else restart, and what became
// useless stops. Nothing else is touched.
type SwitchOptions struct {
	// Env is the whole environment of the client, for the services that start
	// because of the choice. Those that restart keep the one that they have.
	Env Environment `json:"env,omitempty"`
	// WaitMS limits how long the answer waits for the end of it all, as in
	// ActionRequest. The switch goes on after it.
	WaitMS *int `json:"wait_ms,omitempty"`
	// NoRestart only makes the choice. A service that leaves this machine stops,
	// and the others keep what they have: they show as outdated.
	NoRestart bool `json:"no_restart,omitempty"`
}

// Step is something that a switch did to one service.
type Step struct {
	Service string     `json:"service"`
	Action  StepAction `json:"action"`
	// Reason is the rest of the sentence, for a person.
	Reason string `json:"reason"`
}

// StepAction is what happened to the service. Clients must accept others.
type StepAction string

const (
	StepStarted   StepAction = "started"
	StepRestarted StepAction = "restarted"
	StepStopped   StepAction = "stopped"
	// StepUpdated: its files were written while it runs.
	StepUpdated StepAction = "updated"
	// StepLeft: it keeps what it has, and needs a restart by the user.
	StepLeft StepAction = "left"
)

// OnChange is what happens to a service that would receive something else.
type OnChange string

const (
	OnChangeRestart OnChange = "restart"
	// OnChangeNone: its files are written while it runs, and the rest waits for a
	// restart by the user.
	OnChangeNone OnChange = "none"
)

// Next is what the switch under way will do with a service.
type Next string

const (
	NextRestart Next = "restart"
	NextUpdate  Next = "update"
	NextStop    Next = "stop"
)

// Options say what each choice would do now to one service and to the others.
type Options struct {
	Mode   OptionList `json:"mode"`
	Config OptionList `json:"config"`
}

// OptionList has the choices of one kind.
type OptionList struct {
	// Options has every mode, or every config, in the order of the service.
	Options []Option `json:"options"`
	// DefaultChanges is for the service back to what the file says, and
	// AllDefaultChanges for every service of the workspace.
	DefaultChanges    []Change `json:"default_changes"`
	AllDefaultChanges []Change `json:"all_default_changes"`
}

// Option is a mode or a config, with what it would change.
type Option struct {
	Name    string   `json:"name"`
	Changes []Change `json:"changes"`
}
