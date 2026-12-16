// Package api defines what the daemon and its clients say to each other. The
// JSON names are a public contract, since `lazydev status --json` prints them:
// add fields, do not rename or remove them. Every field is always present, and
// null means that there is no value.
package api

import "time"

// Daemon describes the running daemon.
type Daemon struct {
	PID       int       `json:"pid"`
	Version   string    `json:"version"`
	Home      string    `json:"home"`
	StartedAt time.Time `json:"started_at"`
}

// OpenRequest says which workspace a client wants. File wins over Name, and
// without either the daemon looks for a lazydev.yaml from Dir upwards.
type OpenRequest struct {
	// Dir is the absolute folder of the client.
	Dir  string `json:"dir"`
	File string `json:"file,omitempty"`
	Name string `json:"name,omitempty"`
}

// Workspace is a workspace file that a client opened, with the live state of
// its services. It is what `lazydev status --json` prints.
type Workspace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	File string `json:"file"`
	// Error is set when the file was edited into something invalid. The rest
	// then describes the last valid version.
	Error    string    `json:"error"`
	Services []Service `json:"services"`
}

// Service is the live state of one service. While it runs, the command, the
// path and the port are those it was started with.
type Service struct {
	Name      string     `json:"name"`
	State     State      `json:"state"`
	PID       *int       `json:"pid"`
	Port      *int       `json:"port"`
	Command   string     `json:"command"`
	Path      string     `json:"path"`
	StartedAt *time.Time `json:"started_at"`
	StoppedAt *time.Time `json:"stopped_at"`
	// ExitCode belongs to the last run that ended. As in a shell, a process
	// killed by signal n gives 128+n.
	ExitCode *int `json:"exit_code"`
	// Error says why the service could not start or be stopped.
	Error string `json:"error"`
}

// State is what a service is doing. Clients must accept states they do not
// know, because later versions add some.
type State string

const (
	// StateStopped: it never ran, or it was stopped on request.
	StateStopped State = "stopped"
	// StateStarting: the start was asked and the process does not exist yet.
	StateStarting State = "starting"
	StateRunning  State = "running"
	// StateStopping: some of its processes are still ending.
	StateStopping State = "stopping"
	// StateExited: it ended by itself, with exit code 0.
	StateExited State = "exited"
	// StateFailed: it ended by itself with another code, or could not start.
	StateFailed State = "failed"
)

// Active tells whether the service has, or is about to have, a process.
func (s State) Active() bool {
	return s == StateStarting || s == StateRunning || s == StateStopping
}

// ActionRequest selects the services that an action is for. Without any, the
// action is for the whole workspace.
type ActionRequest struct {
	Services []string `json:"services,omitempty"`
	// Env is the whole environment of the client, for an action that starts
	// services. Without it, each service keeps the one of its last start.
	Env Environment `json:"env,omitempty"`
}

// ActionResult is the answer to up, down and restart. The workspace lists the
// selected services only.
type ActionResult struct {
	Workspace Workspace `json:"workspace"`
	// Failures has one entry per service that did not do what was asked. The
	// others did.
	Failures []Failure `json:"failures"`
}

// Failure says why an action did not work for one service.
type Failure struct {
	Service string `json:"service"`
	Message string `json:"message"`
}

// Event is one line of the event stream.
type Event struct {
	Type EventType `json:"type"`
	// Workspace is set for EventWorkspace.
	Workspace *Workspace `json:"workspace,omitempty"`
}

// EventType tells what an event is about. Clients must skip the types they do
// not know.
type EventType string

// EventWorkspace carries the whole current state of one workspace, which
// replaces what the client knew about it.
const EventWorkspace EventType = "workspace"
