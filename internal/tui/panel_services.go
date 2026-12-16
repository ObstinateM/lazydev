package tui

import (
	"fmt"
	"strconv"

	tea "charm.land/bubbletea/v2"

	"github.com/ObstinateM/lazydev/internal/api"
)

func servicesPanel() *panel {
	return &panel{
		title:  "Services",
		weight: 2,
		rows: func(m *model) []row {
			ws, _ := m.workspace()
			rows := make([]row, len(ws.Services))
			for i, service := range ws.Services {
				rows[i] = serviceRow(m.theme, service)
			}
			return rows
		},
		empty: func(*model) string { return "No services" },
		keys:  serviceKeys(),
		enter: enterMain,
		tabs:  serviceTabs(),
	}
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
				return m.noService()
			},
			run: (*model).toggle,
		},
		{keys: []string{"r"}, label: "Restart", hint: true, off: (*model).noService, run: (*model).restart},
	}
}

func serviceRow(t theme, service api.Service) row {
	symbol := t.state(service.State)
	detail := span{style: symbol.style}
	switch service.State {
	case api.StateStopped:
	case api.StateRunning:
		if service.Port != nil {
			detail = span{":" + strconv.Itoa(*service.Port), t.muted}
		}
	case api.StateFailed:
		detail.text = "failed"
		if service.Error == "" && service.ExitCode != nil {
			detail.text = fmt.Sprintf("exit %d", *service.ExitCode)
		}
	default:
		detail.text = string(service.State)
	}
	r := row{id: service.Name, left: []span{symbol, {" " + service.Name, t.plain}}}
	if detail.text != "" {
		r.right = []span{detail}
	}
	return r
}

// service returns the service whose row is selected in the current panel.
func (m *model) service() (api.Service, bool) {
	ws, _ := m.workspace()
	for _, service := range ws.Services {
		if service.Name == m.panel().list.selected {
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
