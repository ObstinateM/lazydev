package tui

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
)

// infoTab describes the selected service.
func infoTab() tab {
	return &page{name: "Info", text: func(m *model, width int) []string {
		if m.onAll() {
			return m.allInfo(width)
		}
		ws, _ := m.workspace()
		service, found := m.service()
		if !found {
			return m.theme.nothing(width, "Nothing is selected.")
		}
		return serviceInfo(m.theme, ws, service, width)
	}}
}

func serviceInfo(t theme, ws api.Workspace, service api.Service, width int) []string {
	var lines []string
	add := func(name string, value span) { lines = append(lines, t.field(name, value, width)...) }

	state := t.state(service.State)
	add("Name", span{service.Name, t.strong})
	add("Type", span{string(service.Type), t.plain})
	add("State", span{state.text + " " + here(ws, service), state.style})
	if service.Error != "" {
		add("Error", span{service.Error, t.bad})
	}
	if service.Skipped != "" {
		add("Skipped", span{service.Skipped, t.busy})
	}
	switch old := strings.Join(service.Outdated, ", "); {
	case service.Next != "":
		add("Next", span{upcoming[service.Next] + ", for the switch under way", t.busy})
	case old != "":
		add("Outdated", span{old + " changed since its start, r restarts it", t.busy})
	}
	if len(service.Differs) > 0 && service.StartedBy != nil {
		add("Differs", span{strings.Join(service.Differs, ", ") + ", as " + service.StartedBy.Name + " started it, r restarts it for all", t.busy})
	}
	if service.File != ws.File {
		add("From", span{service.Origin, t.plain})
		add("", span{short(service.File), t.path})
	}
	if others := ws.Others(service); len(others) > 0 && ws.Uses(service) {
		add("Runs for", span{workspaceNames(service.UsedBy), t.plain})
	}
	if idle := slices.DeleteFunc(slices.Clone(service.SharedWith), func(ws api.WorkspaceRef) bool {
		return slices.Contains(service.UsedBy, ws)
	}); len(idle) > 0 {
		add("Also in", span{workspaceNames(idle), t.plain})
	}
	mode := t.mode(service)
	switch {
	case service.WantedMode != service.Mode:
		mode.text += ", and " + service.WantedMode + " once it has stopped"
	case service.Mode != service.DefaultMode:
		mode.text += ", and " + service.DefaultMode + " in the file"
	}
	add("Mode", mode)
	if service.HasConfigs() {
		add("Config", t.configInFull(service))
	}
	add("Address", t.optional(service.URL))
	ready := span{"no", t.plain}
	if service.Ready {
		ready.text = "yes"
	} else if service.NotReady != "" {
		ready.text += ", " + service.NotReady
	}
	add("Ready", ready)
	add("Depends on", t.optional(strings.Join(service.DependsOn, ", ")))
	lines = append(lines, "")
	if service.Image != "" {
		add("Image", span{service.Image, t.plain})
		add("Command", t.optional(service.Command))
		add("Data", t.optional(strings.Join(service.Data, ", ")))
		if service.Seed != nil {
			add("Seed", t.seed(service))
		}
	} else {
		add("Command", span{service.Command, t.plain})
		add("Folder", span{short(service.Path), t.plain})
	}
	add("Port", t.number(service.Port))
	lines = append(lines, "")
	if service.Image != "" {
		add("Container", t.optional(service.Container))
	} else {
		add("Process id", t.number(service.PID))
	}
	uptime := ""
	if (service.PID != nil || service.Container != "") && service.StartedAt != nil {
		uptime = time.Since(*service.StartedAt).Round(time.Second).String()
	}
	add("Uptime", t.optional(uptime))
	add("Restarts", span{strconv.Itoa(service.Restarts), t.plain})
	add("Last exit code", t.number(service.ExitCode))
	return lines
}

// situation is the state with what it depends on, in the words of the command
// line.
func situation(service api.Service) string {
	missing := strings.Join(service.Missing, ", ")
	switch {
	case service.State == api.StateWaiting && missing != "":
		return "waiting for " + missing
	case service.State == api.StateRunning && missing != "":
		return "running without " + missing
	case service.State == api.StateRestarting && service.RestartAt != nil:
		return "restarting in " + until(*service.RestartAt)
	}
	return string(service.State)
}

func (t theme) number(value *int) span {
	if value == nil {
		return t.optional("")
	}
	return span{strconv.Itoa(*value), t.plain}
}

func (t theme) optional(text string) span {
	if text == "" {
		return span{"-", t.muted}
	}
	return span{text, t.plain}
}

// shorts is short for every path in a text.
func shorts(text string) string {
	user, err := os.UserHomeDir()
	if err != nil {
		return text
	}
	return strings.ReplaceAll(text, user+string(os.PathSeparator), "~"+string(os.PathSeparator))
}

// short writes the home folder of the user as "~".
func short(path string) string {
	user, err := os.UserHomeDir()
	if rest, inside := strings.CutPrefix(path, user+string(os.PathSeparator)); err == nil && inside {
		return "~" + string(os.PathSeparator) + rest
	}
	return path
}
