package daemon_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// waitNotReady waits until a service gives this reason for not being ready.
func waitNotReady(t *testing.T, c *client.Client, ws api.Workspace, name, want string) {
	t.Helper()
	got := api.Service{}
	testkit.WaitFor(t, fmt.Sprintf("%s to say %q", name, want), func() bool {
		got = service(t, current(t, c, ws), name)
		return got.State == api.StateStarting && strings.Contains(got.NotReady, want)
	})
}

func TestReadyByHTTP(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	port, other := testkit.FreePort(t), testkit.FreePort(t)
	ws := open(t, c, fmt.Sprintf(`services:
  path: { command: %q, port: %d, ready: { http: /health } }
  url: { command: %q, ready: { http: "http://localhost:%d/health" } }
`, testkit.Helper(t, "http", port, "code"), port, testkit.Helper(t, "http", other, "code"), other))

	for _, code := range []int{200, 204, 302, 399} {
		testkit.Write(t, beside(ws, "code"), "404")
		startNow(t, h, ws)
		waitNotReady(t, c, ws, "path", fmt.Sprintf("http://localhost:%d/health answers with code 404", port))
		waitNotReady(t, c, ws, "url", fmt.Sprintf("http://localhost:%d/health answers with code 404", other))
		testkit.Write(t, beside(ws, "code"), "500")
		waitNotReady(t, c, ws, "path", "code 500")
		testkit.Write(t, beside(ws, "code"), fmt.Sprint(code))
		waitStates(t, c, ws, "path=running url=running")
		if _, err := c.Down(t.Context(), ws.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReadyByHTTPWithASelfSignedCertificate(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	ws := open(t, c, fmt.Sprintf("services: { a: { command: sleep 1000, ready: { http: %q } } }\n", server.URL))
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	waitStates(t, c, ws, "a=running")
}

func TestReadyByLog(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	// The words are cut by colours, as many dev servers print them. The second
	// service does not end its line.
	ws := open(t, c, fmt.Sprintf(`services:
  lines: { command: %q, ready: { log: "^ready in [0-9]+ ms$" } }
  prompt: { command: %q, ready: { log: "listening" } }
`, `printf 'ready in a moment\n'; `+gated("go", `printf '\033[32mready\033[0m in \033[1m12\033[22m ms\r\nmore\n'; sleep 1000`),
		gated("go", `printf 'now listen'; printf 'ing on 1'; sleep 1000`)))
	startNow(t, h, ws)
	waitNotReady(t, c, ws, "lines", `no line of the output matches "^ready in [0-9]+ ms$"`)
	waitNotReady(t, c, ws, "prompt", "listening")
	touch(t, ws, "go")
	waitStates(t, c, ws, "lines=running prompt=running")
}

func TestReadyByCommand(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  db:
    path: data
    shell: env FROM_SHELL=yes
    command: sleep 1000
    env: { FLAG: go }
    ready: { command: 'echo "no $FLAG yet"; [ "$FROM_SHELL" = yes ] && [ -e "$FLAG" ]' }
`)
	touch(t, ws, "data/other")
	startNow(t, h, ws)
	waitNotReady(t, c, ws, "db", "ends with code 1 (no go yet)")
	touch(t, ws, "data/go")
	waitStates(t, c, ws, "db=running")
}

// The check succeeds while the service is already gone.
func TestAnswerOfAnotherProgramDoesNotCount(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	var ws api.Workspace
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		touch(t, ws, "asked")
		testkit.WaitFor(t, "the service to end", func() bool {
			return service(t, current(t, c, ws), "a").PID == nil
		})
	}))
	defer server.Close()
	ws = open(t, c, fmt.Sprintf("services: { a: { command: %q, ready: { http: %q } } }\n", gated("asked", "exit 0"), server.URL))
	result, err := c.Up(t.Context(), ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	a := waitState(t, c, ws.ID, "a", api.StateFailed)
	if a.Error != "ended with exit code 0 before it was ready" || a.Ready {
		t.Errorf("%+v, first answer %+v", a, result)
	}
}
