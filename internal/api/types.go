// Package api defines what the daemon and its clients say to each other. The
// JSON names are a public contract, since `lazydev status --json` prints them:
// add fields, do not rename or remove them. Every field is always present, and
// null means that there is no value.
package api

import (
	"slices"
	"time"
)

// Daemon describes the running daemon.
type Daemon struct {
	PID int `json:"pid"`
	// Version is the one of the lazydev program that runs the daemon. A client
	// compares it with its own at each connection.
	Version string `json:"version"`
	// Commit is the full hash of its source, or "" when the build does not know.
	Commit string `json:"commit"`
	Home   string `json:"home"`
	// ConfigDir is the folder of the personal workspaces.
	ConfigDir string    `json:"config_dir"`
	StartedAt time.Time `json:"started_at"`
}

// OpenRequest says which workspace a client wants. File wins over Name, and
// without either the daemon looks for a lazydev.yaml from Dir upwards.
type OpenRequest struct {
	// Dir is the absolute folder of the client.
	Dir  string `json:"dir"`
	File string `json:"file,omitempty"`
	Name string `json:"name,omitempty"`
	// Env is the environment of the client, which ${env.NAME} reads for what does
	// not run. A start has its own.
	Env Environment `json:"env,omitempty"`
}

// Workspace is a workspace file that the daemon knows, with the live state of
// its services. It is what `lazydev status --json` prints.
type Workspace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	File string `json:"file"`
	// Error is why the file cannot be used. The rest then describes the last
	// valid version, which has no services when there was none.
	Error string `json:"error"`
	// Problems has the mistakes of Error, when their place is known. They may be in
	// an included file.
	Problems []Problem `json:"problems"`
	// Missing tells that the file is gone. Only the services that still run are
	// left.
	Missing bool `json:"missing"`
	// Personal tells that the file is in the folder of the personal workspaces,
	// so it is always listed.
	Personal bool `json:"personal"`
	// OpenedAt is when somebody last opened it, or null when that is too long
	// ago or never happened.
	OpenedAt *time.Time `json:"opened_at"`
	// Warnings are texts about what may surprise. Nothing is refused.
	Warnings []string `json:"warnings"`
	// LocalFiles has the paths of the local files that complete the workspace, such
	// as lazydev.local.yaml: the one of its own file, then those of the includes.
	LocalFiles []string `json:"local_files"`
	// GitWarnings say which files that LazyDev writes git may put in a commit,
	// one text per service at most. A file that receives a secret is in Warnings
	// instead, with a louder text.
	GitWarnings []string `json:"git_warnings"`
	// Includes has the other files that the services come from.
	Includes []WorkspaceRef `json:"includes"`
	PresetState
	Services []Service `json:"services"`
}

// Count tells how many services are up, out of those that have something to run
// on this machine. A task that succeeded counts as up, or the count could never
// be full. A service that only runs for other workspaces does not.
func (w Workspace) Count() (up, total int) {
	for _, service := range w.Services {
		switch service.State {
		case StateRemote, StateOff, StateSkipped:
			continue
		case StateRunning, StateDone:
			if w.Uses(service) {
				up++
			}
		}
		total++
	}
	return up, total
}

// Active tells whether something runs for the workspace, or is about to.
func (w Workspace) Active() bool {
	return slices.ContainsFunc(w.Services, func(s Service) bool { return s.State.Active() && w.Uses(s) })
}

// Service is the live state of one service. While it runs, the command, the
// path and the port are those it was started with.
type Service struct {
	// ID is the same in every workspace that shares the service.
	ID   string `json:"id"`
	Name string `json:"name"`
	// File is the one that defines the service, and Origin the name of the
	// workspace in it. They are not those of this workspace when it includes them.
	File   string `json:"file"`
	Origin string `json:"origin"`
	// UsedBy has the workspaces that the service runs for, this one or others.
	UsedBy []WorkspaceRef `json:"used_by"`
	// SharedWith has the other known workspaces with this service, whether they
	// run or not.
	SharedWith []WorkspaceRef `json:"shared_with"`
	// StartedBy is the workspace whose modes and configs the current run has, or
	// null when it does not run or when that workspace does not use it any more.
	StartedBy *WorkspaceRef `json:"started_by"`
	Type      ServiceType   `json:"type"`
	// Tab is where the clients show the service.
	Tab   Tab   `json:"tab"`
	State State `json:"state"`
	// Mode is where the service runs: local, off, or the name of a remote.
	Mode string `json:"mode"`
	// WantedMode is the one that was chosen here, or else the one of the file. It
	// differs from Mode when the service already ran here for another workspace.
	WantedMode string `json:"wanted_mode"`
	// DefaultMode is the one of the file, which applies when nobody chose.
	DefaultMode string `json:"default_mode"`
	// Modes has all those that can be chosen.
	Modes []Mode `json:"modes"`
	// URL is where the other services reach this one in its mode, or "".
	URL string `json:"url"`
	// Config is the way the service is set up: default for its base definition,
	// or the name of one of its configs. DefaultConfig is the one of the file.
	Config        string `json:"config"`
	DefaultConfig string `json:"default_config"`
	// Configs has all those that can be chosen, default first.
	Configs []NamedConfig `json:"configs"`
	// Outdated names what a service that runs was started with, and would not be
	// any more: variables by their name, files by their target, or command, path,
	// port, shell, image, container_port, data, depends_on, ready and mode. A
	// restart applies the new values.
	Outdated []string `json:"outdated"`
	// Differs names in the same way what the service has because another
	// workspace started it, with its own modes and configs. A restart from here
	// changes it for all.
	Differs []string `json:"differs"`
	// Next is what the switch under way will do with the service, or "".
	Next Next `json:"next"`
	// OnChange says what a switch does when the service would receive something
	// else.
	OnChange OnChange `json:"on_change"`
	// Skipped says why a task does not run in the current modes: it would run
	// against something remote. It goes with the state skipped, and is ""
	// otherwise.
	Skipped string `json:"skipped"`
	// Ready tells whether the services that need this one may start.
	Ready bool `json:"ready"`
	// NotReady says why a service that is starting is not ready yet.
	NotReady string `json:"not_ready"`
	// DependsOn has the names written in the file.
	DependsOn []string `json:"depends_on"`
	// Missing has the services that this one needs and that are not ready now:
	// what it waits for while it is waiting, what it lost while it runs.
	Missing []string `json:"missing"`
	// PID is null for an image: its processes belong to Docker.
	PID  *int `json:"pid"`
	Port *int `json:"port"`
	// Image is the Docker image that the service runs, or "" when it runs a
	// command of this machine. Command is then what replaces the one of the
	// image, and Path is "".
	Image string `json:"image"`
	// Container is the name of the container while it runs.
	Container string `json:"container"`
	// Data has the folders of the container that are kept. Only a reset empties
	// them.
	Data []string `json:"data"`
	// Seed is null for a service that has none in the file.
	Seed *Seed `json:"seed"`
	// Files are written by LazyDev before the service starts.
	Files     []File     `json:"files"`
	Command   string     `json:"command"`
	Path      string     `json:"path"`
	StartedAt *time.Time `json:"started_at"`
	StoppedAt *time.Time `json:"stopped_at"`
	// ExitCode belongs to the last run that ended. As in a shell, a process
	// killed by signal n gives 128+n.
	ExitCode *int `json:"exit_code"`
	// Error says why the service failed, or could not be stopped. It is empty
	// when the exit code says it all.
	Error string `json:"error"`
	// Restarts counts the automatic restarts since a client asked for the
	// start. RestartAt is when the next one comes.
	Restarts  int        `json:"restarts"`
	RestartAt *time.Time `json:"restart_at"`
}

// ServiceType tells whether a command is meant to keep running.
type ServiceType string

const (
	TypeService ServiceType = "service"
	// TypeTask is a command that ends, such as a migration.
	TypeTask ServiceType = "task"
)

// State is what a service is doing. Clients must accept states they do not
// know, because later versions add some.
type State string

const (
	// StateStopped: it never ran, or it was stopped on request.
	StateStopped State = "stopped"
	// StateWaiting: it starts as soon as what it needs is ready.
	StateWaiting State = "waiting"
	// StateStarting: it was started and is not ready yet.
	StateStarting State = "starting"
	// StateSeeding: the database runs and its seed fills it. What needs it waits.
	StateSeeding State = "seeding"
	// StateRunning: it runs and is ready. A task is running until it ends.
	StateRunning State = "running"
	// StateRestarting: it failed, and starts again after a delay.
	StateRestarting State = "restarting"
	// StateStopping: some of its processes are still ending.
	StateStopping State = "stopping"
	// StateDone: the task succeeded.
	StateDone State = "done"
	// StateExited: it ended by itself with exit code 0, and is not a task.
	StateExited State = "exited"
	// StateRemote: it is not on this machine, and the others use its address.
	StateRemote State = "remote"
	// StateOff: its mode is off.
	StateOff State = "off"
	// StateSkipped: the task does not run in the current modes, see Skipped.
	// What needs it starts without it.
	StateSkipped State = "skipped"
	// StateFailed: it ended by itself with another code, ended before it was
	// ready, or could not start.
	StateFailed State = "failed"
)

// Active tells whether the service has, or is about to have, a process.
func (s State) Active() bool {
	switch s {
	case StateWaiting, StateStarting, StateSeeding, StateRunning, StateRestarting, StateStopping:
		return true
	}
	return false
}

// ActionRequest selects the services that an action is for. Without any, the
// action is for the whole workspace, except a reset, which takes one name.
type ActionRequest struct {
	Services []string `json:"services,omitempty"`
	// Env is the whole environment of the client, for an action that starts
	// services. Without it, each service keeps the one of its last start.
	Env Environment `json:"env,omitempty"`
	// WaitMS limits how long the answer to an action that starts services waits
	// for them to be ready, or to fail, in milliseconds. The services go on
	// after it. Without it, the daemon gives them a short moment.
	WaitMS *int `json:"wait_ms,omitempty"`
}

// ActionResult is the answer to up, down, restart and reset, and to a choice of
// modes or configs. The workspace lists the selected services and those that a
// start needs, or all of them after a choice.
type ActionResult struct {
	Workspace Workspace `json:"workspace"`
	// Failures has one entry per service that did not do what was asked. The
	// others did, or are still at it.
	Failures []Failure `json:"failures"`
	// Kept has the services that were left as they are for other workspaces.
	Kept []Kept `json:"kept"`
	// Steps has what a choice did so far to what runs, in order.
	Steps []Step `json:"steps"`
	// Replaced has the services that this request started, and that another one
	// stopped since. This is no failure: somebody asked for it.
	Replaced []string `json:"replaced"`
	// Overtaken tells that another choice came since. It takes over what this one
	// had left to do.
	Overtaken bool `json:"overtaken"`
}

// Failure says why an action did not work for one service.
type Failure struct {
	Service string `json:"service"`
	// Code tells a service that failed from one that only needs more time.
	Code    FailureCode `json:"code"`
	Message string      `json:"message"`
	// Logs has the last lines that the service printed, without colours. It is
	// empty when the service did not run, or when the message has them.
	Logs []string `json:"logs"`
}

// FailureCode is the stable name of a kind of failure.
type FailureCode string

const (
	// FailureFailed: the service did not do what was asked, and will not without
	// a change.
	FailureFailed FailureCode = "failed"
	// FailureNotReady: the time was over before the service was ready. It goes on.
	FailureNotReady FailureCode = "not_ready"
)

// Event is one line of the event stream.
type Event struct {
	Type EventType `json:"type"`
	// Workspace is set for EventWorkspace.
	Workspace *Workspace `json:"workspace,omitempty"`
	// Order has the ids of the whole list, for EventOrder.
	Order []string `json:"order,omitempty"`
}

// EventType tells what an event is about. Clients must skip the types they do
// not know.
type EventType string

const (
	// EventWorkspace carries the whole current state of one workspace, which
	// replaces what the client knew about it.
	EventWorkspace EventType = "workspace"
	// EventOrder says which workspaces are in the list, and in which order. One
	// that is not there has left it.
	EventOrder EventType = "order"
)
