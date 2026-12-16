package process

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

func portHolder(port int) int {
	// -Fp prints the process id alone on a line that starts with p.
	out, _ := exec.Command("/usr/sbin/lsof", "-nP", "-Fp", "-sTCP:LISTEN", fmt.Sprintf("-iTCP:%d", port)).Output()
	for line := range strings.Lines(string(out)) {
		if pid, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "p"))); err == nil {
			return pid
		}
	}
	return 0
}
