package tui

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
)

// infoTab describes the selected service.
func infoTab() tab {
	return &page{name: "Info", text: func(m *model, width int) []string {
		service, found := m.service()
		if !found {
			return m.theme.nothing(width, "Nothing is selected.")
		}
		return serviceInfo(m.theme, service, width)
	}}
}

func serviceInfo(t theme, service api.Service, width int) []string {
	var lines []string
	add := func(name string, value span) { lines = append(lines, t.field(name, value, width)...) }

	state := t.state(service.State)
	add("Name", span{service.Name, t.strong})
	add("State", span{state.text + " " + string(service.State), state.style})
	if service.Error != "" {
		add("Error", span{service.Error, t.bad})
	}
	lines = append(lines, "")
	add("Command", span{service.Command, t.plain})
	add("Folder", span{short(service.Path), t.plain})
	add("Port", t.number(service.Port))
	lines = append(lines, "")
	add("Process id", t.number(service.PID))
	uptime := span{"-", t.muted}
	if service.PID != nil && service.StartedAt != nil {
		uptime = span{time.Since(*service.StartedAt).Round(time.Second).String(), t.plain}
	}
	add("Uptime", uptime)
	add("Last exit code", t.number(service.ExitCode))
	return lines
}

func (t theme) number(value *int) span {
	if value == nil {
		return span{"-", t.muted}
	}
	return span{strconv.Itoa(*value), t.plain}
}

// short writes the home folder of the user as "~".
func short(path string) string {
	user, err := os.UserHomeDir()
	if rest, inside := strings.CutPrefix(path, user+string(os.PathSeparator)); err == nil && inside {
		return "~" + string(os.PathSeparator) + rest
	}
	return path
}
