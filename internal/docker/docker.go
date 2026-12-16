// Package docker runs containers through the docker command, so that the
// context of the user applies. It never stops, uses or removes a container or
// a volume without the labels of its owner, whatever its name.
package docker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/ObstinateM/lazydev/internal/process"
)

const (
	// DefaultLimit is how long Docker has for a short request. It covers the
	// wake-up of Docker Desktop after a pause.
	DefaultLimit = 20 * time.Second
	// slow multiplies the limit for what moves files around.
	slow = 3
	// killDelay is how long a docker command that was killed may hold its output.
	killDelay = time.Second
)

// ErrNoAnswer means that Docker took the request and never answered, as a
// frozen Docker Desktop does.
var ErrNoAnswer = errors.New("Docker does not answer")

// ErrNotRunning means that nothing is there to take the request. The
// containers do not run either.
var ErrNotRunning = errors.New("Docker is not running, or cannot be reached")

// refusal is an answer of the docker command that says no.
type refusal string

func (r refusal) Error() string { return string(r) }

// Docker reaches one Docker engine through the docker command.
type Docker struct {
	program string
	env     []string
	limit   time.Duration
}

// Address is how another process reaches the same engine later. It has no
// secret, so it can be written to a file.
type Address struct {
	Program   string   `json:"program"`
	Variables []string `json:"variables"`
}

// addressVariables are those that choose the engine. The others of the docker
// command may hold credentials.
var addressVariables = []string{
	"DOCKER_API_VERSION", "DOCKER_CERT_PATH", "DOCKER_CONFIG", "DOCKER_CONTEXT", "DOCKER_HOST", "DOCKER_TLS",
	"DOCKER_TLS_VERIFY",
}

// Connect finds the docker command in an environment, and checks that its
// engine answers. The result keeps to that engine, even when the user changes
// the current context later: the containers are not in the new one.
func Connect(ctx context.Context, env []string, limit time.Duration) (*Docker, error) {
	program := find(variable(env, "PATH"))
	if program == "" {
		return nil, errors.New("an image needs Docker, and PATH has no docker command")
	}
	// The hints are advertising lines that Docker Desktop adds to some answers.
	d := &Docker{program: program, env: append(slices.Clone(env), "DOCKER_CLI_HINTS=false"), limit: limit}
	// Some replacements of the docker command have no contexts.
	name, err := d.run(ctx, limit, "", "context", "show")
	if err == nil && name != "" {
		d.env = append(d.env, "DOCKER_CONTEXT="+name)
	}
	var no refusal
	if err == nil || errors.As(err, &no) {
		err = d.ping(ctx)
	}
	if err != nil {
		return nil, err
	}
	return d, nil
}

// ping checks that the engine answers.
func (d *Docker) ping(ctx context.Context) error {
	_, err := d.run(ctx, d.limit, "", "version", "--format", "{{.Server.Version}}")
	if no := refusal(""); errors.As(err, &no) {
		return fmt.Errorf("%w: %w", ErrNotRunning, err)
	}
	return err
}

// Reach returns the engine that another process used, without any check.
func Reach(address Address, env []string, limit time.Duration) *Docker {
	return &Docker{program: address.Program, env: slices.Concat(env, address.Variables), limit: limit}
}

// Address returns how to reach this engine from another process.
func (d *Docker) Address() Address {
	address := Address{Program: d.program, Variables: []string{}}
	for _, name := range addressVariables {
		if value := variable(d.env, name); value != "" {
			address.Variables = append(address.Variables, name+"="+value)
		}
	}
	return address
}

// Env is the environment for the commands that the methods below return.
func (d *Docker) Env() []string { return d.env }

// command returns the text that makes a shell become this docker command.
func (d *Docker) command(args ...string) string {
	text := "exec"
	for _, word := range append([]string{d.program}, args...) {
		text += " '" + strings.ReplaceAll(word, "'", `'\''`) + "'"
	}
	return text
}

// run executes a short docker command and returns what it prints.
func (d *Docker) run(ctx context.Context, limit time.Duration, input string, args ...string) (string, error) {
	limited, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(limited, d.program, args...)
	cmd.Dir, cmd.Env, cmd.Stdin = "/", d.env, strings.NewReader(input)
	var out, complaint bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &complaint
	// docker may be a script, so the programs that it started end with it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = killDelay
	err := process.Launch(cmd)
	if err == nil {
		err = cmd.Wait()
	}
	switch {
	case err == nil:
		return strings.Trim(out.String(), "\r\n"), nil
	case ctx.Err() != nil:
		return "", ctx.Err()
	case limited.Err() != nil:
		return "", fmt.Errorf(`%w to "docker %s" within %s`, ErrNoAnswer, strings.Join(args[:min(2, len(args))], " "), limit)
	}
	if said := Reason(complaint.String()); said != "" {
		return "", refusal(said)
	}
	return "", refusal(fmt.Sprintf("docker %s: %v", args[0], err))
}

// Reason finds in the output of a docker command the line that says why it
// failed. Some come after warnings, others before a help text.
func Reason(output string) string {
	const fromEngine = "Error response from daemon: "
	first := ""
	for line := range strings.Lines(output) {
		line = strings.TrimSpace(line)
		if _, reason, found := strings.Cut(line, fromEngine); found {
			return reason
		}
		if first == "" && !strings.HasPrefix(line, "WARNING") {
			first = line
		}
	}
	return first
}

// find looks for the docker command in the PATH of the client, which is not
// the one of the daemon.
func find(path string) string {
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			continue
		}
		if program, err := exec.LookPath(filepath.Join(dir, "docker")); err == nil {
			return program
		}
	}
	return ""
}

// variable returns the last value of a variable, which is the one that counts.
func variable(env []string, name string) string {
	for _, entry := range slices.Backward(env) {
		if value, found := strings.CutPrefix(entry, name+"="); found {
			return value
		}
	}
	return ""
}
