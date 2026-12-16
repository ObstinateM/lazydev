package process

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
	"strings"
)

func readTable() (table, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	processes := table{}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		// A process can end between the two reads.
		data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			continue
		}
		if p, ok := parseStat(pid, data); ok {
			processes[pid] = p
		}
	}
	return processes, nil
}

// parseStat reads the line described in proc_pid_stat(5). The name of the
// program comes second, between parentheses, and can hold any character.
func parseStat(pid int, data []byte) (info, bool) {
	end := bytes.LastIndexByte(data, ')')
	if end < 0 {
		return info{}, false
	}
	// fields[0] is field 3 of the manual page, the state.
	fields := strings.Fields(string(data[end+1:]))
	if len(fields) < 20 {
		return info{}, false
	}
	number := func(field int) int64 {
		value, _ := strconv.ParseInt(fields[field-3], 10, 64)
		return value
	}
	return info{
		pid:     pid,
		parent:  int(number(4)),
		group:   int(number(5)),
		session: int(number(6)),
		start:   number(22),
		zombie:  fields[0] == "Z" || fields[0] == "X",
	}, true
}

func bootID() (string, error) {
	id, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(id)), err
}
