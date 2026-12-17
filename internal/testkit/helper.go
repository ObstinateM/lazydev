package testkit

import (
	"cmp"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/ObstinateM/lazydev/internal/home"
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
	// A test that forgets to choose its folders gets these, which cannot exist,
	// instead of those of the user.
	os.Setenv(home.Variable, "/dev/null/lazydev")
	os.Setenv(home.ConfigVariable, "/dev/null/lazydev")
	// No os.Exit: it would skip what TestMain does at its end, and go test uses
	// the result of Run anyway.
	m.Run()
}

// IsHelper tells whether this process is about to run as a helper program.
func IsHelper() bool { return os.Getenv(helperVariable) != "" }

// Helper returns a shell command that runs a helper program:
//
//	listen <port>       listens on a port of localhost until it is stopped
//	http <port> <file>  answers every request with the code written in the file,
//	                    and 503 without one
//	stubborn <file>     ignores SIGTERM and writes its process id to the file
//	escape <file>       starts a stubborn child in a session of its own, then waits
//	orphan <file>       starts a stubborn child, then exits with code 3
//	drip <file>         prints the file byte by byte, with a pause after each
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
	"http": func(args []string) {
		handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			code, _ := strconv.Atoi(Read(args[1]))
			w.Header().Set("Location", "http://localhost:1/never-followed")
			w.WriteHeader(cmp.Or(code, http.StatusServiceUnavailable))
		})
		fmt.Fprintln(os.Stderr, http.ListenAndServe("127.0.0.1:"+args[0], handler))
		os.Exit(1)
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
	"drip": func(args []string) {
		content, err := os.ReadFile(args[0])
		if err != nil {
			os.Exit(1)
		}
		for i := range content {
			os.Stdout.Write(content[i : i+1])
			time.Sleep(time.Millisecond)
		}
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
