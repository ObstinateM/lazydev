package tui

// databasesPanel stays empty until a service can be a Docker image.
func databasesPanel() *panel {
	return &panel{
		title:  "Databases",
		weight: 1,
		rows:   func(*model) []row { return nil },
		empty:  func(*model) string { return "No databases" },
		keys:   serviceKeys(),
		enter:  enterMain,
		tabs:   serviceTabs(),
	}
}
