package tui

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
)

// chooseConfig opens the menu with the configs of the selected service.
func (m *model) chooseConfig() tea.Cmd {
	service, _ := m.service()
	width := 0
	for _, config := range service.Configs {
		width = max(width, len(config.Name))
	}
	var options []option
	for _, config := range service.Configs {
		changes := "changes " + strings.Join(config.Changes, ", ")
		switch {
		case config.Name == api.DefaultConfig:
			changes = "without any config"
		case len(config.Changes) == 0:
			changes = "changes nothing"
		}
		options = append(options, option{name: config.Name, label: fmt.Sprintf("%-*s   %s", width, config.Name, changes)})
	}
	return m.openChoice("Config of "+service.Name, options, service.Config, service.DefaultConfig, configureTo, func(all api.Options) api.OptionList { return all.Config })
}

// configureTo is the request for a config, or for the one of the file when it
// is "".
func configureTo(config string) request {
	return fresh(func(c *client.Client, ctx context.Context, id string, services ...string) (api.ActionResult, error) {
		return c.SetConfig(ctx, id, api.ConfigRequest{Services: services, Config: config, SwitchOptions: untilTheEnd()})
	})
}

// noConfigs is why the selected service has no config to choose.
func (m *model) noConfigs() string {
	if reason := m.noService(); reason != "" {
		return reason
	}
	if service, _ := m.service(); !service.HasConfigs() {
		return service.Name + " has no configs, add them under configs in the file"
	}
	return ""
}

// configInFull also says what the file has, when it is something else.
func (t theme) configInFull(service api.Service) span {
	if service.Config == service.DefaultConfig {
		return span{service.Config, t.plain}
	}
	return span{service.Config + ", and " + service.DefaultConfig + " in the file", t.changed}
}

// config shows the config of a service when it is not the usual one. Without
// the plus sign, it could be taken for a mode.
func (t theme) config(service api.Service) (shown span, found bool) {
	if service.Config == service.DefaultConfig {
		return span{}, false
	}
	style := t.changed
	if service.Mode != api.ModeLocal {
		style = t.muted // it changes nothing there
	}
	return span{"+" + service.Config, style}, true
}
