package supervisor

import (
	"regexp"
	"slices"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/files"
	"github.com/ObstinateM/lazydev/internal/secret"
)

// Spec is everything needed to run one service.
type Spec struct {
	// ID is stable between two daemons, and safe as a file name.
	ID string
	// Label is the name shown to a person, such as shop/orders.
	Label string
	// Shell is the prefix that the command runs through, or "".
	Shell   string
	Command string
	Dir     string
	// Image replaces Shell, Command and Dir when it is set. The container then
	// receives Env only, and the docker command Inherited only.
	Image *Image
	// Seed fills the data of Image when it is new, or is nil.
	Seed *Seed
	// Inherited comes from the client that asked for the start.
	Inherited api.Environment
	// Env comes from the workspace. It wins over Inherited, and over what Shell
	// sets.
	Env api.Environment
	// Files are written right before each run.
	Files []files.File
	// Problem says why the service cannot start, or "". Nothing is tried then.
	Problem string
	// Port is the port that must be free before the start, or 0.
	Port int

	// Secrets are hidden in what the service prints, and in what is said about it.
	Secrets secret.Values
	// Shown has what may be shown of the values of Env and Files that have a
	// secret. Like Written, it is only kept for later.
	Shown map[string]string

	// Written has parts of the workspace file as text, by key. Nothing here uses
	// them: they only tell later whether the file says something else.
	Written map[string]string
	// Uses has the ids of the services of this machine that it needs, or whose
	// address it received. Nothing here uses them either.
	Uses []string

	// Needs has what must be ready before the start, and stops after.
	Needs []Need
	// Task is true for a command that ends. It is ready once it succeeded, and
	// Ready does not apply.
	Task  bool
	Ready Ready
	// RestartOnFailure starts the service again by itself, with this same spec.
	RestartOnFailure bool
}

// Need is a service that another one depends on.
type Need struct{ ID, Name string }

// Ready says how to know that a run is ready. At most one of the checks is
// set. Without any, the run is ready from its start.
type Ready struct {
	Port    int
	URL     string
	Log     *regexp.Regexp
	Command string
	// Timeout is how long the service has to become ready.
	Timeout time.Duration
}

// environment is all that the command receives. The last value of a variable
// is the one that counts.
func (s Spec) environment() api.Environment {
	given := slices.Concat(s.Inherited, s.Env)
	return slices.Concat(defaults(given), given)
}
