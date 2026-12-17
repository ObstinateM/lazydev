package e2e

import (
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

const twoServices = `name: shop
services:
  orders:
    command: sleep 1000
  web:
    command: sleep 1000
`

func TestUpStatusRestartDown(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, twoServices)

	if out := term.must("status"); strings.Count(out, "stopped") != 2 {
		t.Errorf("status before up:\n%s", out)
	}
	out := term.must("up")
	for _, want := range []string{"SERVICE", "orders", "web", "running"} {
		if !strings.Contains(out, want) {
			t.Errorf("up does not print %q:\n%s", want, out)
		}
	}
	// The client is gone, its services are not.
	before := term.status()
	for name, service := range before {
		if service.State != api.StateRunning || !testkit.Exists(*service.PID) {
			t.Errorf("%s does not run after the end of the client: %+v", name, service)
		}
	}

	term.must("restart", "web")
	after := term.status()
	if *after["orders"].PID != *before["orders"].PID || *after["web"].PID == *before["web"].PID {
		t.Error("restart web must replace web only")
	}

	out = term.must("down", "orders")
	if !strings.Contains(out, "stopped") || strings.Contains(out, "web") {
		t.Errorf("down orders must only show orders:\n%s", out)
	}
	if after := term.status(); after["orders"].State != api.StateStopped || after["web"].State != api.StateRunning {
		t.Errorf("down orders must only stop orders: %+v", after)
	}
	term.must("down")
	if testkit.Exists(*after["web"].PID) {
		t.Error("web still runs after down")
	}
}

// The names below are documented in docs/scripts-and-agents.md and used by scripts. A field
// may be added, none may change.
func TestStatusJSONFields(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "name: shop\nservices: { orders: { command: sleep 1000 }, web: { command: exit 2, port: "+
		strconv.Itoa(testkit.FreePort(t))+", depends_on: [orders] } }\n")
	if _, stderr, code := term.run("up"); code != 4 || !strings.Contains(stderr, "web: ended with exit code 2 before it was ready") {
		t.Errorf("up gives code %d, %s", code, stderr)
	}

	var ws map[string]any
	testkit.WaitFor(t, "web to fail", func() bool {
		ws = nil
		if err := json.Unmarshal([]byte(term.must("status", "--json")), &ws); err != nil {
			t.Fatal(err)
		}
		return ws["services"].([]any)[1].(map[string]any)["state"] == "failed"
	})
	if got, want := slices.Sorted(maps.Keys(ws)), []string{"default_changes", "default_preset", "error", "file", "git_warnings", "id", "includes", "local_files", "missing", "name",
		"opened_at", "personal", "preset", "preset_modified", "presets", "problems", "services", "warnings"}; !slices.Equal(got, want) {
		t.Errorf("workspace fields = %v, want %v", got, want)
	}
	orders, web := ws["services"].([]any)[0].(map[string]any), ws["services"].([]any)[1].(map[string]any)
	want := []string{"command", "config", "configs", "container", "data", "default_config", "default_mode", "depends_on", "differs", "error", "exit_code",
		"file", "files", "id", "image", "missing", "mode", "modes", "name", "next", "not_ready", "on_change", "origin", "outdated", "path", "pid", "port", "ready",
		"restart_at", "restarts", "seed", "shared_with", "skipped", "started_at", "started_by", "state", "stopped_at", "tab", "type", "url", "used_by", "wanted_mode"}
	for _, service := range []map[string]any{orders, web} {
		if got := slices.Sorted(maps.Keys(service)); !slices.Equal(got, want) {
			t.Errorf("service fields = %v, want %v", got, want)
		}
	}
	if orders["state"] != "running" || orders["port"] != nil || orders["exit_code"] != nil || orders["pid"] == nil ||
		orders["ready"] != true || orders["type"] != "service" || len(orders["depends_on"].([]any)) != 0 ||
		orders["mode"] != "local" || orders["url"] != "" || len(orders["outdated"].([]any)) != 0 ||
		fmt.Sprint(orders["modes"]) != "[map[name:local url:] map[name:off url:]]" ||
		orders["config"] != "default" || orders["default_config"] != "default" || fmt.Sprint(orders["configs"]) != "[map[changes:[] name:default]]" {
		t.Errorf("unexpected running service: %v", orders)
	}
	if web["exit_code"] != 2.0 || web["pid"] != nil || web["stopped_at"] == nil || web["ready"] != false ||
		fmt.Sprint(web["depends_on"], web["missing"]) != "[orders] []" {
		t.Errorf("unexpected failed service: %v", web)
	}

	var one api.Workspace
	if err := json.Unmarshal([]byte(term.must("status", "web", "--json")), &one); err != nil || len(one.Services) != 1 {
		t.Errorf("status web --json gives %+v, %v", one, err)
	}
}

func TestWorkspaceLookup(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "name: here\nservices: { a: { command: run } }\n")
	testkit.Write(t, filepath.Join(term.dir, "conf/other.yaml"), "name: direct\nservices: { b: { command: run } }\n")
	testkit.Write(t, filepath.Join(term.user, ".config/lazydev/perso.yaml"), "name: named\nservices: { c: { command: run } }\n")
	testkit.Write(t, filepath.Join(term.dir, "apps/web/index.ts"), "")
	term.dir = filepath.Join(term.dir, "apps/web")

	for want, args := range map[string][]string{
		"here":   {"status"},
		"direct": {"status", "-f", "../../conf/other.yaml"},
		"named":  {"-w", "perso", "status"},
	} {
		if out := term.must(args...); !strings.Contains(out, want) {
			t.Errorf("lazydev %v does not use %s:\n%s", args, want, out)
		}
	}
	if _, stderr, code := term.run("status", "-w", "a", "-f", "b"); code == 0 || stderr == "" {
		t.Error("-w and -f together were accepted")
	}
}

func TestErrorsOfTheFile(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "services:\n  orders:\n    comand: pnpm start\n    port: high\n")
	stdout, stderr, code := term.run("up")
	if code != 3 || stdout != "" {
		t.Errorf("code = %d, stdout = %q", code, stdout)
	}
	for _, want := range []string{"lazydev.yaml:3:5: unknown key \"comand\"", "lazydev.yaml:4:11: port of service \"orders\" must be a whole number"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("missing %q in:\n%s", want, stderr)
		}
	}
}

func TestUnknownService(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, twoServices)
	if _, stderr, code := term.run("up", "ordres"); code != 2 || !strings.Contains(stderr, `"ordres"`) || !strings.Contains(stderr, "orders, web") {
		t.Errorf("code %d, %s", code, stderr)
	}
}

func TestTakenPort(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port

	term := newTerminal(t, fmt.Sprintf("services: { api: { command: sleep 1000, port: %d }, web: { command: sleep 1000 } }\n", port))
	_, stderr, code := term.run("up")
	if code != 4 || !strings.Contains(stderr, fmt.Sprintf("api: port %d is already used by process %d", port, os.Getpid())) {
		t.Errorf("code %d, %s", code, stderr)
	}
	if term.status()["web"].State != api.StateRunning {
		t.Error("the service without a conflict did not start")
	}
}
