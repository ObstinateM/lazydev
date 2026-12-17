package docker

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Host is the name that a container has for this machine. Docker Desktop also
// leads to what only listens on the loopback of the machine. A plain engine on
// Linux does not.
const Host = "host.docker.internal"

// Container is all that it takes to create a container.
type Container struct {
	Owner Owner
	Image string
	// Arguments replace the default ones of the image, if there are any.
	Arguments []string
	// Env has the variables of the container, as name=value.
	Env []string
	// Port of this machine leads to InnerPort in the container. 0 means none.
	Port, InnerPort int
	Volumes         []Volume
}

// State is what Docker says of a container.
type State struct {
	// Status is one word. A container that is being removed has "removing" once
	// it has ended, and "running" until then.
	Status   string
	Running  bool
	ExitCode int
}

// Create makes a container and returns its id. The image must be there
// already.
func (d *Docker) Create(ctx context.Context, c Container) (id string, err error) {
	// The default of Docker keeps the output without any limit, and an engine may
	// be set to a log driver that Follow cannot read.
	args := append([]string{"create", "--name", c.Owner.Container(), "--pull", "never", "--log-driver", "local"}, c.Owner.labels()...)
	if c.Port != 0 {
		// Only this machine can reach it: a dev database has a weak password.
		args = append(args, "--publish", fmt.Sprintf("127.0.0.1:%d:%d", c.Port, c.InnerPort))
	}
	if slices.ContainsFunc(c.Env, func(entry string) bool { return strings.Contains(entry, Host) }) {
		// Only Docker Desktop knows the name by itself.
		args = append(args, "--add-host", Host+":host-gateway")
	}
	for _, volume := range c.Volumes {
		args = append(args, "--mount", "type=volume,src="+volume.Name+",dst="+volume.Path)
	}
	// The arguments of a process are visible to every program of the machine,
	// so the values go through the input. A value that does not fit in one line
	// goes through the environment of the docker command.
	lines := ""
	client := *d
	client.env = slices.Clone(d.env)
	for _, entry := range c.Env {
		if fitsInALine(entry) {
			lines += entry + "\n"
			continue
		}
		name, _, _ := strings.Cut(entry, "=")
		args = append(args, "--env", name)
		client.env = append(client.env, entry)
	}
	args = append(args, "--env-file", "/dev/stdin", c.Image)
	return client.run(ctx, slow*d.limit, lines, append(args, c.Arguments...)...)
}

func fitsInALine(entry string) bool {
	const longest = 60 << 10
	return len(entry) < longest && utf8.ValidString(entry) && !strings.ContainsAny(entry, "\r\n") && !strings.HasPrefix(entry, "#")
}

// Start starts a container, and returns once it runs or failed to.
func (d *Docker) Start(ctx context.Context, id string) error {
	_, err := d.run(ctx, slow*d.limit, "", "start", id)
	return err
}

// Follow returns the command that prints the output of a container from its
// beginning, and ends with the container. A signal to this command does not
// reach the container, unlike with "docker run" and "docker start --attach".
func (d *Docker) Follow(id string) string { return d.command("logs", "--follow", id) }

// Exec returns the command that runs a line of shell inside a container.
func (d *Docker) Exec(id, line string) string { return d.command("exec", id, "sh", "-c", line) }

// State returns the state of a container that Create returned.
func (d *Docker) State(ctx context.Context, id string) (State, error) {
	var state State
	output, err := d.run(ctx, d.limit, "", "container", "inspect", "--format", "{{json .State}}", id)
	if err == nil {
		err = json.Unmarshal([]byte(output), &state)
	}
	return state, err
}

// Wait returns the state of a container once it has ended, or after a limit,
// when it still runs.
func (d *Docker) Wait(ctx context.Context, id string, limit time.Duration) (State, error) {
	code, err := d.run(ctx, limit, "", "wait", id)
	if errors.Is(err, ErrNoAnswer) {
		return State{Running: true}, nil
	}
	var state State
	if err == nil {
		state.ExitCode, err = strconv.Atoi(code)
	}
	return state, err
}

// Stop asks a container that Create returned to end, with the signal that its
// image chose, and kills it after the delay.
func (d *Docker) Stop(ctx context.Context, id string, grace time.Duration) error {
	seconds := int(math.Ceil(grace.Seconds()))
	_, err := d.run(ctx, d.limit+time.Duration(seconds)*time.Second, "", "stop", "-t", strconv.Itoa(seconds), id)
	return err
}

// removalPause is the time between two looks at a container that another program
// removes.
const removalPause = 50 * time.Millisecond

// Remove stops and removes the container of an owner. The volumes keep the
// data. found is false when there is no container, or when another program
// removed it: this returns once it is gone. Without Docker, the error is
// ErrNotRunning.
func (d *Docker) Remove(ctx context.Context, owner Owner, grace time.Duration) (found bool, err error) {
	id, state, err := d.find(ctx, owner)
	if err != nil || id == "" {
		return id != "", err
	}
	if state != "created" && state != "exited" && state != "dead" {
		err = d.Stop(ctx, id, grace)
	}
	if err == nil {
		// These are the volumes without a name, which nothing else can reach.
		// Docker prints the id, or nothing when the container was gone.
		var removed string
		if removed, err = d.run(ctx, slow*d.limit, "", "rm", "--force", "--volumes", id); err == nil {
			return removed != "", nil
		}
	}
	// Docker also refuses when another program removes it, or has just done so.
	// The list is late to tell.
	no := refusal("")
	for deadline := time.Now().Add(slow * d.limit); errors.As(err, &no) && time.Now().Before(deadline); {
		state, unknown := d.State(ctx, id)
		switch {
		case errors.As(unknown, &no):
			return false, d.ping(ctx)
		case unknown != nil || state.Status != "removing":
			return true, err
		}
		select {
		case <-ctx.Done():
			return true, ctx.Err()
		case <-time.After(removalPause):
		}
	}
	return true, err
}

// find returns the container of an owner, and "" when there is none.
func (d *Docker) find(ctx context.Context, owner Owner) (id, state string, err error) {
	name := owner.Container()
	output, err := d.run(ctx, d.limit, "", "ps", "--all", "--no-trunc", "--filter", "name="+name,
		"--format", `{{.ID}}{{"\t"}}{{.Names}}{{"\t"}}{{.State}}`+columns)
	if err != nil {
		return "", "", cmp.Or(d.ping(ctx), err)
	}
	// The filter of Docker also takes the names that only contain this one.
	for _, row := range rows(output) {
		if len(row) < 3 || !slices.Contains(strings.Split(row[1], ","), name) {
			continue
		}
		if !owner.owns(row) {
			err = notOurs("container", name)
		}
		return row[0], row[2], err
	}
	return "", "", nil
}

// Publisher describes the container that uses a port of this machine, or
// returns "".
func (d *Docker) Publisher(ctx context.Context, port int) string {
	output, err := d.run(ctx, d.limit, "", "ps", "--filter", fmt.Sprintf("publish=%d", port),
		"--format", `{{.Names}}{{"\t"}}{{.Label "`+labelName+`"}}`)
	if all := rows(output); err == nil && len(all) > 0 {
		if len(all[0]) > 1 && all[0][1] != "" {
			return "the service " + all[0][1]
		}
		return "the container " + all[0][0]
	}
	return ""
}
