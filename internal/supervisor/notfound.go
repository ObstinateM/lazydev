package supervisor

import (
	"fmt"
	"strings"
)

// notFoundCode is the exit code that POSIX gives to a shell that does not find
// a command. Programs that run others, such as env, npm or mise, follow it.
// The text of the shell is not used: it depends on the shell and the language.
const notFoundCode = 127

// notFound explains that exit code. PATH is the only variable that LazyDev
// ever shows, and it stays out of the log of the daemon.
func notFound(spec Spec) string {
	path := "PATH was not set"
	for _, variable := range spec.environment() {
		if value, found := strings.CutPrefix(variable, "PATH="); found {
			path = "PATH was " + value
		}
	}
	if spec.Shell != "" {
		return fmt.Sprintf(`command not found (exit code %d). It ran through "shell: %s", `+
			`so what is missing is either that program or the command itself. %s`, notFoundCode, spec.Shell, path)
	}
	return fmt.Sprintf(`command not found (exit code %d). If a version manager provides it, `+
		`set shell for this service or its workspace, such as "shell: mise exec --". %s`, notFoundCode, path)
}
