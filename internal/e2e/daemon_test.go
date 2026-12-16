package e2e

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

func kill(t *testing.T, pid int) {
	t.Helper()
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	testkit.WaitFor(t, "the killed process to disappear", func() bool { return !testkit.Exists(pid) })
}

func TestClientsStartingTogetherShareOneDaemon(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, twoServices)
	var all sync.WaitGroup
	for range 10 {
		all.Go(func() {
			if out, err := term.command("up").CombinedOutput(); err != nil {
				t.Errorf("%v\n%s", err, out)
			}
		})
	}
	all.Wait()
	log := testkit.Read(filepath.Join(term.home, "daemon.log"))
	if count := strings.Count(log, "daemon started"); count != 1 {
		t.Errorf("%d daemons started", count)
	}
	if count := strings.Count(log, "service started"); count != 2 {
		t.Errorf("%d services started, want 2", count)
	}
}

func TestDaemonIsDetachedFromItsClient(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, twoServices)
	// A script reads the output of lazydev and, as some test tools do, leaves
	// another file open. Both must end with the client.
	output, outputWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	extra, extraWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd := term.command("up")
	cmd.Stdout, cmd.Stderr = outputWriter, outputWriter
	cmd.ExtraFiles = []*os.File{extraWriter}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	outputWriter.Close()
	extraWriter.Close()

	closed := make(chan struct{})
	go func() {
		io.Copy(io.Discard, output)
		io.Copy(io.Discard, extra)
		close(closed)
	}()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	testkit.WaitFor(t, "the files of the client to be closed", func() bool {
		select {
		case <-closed:
			return true
		default:
			return false
		}
	})

	daemon := term.daemonPID()
	if group, err := syscall.Getpgid(daemon); err != nil || group != daemon {
		t.Errorf("the daemon is in the group %d (%v), want its own", group, err)
	}
	if tty, _ := exec.Command("ps", "-o", "tty=", "-p", strconv.Itoa(daemon)).Output(); strings.Trim(string(tty), "? \n") != "" {
		t.Errorf("the daemon has a terminal: %s", tty)
	}
}

func TestDaemonStop(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, twoServices)
	term.must("up")
	services, daemon := term.status(), term.daemonPID()

	term.must("daemon", "stop")
	for _, pid := range []int{daemon, *services["orders"].PID, *services["web"].PID} {
		if testkit.Exists(pid) {
			t.Errorf("process %d still runs", pid)
		}
	}
	if out := term.must("daemon", "stop"); !strings.Contains(out, "not running") {
		t.Errorf("a second stop prints %q", out)
	}
	if out := term.must("daemon", "status"); !strings.Contains(out, "not running") {
		t.Errorf("daemon status started a daemon: %q", out)
	}
	// The next command simply starts another one.
	if term.status()["web"].State != api.StateStopped {
		t.Error("web should be stopped")
	}
}

func TestCrashOfTheDaemon(t *testing.T) {
	t.Parallel()
	file := filepath.Join(testkit.Dir(t), "pid")
	term := newTerminal(t, fmt.Sprintf("services: { web: { command: sleep 1000 }, stubborn: { command: %q } }\n",
		"("+testkit.Helper(t, "stubborn", file)+"); true"))
	term.must("up")
	testkit.WaitFor(t, "the child to start", func() bool { return testkit.Read(file) != "" })
	child, _ := strconv.Atoi(testkit.Read(file))
	before := term.status()

	kill(t, term.daemonPID())
	if !testkit.Exists(child) || !testkit.Exists(*before["web"].PID) {
		t.Fatal("the services did not outlive the daemon, so this test checks nothing")
	}

	for name, service := range term.status() {
		if service.State != api.StateStopped {
			t.Errorf("%s is %s after the crash", name, service.State)
		}
	}
	for _, pid := range []int{child, *before["web"].PID, *before["stubborn"].PID} {
		testkit.WaitFor(t, "the leftovers to disappear", func() bool { return !testkit.Exists(pid) })
	}
	term.must("up", "web")
}

func TestCrashThenDeathOfTheLeader(t *testing.T) {
	t.Parallel()
	file := filepath.Join(testkit.Dir(t), "pid")
	term := newTerminal(t, fmt.Sprintf("services: { a: { command: %q } }\n", "("+testkit.Helper(t, "stubborn", file)+"); true"))
	term.must("up")
	testkit.WaitFor(t, "the child to start", func() bool { return testkit.Read(file) != "" })
	child, _ := strconv.Atoi(testkit.Read(file))
	leader := *term.status()["a"].PID

	kill(t, term.daemonPID())
	kill(t, leader)
	if !testkit.Exists(child) {
		t.Fatal("the child died with its leader, so this test checks nothing")
	}
	term.must("status")
	testkit.WaitFor(t, "the child to disappear", func() bool { return !testkit.Exists(child) })
}

// After a crash, the process ids in the records may belong to anybody.
func TestCrashNeverStopsAForeignProcess(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "services: { reused: { command: sleep 1000 }, group: { command: sleep 1000 } }\n")
	term.must("up")
	services := term.status()
	kill(t, term.daemonPID())
	kill(t, *services["reused"].PID)
	kill(t, *services["group"].PID)

	// One foreign process has the id of a leader. The other one is in a group
	// with the number of a leader that is gone, as after `a & exit`.
	same := foreign(t, "exec sleep 1000")
	file := filepath.Join(testkit.Dir(t), "pid")
	gone := foreign(t, testkit.Helper(t, "orphan", file))
	testkit.WaitFor(t, "the foreign leader to leave", func() bool { return testkit.Read(file) != "" && !testkit.Exists(gone) })
	member, _ := strconv.Atoi(testkit.Read(file))
	t.Cleanup(func() { syscall.Kill(member, syscall.SIGKILL) })
	changeRecord(t, term, "reused", same)
	changeRecord(t, term, "group", gone)

	term.must("status")
	if !testkit.Exists(same) {
		t.Error("a process with a reused id was killed")
	}
	if !testkit.Exists(member) {
		t.Error("a process in a reused group was killed")
	}
	if log := testkit.Read(filepath.Join(term.home, "daemon.log")); !strings.Contains(log, "left alone") {
		t.Errorf("the log does not mention the processes left alone:\n%s", log)
	}
}

// foreign starts a process that leads its own group and is not from LazyDev.
func foreign(t *testing.T, command string) int {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { cmd.Wait(); close(ended) }()
	t.Cleanup(func() { cmd.Process.Kill(); <-ended })
	return cmd.Process.Pid
}

// changeRecord gives the record of a service the process id of another one,
// as if the system had reused it.
func changeRecord(t *testing.T, term *terminal, service string, pid int) {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(term.home, "run", "*."+service+".json"))
	if len(files) != 1 {
		t.Fatalf("records of %s: %v", service, files)
	}
	var record map[string]any
	decoder := json.NewDecoder(strings.NewReader(testkit.Read(files[0])))
	decoder.UseNumber()
	if err := decoder.Decode(&record); err != nil {
		t.Fatal(err)
	}
	record["leader"].(map[string]any)["pid"] = pid
	content, _ := json.Marshal(record)
	testkit.Write(t, files[0], string(content))
}

func TestDaemonThatCannotStart(t *testing.T) {
	t.Parallel()
	term := &terminal{t: t, home: "/tmp/" + strings.Repeat("x", 100), user: testkit.Dir(t), dir: testkit.Dir(t)}
	if _, stderr, code := term.run("status"); code != 1 || !strings.Contains(stderr, "LAZYDEV_HOME") {
		t.Errorf("code %d, %s", code, stderr)
	}
}
