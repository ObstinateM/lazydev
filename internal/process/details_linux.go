package process

import (
	"fmt"
	"os"
	"strings"
)

// details returns the arguments and the environment of a process. Both are
// empty for the process of another user.
func details(pid int) (arguments, environment []string) {
	read := func(name string) []string {
		data, _ := os.ReadFile(fmt.Sprintf("/proc/%d/%s", pid, name))
		return strings.Split(strings.TrimRight(string(data), "\x00"), "\x00")
	}
	return read("cmdline"), read("environ")
}
