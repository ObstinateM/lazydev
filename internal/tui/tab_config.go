package tui

// configTab stays empty until a service receives a generated configuration.
func configTab() tab {
	return &page{name: "Config", text: func(m *model, width int) []string {
		return m.theme.nothing(width, "No configuration to show yet.", "",
			"The variables and the files that a service receives will be here.")
	}}
}
