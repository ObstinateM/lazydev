package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/ObstinateM/lazydev/internal/api"
)

// servicesPanel lists the services that run a command of this machine, after a
// row for everything.
func servicesPanel() *panel {
	return &panel{
		title:  "Services",
		weight: 2,
		rows:   func(m *model) []row { return m.withAll(m.serviceRows(false)) },
		empty:  func(*model) string { return "No services" },
		keys:   serviceKeys(),
		enter:  enterMain,
		tabs:   serviceTabs(),
	}
}

// serviceRows has the services that run an image, or the others.
func (m *model) serviceRows(image bool) []row {
	ws, _ := m.workspace()
	return m.byOrigin(ws, servicesOf(ws, image))
}

func servicesOf(ws api.Workspace, image bool) []api.Service {
	return slices.DeleteFunc(slices.Clone(ws.Services), func(s api.Service) bool { return (s.Image != "") != image })
}

// enterMain goes from a row to the main panel, which shows it.
var enterMain = binding{
	keys: []string{"enter"}, label: "Go to the main panel",
	run: func(m *model) tea.Cmd { return m.goIn(focus{side: m.focus.side, main: true}) },
}

func serviceTabs() []tab { return []tab{logsTab(), configTab(), infoTab()} }

// serviceKeys act on the selected service, whatever the panel that shows it.
func serviceKeys() []binding {
	return []binding{
		{
			keys: []string{"space"}, label: "Start/stop", hint: true,
			off: func(m *model) string {
				if service, _ := m.service(); service.State == api.StateStopping {
					return service.Name + " is stopping"
				}
				return m.nothingToStart()
			},
			run: (*model).toggle,
		},
		{keys: []string{"r"}, label: "Restart", hint: true, off: (*model).nothingToStart, run: (*model).restart},
		{keys: []string{"m"}, label: "Mode", hint: true, off: (*model).noService, run: (*model).chooseMode},
		{
			keys: []string{"c"}, label: "Config", hint: true, off: (*model).noConfigs,
			now: unless((*model).noConfigs, "Config"), run: (*model).chooseConfig,
		},
	}
}

func serviceRow(t theme, ws api.Workspace, service api.Service) row {
	symbol, detail := t.state(service.State), serviceDetail(t, service)
	if !ws.Uses(service) {
		symbol.style, detail = t.muted, span{"for " + workspaceNames(service.UsedBy), t.muted}
	}
	r := row{
		id: service.ID, left: []span{symbol, {" " + service.Name, t.plain}},
		tag: []span{t.mode(service)},
	}
	if service.Mode != api.ModeLocal {
		r.brief = r.tag
	}
	if config, found := t.config(service); found {
		r.tag = []span{t.mode(service), {" ", t.plain}, config}
		if service.Mode == api.ModeLocal {
			r.brief = []span{config}
		}
	}
	if detail.text != "" {
		r.right = []span{detail}
	}
	return r
}

// serviceDetail is the short form of what the Info tab says.
func serviceDetail(t theme, service api.Service) span {
	missing := strings.Join(service.Missing, ", ")
	style := t.state(service.State).style
	switch service.State {
	case api.StateStopped, api.StateRemote, api.StateOff: // the mode says it
		return span{}
	case api.StateSkipped:
		return span{"skipped: " + service.Skipped, style}
	case api.StateWaiting:
		if missing != "" {
			return span{"needs " + missing, style}
		}
	case api.StateStarting:
		// Before the container exists, the image is on its way.
		if service.Image != "" && service.Container == "" && service.NotReady != "" {
			return span{service.NotReady, style}
		}
	case api.StateRunning:
		switch {
		case service.Next != "":
			return span{upcoming[service.Next], t.busy}
		case missing != "":
			return span{"without " + missing, t.busy}
		case len(service.Outdated) > 0:
			return span{"outdated", t.busy}
		case len(service.Differs) > 0 && service.StartedBy != nil:
			return span{"as in " + service.StartedBy.Name, t.busy}
		case service.Port != nil:
			return span{":" + strconv.Itoa(*service.Port), t.muted}
		}
		return span{}
	case api.StateRestarting:
		if service.RestartAt != nil {
			return span{"again in " + until(*service.RestartAt), style}
		}
	case api.StateFailed:
		if seedFailed(service) {
			return span{"seed failed", style}
		}
		// Without the date, the exit code is the one of an earlier run.
		if service.ExitCode != nil && service.StoppedAt != nil {
			return span{fmt.Sprintf("exit %d", *service.ExitCode), style}
		}
	}
	return span{string(service.State), style}
}

// upcoming says what the switch under way will do.
var upcoming = map[api.Next]string{
	api.NextRestart: "restarts soon", api.NextUpdate: "new files soon", api.NextStop: "stops soon",
}

func until(date time.Time) string { return max(0, time.Until(date)).Round(time.Second).String() }

// service returns the service whose row is selected in the current panel.
func (m *model) service() (api.Service, bool) {
	ws, _ := m.workspace()
	for _, service := range ws.Services {
		if service.ID == m.panel().list.selected {
			return service, true
		}
	}
	return api.Service{}, false
}

// noService is why an action on the selected service cannot run.
func (m *model) noService() string {
	if reason := m.away(); reason != "" {
		return reason
	}
	if _, found := m.service(); !found {
		return "no service is selected"
	}
	return ""
}

// nothingToStart is why the selected service cannot start here.
func (m *model) nothingToStart() string {
	if reason := m.noService(); reason != "" {
		return reason
	}
	service, _ := m.service()
	return elsewhere(service)
}
