package process

import (
	"bytes"
	"encoding/binary"

	"golang.org/x/sys/unix"
)

// details returns the arguments and the environment of a process. macOS hides
// the environment of its own programs, such as /bin/sh: it is then empty.
func details(pid int) (arguments, environment []string) {
	data, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(data) < 4 {
		return nil, nil
	}
	// The layout is the number of arguments, the path of the program, some
	// zeros, the arguments, then the environment.
	count := int(binary.NativeEndian.Uint32(data))
	_, rest, _ := bytes.Cut(data[4:], []byte{0})
	values := bytes.Split(bytes.TrimLeft(rest, "\x00"), []byte{0})
	for i, value := range values {
		if i < count {
			arguments = append(arguments, string(value))
		} else {
			environment = append(environment, string(value))
		}
	}
	return arguments, environment
}
