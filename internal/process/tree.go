package process

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"syscall"
	"time"
)

const (
	pollInterval = 20 * time.Millisecond
	// forceLimit is how long killed processes may take to disappear.
	forceLimit = 5 * time.Second
)

// markVariable is set in the environment of every command, with a value that
// is unique to one run. Children inherit it, so it proves where a process
// comes from even when the leader is gone.
const markVariable = "LAZYDEV_RUN"

// tree is a command and what it started: its children and theirs, and the
// members of its process group and session, which remain when their parent is
// gone. A process that left the session and lost its parent is out of reach.
type tree struct {
	leader Identity
	mark   string
	// held is true while this daemon is the parent of the leader and has not
	// read its exit code. The system then keeps the process id reserved, so the
	// group and the session with the same number are ours without doubt.
	held bool
	// known has the start time of each process already seen in the tree.
	known map[int]int64
}

func newTree(leader Identity, mark string, held bool) *tree {
	return &tree{leader: leader, mark: mark, held: held, known: map[int]int64{leader.PID: leader.Start}}
}

// members returns the live processes of the tree, and remembers them.
func (t *tree) members(processes table) []info {
	ours := map[int]bool{}
	groups := map[int]bool{}
	var found []info
	add := func(p info) {
		ours[p.pid] = true
		found = append(found, p)
		t.known[p.pid] = p.start
		if p.group == p.pid {
			groups[p.pid] = true
		}
	}

	if t.ownsGroup(processes) {
		groups[t.leader.PID] = true
	}
	for pid, start := range t.known {
		if p, ok := processes[pid]; ok && p.start == start && !p.zombie {
			add(p)
		}
	}
	for grown := true; grown; {
		grown = false
		for _, p := range processes {
			if p.zombie || ours[p.pid] || p.pid == os.Getpid() || p.pid <= 1 {
				continue
			}
			if ours[p.parent] || groups[p.group] || groups[p.session] {
				add(p)
				grown = true
			}
		}
	}
	return found
}

// ownsGroup tells whether the group and the session that have the number of
// the leader are still those of this command. The system does not reuse a
// number while a group has it, so one proven member is enough for all.
func (t *tree) ownsGroup(processes table) bool {
	if t.held {
		return true
	}
	if p, ok := processes[t.leader.PID]; ok {
		return p.start == t.leader.Start
	}
	for _, p := range processes {
		if p.zombie || (p.group != t.leader.PID && p.session != t.leader.PID) {
			continue
		}
		if start, ok := t.known[p.pid]; ok && start == p.start {
			return true
		}
		if _, environment := details(p.pid); slices.Contains(environment, markVariable+"="+t.mark) {
			return true
		}
	}
	return false
}

// stop asks every process of the tree to end, and kills what is left after the
// delay. It returns once nothing is left.
func (t *tree) stop(grace time.Duration) error {
	processes, err := readTable()
	if err != nil {
		return err
	}
	left := t.members(processes)
	if len(left) == 0 {
		return nil
	}
	t.signal(left, syscall.SIGTERM)

	force, limit := time.Now().Add(grace), time.Now().Add(grace+forceLimit)
	for {
		time.Sleep(pollInterval)
		processes, err := readTable()
		if err != nil {
			return err
		}
		left = t.members(processes)
		now := time.Now()
		switch {
		case len(left) == 0:
			return nil
		case now.After(limit):
			return fmt.Errorf("process %d is still there after it was killed", left[0].pid)
		case now.After(force):
			t.signal(left, syscall.SIGKILL)
		}
	}
}

// signal goes through the group first, which also reaches a process born after
// the members were listed.
func (t *tree) signal(members []info, signal syscall.Signal) {
	if slices.ContainsFunc(members, func(p info) bool { return p.group == t.leader.PID }) {
		_ = syscall.Kill(-t.leader.PID, signal)
	}
	for _, p := range members {
		if p.group != t.leader.PID {
			_ = syscall.Kill(p.pid, signal)
		}
	}
}

// Leftover designates a command started by a daemon that is gone.
type Leftover struct {
	Leader Identity
	Mark   string
}

// ErrNotOurs is returned when processes have the group of a leftover, without
// proof that it started them.
var ErrNotOurs = errors.New("processes were left alone, because nothing proves that LazyDev started them")

// Stop ends what is left of the command, and nothing else. It reports how many
// processes it found.
func (l Leftover) Stop(grace time.Duration) (found int, err error) {
	if boot, err := bootID(); err != nil || boot != l.Leader.Boot {
		return 0, err
	}
	processes, err := readTable()
	if err != nil {
		return 0, err
	}
	t := newTree(l.Leader, l.Mark, false)
	found = len(t.members(processes))
	if found > 0 {
		return found, t.stop(grace)
	}
	// Another leader with this number means another group, nothing to report.
	if _, reused := processes[l.Leader.PID]; !reused {
		for _, p := range processes {
			if p.group == l.Leader.PID && !p.zombie {
				return 0, fmt.Errorf("group %d: %w", l.Leader.PID, ErrNotOurs)
			}
		}
	}
	return 0, nil
}
