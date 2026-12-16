package testkit

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
	"time"
)

const helperVariable = "LAZYDEV_TESTKIT_HELPER"

// Main runs the tests of a package, or one of the helper programs below when
// the test binary was started through Helper. Call it from TestMain.
func Main(m *testing.M) {
	if name := os.Getenv(helperVariable); name != "" {
		os.Unsetenv(helperVariable)
		helpers[name](os.Args[1:])
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// IsHelper tells whether this process is about to run as a helper program.
func IsHelper() bool { return os.Getenv(helperVariable) != "" }

// Helper returns a shell command that runs a helper program:
//
//	listen <port>       listens on a port of localhost until it is stopped
//	stubborn <file>     ignores SIGTERM and writes its process id to the file
//	escape <file>       starts a stubborn child in a session of its own, then waits
//	orphan <file>       starts a stubborn child, then exits with code 3
func Helper(t testing.TB, name string, args ...any) string {
	t.Helper()
	if helpers[name] == nil {
		t.Fatalf("no helper named %s", name)
	}
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := fmt.Sprintf("%s=%s exec '%s'", helperVariable, name, program)
	for _, arg := range args {
		command += fmt.Sprintf(" '%v'", arg)
	}
	return command
}

var helpers = map[string]func(args []string){
	"listen": func(args []string) {
		listener, err := net.Listen("tcp", "127.0.0.1:"+args[0])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("listening on", args[0])
		for {
			if conn, err := listener.Accept(); err == nil {
				conn.Close()
			}
		}
	},
	"stubborn": func(args []string) {
		signal.Ignore(syscall.SIGTERM, syscall.SIGHUP, syscall.SIGPIPE)
		if err := os.WriteFile(args[0], fmt.Append(nil, os.Getpid()), 0o644); err != nil {
			os.Exit(1)
		}
		sleepForever()
	},
	"escape": func(args []string) {
		startStubborn(args[0], &syscall.SysProcAttr{Setsid: true})
		sleepForever()
	},
	"orphan": func(args []string) {
		startStubborn(args[0], nil)
		os.Exit(3)
	},
}

func startStubborn(file string, attributes *syscall.SysProcAttr) {
	program, err := os.Executable()
	if err != nil {
		panic(err)
	}
	child := exec.Command(program, file)
	child.Env = append(os.Environ(), helperVariable+"=stubborn")
	child.SysProcAttr = attributes
	if err := child.Start(); err != nil {
		panic(err)
	}
	for Read(file) == "" {
		time.Sleep(time.Millisecond)
	}
}

func sleepForever() {
	for {
		time.Sleep(time.Hour)
	}
}
