package process

// info is what the system says about one process.
type info struct {
	pid, parent, group, session int
	start                       int64
	// zombie is true for a process that ended and waits for its parent to
	// read its exit code. Nothing is left to stop.
	zombie bool
}

// table holds the processes of the machine at one moment, by process id. Each
// system has its own readTable.
type table map[int]info
