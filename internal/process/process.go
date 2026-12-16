package process

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// gate waits for a line before it becomes the command. The daemon writes that
// line once the process is recorded, so a crash can never leave a command that
// nobody knows about: without the line, the input ends and the gate leaves.
const gate = `read -r _ && exec /bin/sh -c "$1"`

// outputDelay is how long to wait for the end of the output when a process
// that left the tree still holds it.
const outputDelay = 500 * time.Millisecond

// Spec describes a command to run.
type Spec struct {
	// Command runs through sh -c, in Dir, with exactly Env.
	Command string
	// Shell is a prefix that the whole command runs through, or "".
	Shell string
	Dir   string
	Env   []string
	// Output receives what the command prints, on both outputs. It is not
	// closed.
	Output io.Writer
	// Mark is unique to this run.
	Mark string
	// StopGrace is the delay between the request to end and the use of force.
	StopGrace time.Duration
}

// Exit says how a process ended.
type Exit struct {
	// Code is 128+n for a process killed by signal n.
	Code int
	// Requested is true when Stop was called before the process ended.
	Requested bool
}

// Process is a running command. It leads its own session, and so its own
// process group.
type Process struct {
	identity Identity
	stop     chan struct{}
	stopOnce sync.Once
	ended    chan struct{}
	done     chan struct{}
	// exit and err are written before done is closed.
	exit Exit
	err  error
}

// Start runs a command. It calls record with the identity of the new process
// before the command itself begins, and gives up when record fails.
func Start(spec Spec, record func(Identity) error) (*Process, error) {
	input, inputWriter, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer input.Close()
	output, outputWriter, err := os.Pipe()
	if err != nil {
		inputWriter.Close()
		return nil, err
	}
	defer outputWriter.Close()
	fail := func(err error) (*Process, error) {
		inputWriter.Close()
		output.Close()
		return nil, err
	}

	cmd := exec.Command("/bin/sh", "-c", gate, "sh", spec.script())
	cmd.Dir = spec.Dir
	cmd.Env = append(spec.Env[:len(spec.Env):len(spec.Env)], "PWD="+spec.Dir, markVariable+"="+spec.Mark)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = input, outputWriter, outputWriter
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	forking.RLock()
	err = cmd.Start() // returns after the exec
	forking.RUnlock()
	if err != nil {
		return fail(err)
	}
	abandon := func(err error) (*Process, error) {
		inputWriter.Close()
		_ = cmd.Wait()
		return fail(err)
	}
	identity, err := Identify(cmd.Process.Pid)
	if err != nil {
		return abandon(err)
	}
	if err := record(identity); err != nil {
		return abandon(err)
	}
	if _, err := inputWriter.WriteString("\n"); err != nil {
		return abandon(fmt.Errorf("the shell ended too early: %w", err))
	}

	p := &Process{
		identity: identity,
		stop:     make(chan struct{}),
		ended:    make(chan struct{}),
		done:     make(chan struct{}),
	}
	copied := make(chan struct{})
	go func() {
		defer close(copied)
		_, _ = io.Copy(spec.Output, output)
	}()
	go func() {
		defer close(p.done)
		p.follow(cmd, spec)
		// The input stays open until here, because many dev servers leave when
		// it ends.
		inputWriter.Close()
		select {
		case <-copied:
		case <-time.After(outputDelay):
		}
		output.Close()
		<-copied
	}()
	return p, nil
}

// follow waits for the end of the process, or for a request to stop it, then
// clears the whole tree and reads the exit code. The order matters: reading
// the exit code last keeps the process id reserved until the tree is gone.
func (p *Process) follow(cmd *exec.Cmd, spec Spec) {
	go func() {
		waitEnd(p.identity.PID)
		close(p.ended)
	}()
	select {
	case <-p.ended:
	case <-p.stop:
		p.exit.Requested = true
	}
	if p.err = newTree(p.identity, spec.Mark, true).stop(spec.StopGrace); p.err != nil {
		return
	}
	<-p.ended
	state, err := cmd.Process.Wait()
	if err != nil {
		p.err = err
		return
	}
	p.exit.Code = exitCode(state)
}

func exitCode(state *os.ProcessState) int {
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}
	return state.ExitCode()
}

// Identity returns the identity of the process that leads the tree.
func (p *Process) Identity() Identity { return p.identity }

// Ended is closed when the leader has ended. Some of its children may remain.
func (p *Process) Ended() <-chan struct{} { return p.ended }

// Done is closed when the whole tree is gone and its output was read.
func (p *Process) Done() <-chan struct{} { return p.done }

// Stop ends the whole tree and waits until it is gone.
func (p *Process) Stop() error {
	p.stopOnce.Do(func() { close(p.stop) })
	_, err := p.Result()
	return err
}

// Result waits for Done and tells how the process ended.
func (p *Process) Result() (Exit, error) {
	<-p.done
	return p.exit, p.err
}

// SameSession tells whether a process belongs to the session that another one
// leads, as every process of a command does unless it left on purpose.
func SameSession(pid, leader int) bool {
	processes, err := readTable()
	return err == nil && processes[pid].session == leader
}
