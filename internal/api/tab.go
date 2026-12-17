package api

// Tab is where the clients show a service, so that the terminal UI and the
// others make the same split. Clients must accept tabs they do not know, and
// show such a service with the apps.
type Tab string

const (
	// TabApps has the services that you work on: those that run a command.
	TabApps Tab = "apps"
	// TabInfra has what they need: the images, and the commands with infra: true.
	TabInfra Tab = "infra"
	// TabTasks has the services with type: task, whatever runs them.
	TabTasks Tab = "tasks"
)
