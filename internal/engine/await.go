package engine

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/output"
	"github.com/ObstinateM/lazydev/internal/ready"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

const (
	// steady is how long a service that nothing checks must last before it counts
	// as ready here. Most mistakes of a start show within that time.
	steady = 2 * time.Second
	// failureLogs is how many lines of a service come with its failure. The trace
	// of most languages fits in it.
	failureLogs = 20
	// widest is how many letters of such a line are kept.
	widest = 300
)

// Await waits until services are ready, or until one of them cannot be any more,
// and tells where they are. See api.AwaitQuery.
func (e *Engine) Await(ctx context.Context, id string, query api.AwaitQuery) (api.ActionResult, error) {
	ctx, cancel := context.WithTimeout(ctx, query.Wait)
	defer cancel()
	for {
		changed := e.supervisor.Changed()
		target, err := e.selection(id, query.Services, false)
		if err != nil {
			return api.ActionResult{}, err
		}
		if e.supervisor.Stopping() {
			return api.ActionResult{}, errStopping
		}
		over := ctx.Err() != nil
		result := resultOf(e.view(target), nil, nil)
		pending, again := false, time.Duration(0)
		for i, service := range result.Workspace.Services {
			p := e.prospect(service, target.services[i], result.Workspace.Uses(service), len(query.Services) > 0)
			switch {
			case p.failure != "":
				result.Failures = append(result.Failures, api.Failure{Service: service.Name, Code: api.FailureFailed, Message: p.failure})
			case over && p.late != "":
				result.Failures = append(result.Failures, api.Failure{Service: service.Name, Code: api.FailureNotReady, Message: p.late})
			case p.late != "" || p.settles > 0:
				pending = true
				if p.settles > 0 && (again == 0 || p.settles < again) {
					again = p.settles
				}
			}
		}
		if over || !pending || len(result.Failures) > 0 {
			return result, nil
		}
		if again == 0 {
			again = query.Wait
		}
		select {
		case <-changed:
		case <-time.After(again):
		case <-ctx.Done():
		}
	}
}

// prospect says what can be expected of a service. It is empty for one that is
// ready, and for one that has nothing to do on this machine.
type prospect struct {
	// failure is why it will not be ready, and late why it is not yet.
	failure, late string
	// settles is when a service that nothing checks will have lasted enough.
	settles time.Duration
}

// prospect looks at a service of the workspace. named tells that the request is
// about it, so that it must run.
func (e *Engine) prospect(service api.Service, s *workspace.Service, used, named bool) prospect {
	switch {
	case service.State == api.StateFailed:
		return prospect{failure: failure(service)}
	case service.State == api.StateStopped && named:
		return prospect{failure: "it is stopped"}
	case !used || !service.State.Active():
		return prospect{}
	case service.Next != "":
		return prospect{late: "the switch is not over, its next step here is: " + string(service.Next)}
	case service.Ready && unchecked(s) && service.StartedAt != nil:
		return prospect{settles: steady - time.Since(*service.StartedAt)}
	case service.Ready:
		return prospect{}
	}
	switch service.State {
	case api.StateRunning:
		return prospect{late: "the task still runs"}
	case api.StateWaiting:
		return prospect{late: "still waits for " + cmp.Or(joinNames(service.Missing), "what it needs")}
	case api.StateSeeding:
		return prospect{late: "its seed still runs"}
	case api.StateRestarting:
		return prospect{late: fmt.Sprintf("%s, and it starts again by itself (restart %d)", service.Error, service.Restarts)}
	}
	return prospect{late: "not ready yet: " + cmp.Or(service.NotReady, string(service.State))}
}

// unchecked tells that a service is ready as soon as it is started.
func unchecked(s *workspace.Service) bool {
	check := readiness(s)
	return check.URL == "" && check.Log == nil && check.Command == "" && check.Port == 0
}

// Explain completes the failures of an answer with the last lines that each
// service printed.
func (e *Engine) Explain(result api.ActionResult) api.ActionResult {
	for i := range result.Failures {
		f := &result.Failures[i]
		f.Code, f.Logs = cmp.Or(f.Code, api.FailureFailed), []string{}
		at := slices.IndexFunc(result.Workspace.Services, func(s api.Service) bool { return s.Name == f.Service })
		if at < 0 {
			continue
		}
		service := result.Workspace.Services[at]
		// The message of a seed has what the seed printed. Without a start, the
		// lines are those of another run. A service that waits for others has
		// nothing to say about it.
		waits := f.Code == api.FailureNotReady && (service.Next != "" || service.State == api.StateWaiting)
		if service.StartedAt == nil || service.Seed != nil && service.Seed.Error != "" || waits {
			continue
		}
		f.Logs = append(f.Logs, e.lastLines(service.ID)...)
	}
	return result
}

// lastLines returns what the last run of a service printed at its end, without
// colours.
func (e *Engine) lastLines(id string) []string {
	// The marks of the run and empty lines take some of the room.
	page, err := e.output.Read(output.Query{Services: []string{id}, Limit: 2 * failureLogs})
	if err != nil || len(page.Lines) == 0 {
		return nil
	}
	var lines []string
	last := page.Lines[len(page.Lines)-1].Run
	for _, line := range page.Lines {
		text := strings.TrimRight(ready.Plain(line.Text), " \t\r")
		if line.Run != last || line.Kind != output.Output && line.Kind != output.Errors || line.Source != "" || text == "" {
			continue
		}
		if letters := []rune(text); len(letters) > widest {
			text = string(letters[:widest]) + "..."
		}
		lines = append(lines, text)
	}
	return lines[max(0, len(lines)-failureLogs):]
}
