package tui

// logsTab stays empty until the daemon serves the output of the services.
func logsTab() tab {
	return &page{name: "Logs", text: func(m *model, width int) []string {
		return m.theme.nothing(width, "No logs to show yet.", "",
			"The output of the last run of each service is in "+short(m.options.Home.Logs()))
	}}
}
