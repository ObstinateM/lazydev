package daemon_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// stack is a workspace that runs while its modes and configs change.
type stack struct {
	t  *testing.T
	c  *client.Client
	ws api.Workspace
	// runs has the run of each service at the last call of mark.
	runs map[string]run
}

type run struct {
	pid       int
	startedAt time.Time
}

// newStack opens a workspace file and starts services, or all of them.
func newStack(t *testing.T, content string, services ...string) *stack {
	t.Helper()
	c, _ := testkit.Daemon(t, "")
	s := &stack{t: t, c: c, ws: open(t, c, content)}
	mustUp(t, c, s.ws, services...)
	s.mark()
	return s
}

func (s *stack) path(name string) string { return beside(s.ws, name) }

func (s *stack) now() api.Workspace { return current(s.t, s.c, s.ws) }

func runOf(service api.Service) run {
	if service.PID == nil {
		return run{}
	}
	return run{*service.PID, *service.StartedAt}
}

// mark notes the runs, once everything that started is ready.
func (s *stack) mark() {
	s.t.Helper()
	testkit.WaitFor(s.t, "everything to be ready", func() bool {
		return !slices.ContainsFunc(s.now().Services, func(service api.Service) bool { return service.State.Active() && !service.Ready })
	})
	s.runs = map[string]run{}
	for _, service := range s.now().Services {
		s.runs[service.Name] = runOf(service)
	}
}

// changed names the services with another process than at the last mark: new for
// one that was down, other, or gone.
func (s *stack) changed() string {
	var all []string
	for _, service := range s.now().Services {
		before, now := s.runs[service.Name], runOf(service)
		switch {
		case before.pid == now.pid && before.startedAt.Equal(now.startedAt):
		case before.pid == 0:
			all = append(all, "new "+service.Name)
		case now.pid == 0:
			all = append(all, "gone "+service.Name)
		default:
			all = append(all, "other "+service.Name)
		}
	}
	return strings.Join(all, ", ")
}

func (s *stack) expectChanged(want string) {
	s.t.Helper()
	if got := s.changed(); got != want {
		s.t.Errorf("the processes: %s\nwant %s", got, want)
	}
}

// patient waits for the end of a switch.
func patient() api.SwitchOptions {
	wait := 20_000
	return api.SwitchOptions{WaitMS: &wait}
}

func (s *stack) ask(mode, service string) api.ActionResult {
	s.t.Helper()
	return s.answer(s.c.SetMode(s.t.Context(), s.ws.ID, api.ModeRequest{Services: []string{service}, Mode: mode, SwitchOptions: patient()}))
}

func (s *stack) askConfig(config, service string) api.ActionResult {
	s.t.Helper()
	return s.answer(s.c.SetConfig(s.t.Context(), s.ws.ID, api.ConfigRequest{Services: []string{service}, Config: config, SwitchOptions: patient()}))
}

func (s *stack) answer(result api.ActionResult, err error) api.ActionResult {
	s.t.Helper()
	if err != nil {
		s.t.Fatal(err)
	}
	return result
}

// mode switches a service, which must succeed, and returns what it did.
func (s *stack) mode(mode, service string) string { s.t.Helper(); return s.fine(s.ask(mode, service)) }

func (s *stack) config(config, service string) string {
	s.t.Helper()
	return s.fine(s.askConfig(config, service))
}

func (s *stack) fine(result api.ActionResult) string {
	s.t.Helper()
	if len(result.Failures) > 0 {
		s.t.Fatalf("%+v", result.Failures)
	}
	return did(result)
}

// did describes the steps of a switch, such as "orders restarted".
func did(result api.ActionResult) string {
	var all []string
	for _, step := range result.Steps {
		all = append(all, step.Service+" "+string(step.Action))
	}
	return strings.Join(all, ", ")
}

func (s *stack) expectDid(got, want string) {
	s.t.Helper()
	if got != want {
		s.t.Errorf("the switch did: %s\nwant %s", got, want)
	}
}

func failures(result api.ActionResult) string {
	var all []string
	for _, f := range result.Failures {
		all = append(all, f.Service+" "+f.Message)
	}
	return strings.Join(all, "\n")
}

// counted runs a command that notes each of its starts in a file.
func counted(name string) string {
	return fmt.Sprintf(`"echo started >> %s.runs; exec sleep 1000"`, name)
}

func (s *stack) starts(name string) int {
	return strings.Count(testkit.Read(s.path(name+".runs")), "started")
}

// shop has a front, two services, and what only one of them needs.
func shop(t *testing.T) string {
	return fmt.Sprintf(`services:
  web: { command: sleep 1000, depends_on: [orders], env: { ORDERS: "${orders.url}" } }
  orders: { command: sleep 1000, port: %d, ready: { command: "true" }, depends_on: [billing], env: { BILLING: "${billing.url}" } }
  billing:
    command: sleep 1000
    port: %d
    ready: { command: "test ! -e billing-is-slow" }
    depends_on: [billing-db]
    remotes: { int: "https://billing.int", staging: "https://billing.staging" }
  billing-db: { command: sleep 1000 }
  mail: { command: sleep 1000 }
`, testkit.FreePort(t), testkit.FreePort(t))
}

func TestSwitchRestartsOnlyWhatItChanges(t *testing.T) {
	t.Parallel()
	s := newStack(t, shop(t))
	s.expectDid(s.mode("int", "billing"), "orders restarted, billing stopped, billing-db stopped")
	// orders has the same address as before, so web has no reason to restart.
	s.expectChanged("other orders, gone billing, gone billing-db")
	for _, service := range s.now().Services {
		if len(service.Outdated) > 0 || len(service.Missing) > 0 || service.Next != "" {
			t.Errorf("%s: %+v", service.Name, service)
		}
	}
	if got := environmentOf(t, s.c, s.ws, "orders")["BILLING"]; got != "https://billing.int" {
		t.Errorf("orders has the address %s", got)
	}

	s.mark()
	s.expectDid(s.mode("staging", "billing"), "orders restarted")
	s.expectChanged("other orders")

	s.mark()
	s.expectDid(s.mode("local", "billing"), "billing started, billing-db started, orders restarted")
	s.expectChanged("other orders, new billing, new billing-db")

	s.mark()
	s.expectDid(s.mode("local", "billing"), "")
	s.expectDid(s.mode("", "billing"), "")
	s.expectChanged("")
}

// environmentOf returns the variables that the process of a service received.
func environmentOf(t *testing.T, c *client.Client, ws api.Workspace, name string) map[string]string {
	t.Helper()
	config, err := c.Config(t.Context(), ws.ID, name)
	if err != nil {
		t.Fatal(err)
	}
	all := map[string]string{}
	for _, v := range config.Variables {
		if v.Running != nil {
			all[v.Name] = *v.Running
		}
	}
	return all
}

// What runs works with the old configuration until the new one can work.
func TestSwitchWaitsForWhatBecomesNecessary(t *testing.T) {
	t.Parallel()
	s := newStack(t, shop(t))
	s.mode("int", "billing")
	s.mark()
	testkit.Write(t, s.path("billing-is-slow"), "")

	short := 1
	result := s.answer(s.c.SetMode(t.Context(), s.ws.ID, api.ModeRequest{
		Services: []string{"billing"}, Mode: "local", SwitchOptions: api.SwitchOptions{WaitMS: &short},
	}))
	if len(result.Failures) > 0 || result.Overtaken {
		t.Errorf("%+v", result)
	}
	testkit.WaitFor(t, "billing to start", func() bool { return service(t, s.now(), "billing").PID != nil })
	testkit.WaitFor(t, "orders to be announced", func() bool { return service(t, s.now(), "orders").Next == api.NextRestart })
	s.expectChanged("new billing, new billing-db")

	if err := os.Remove(s.path("billing-is-slow")); err != nil {
		t.Fatal(err)
	}
	testkit.WaitFor(t, "the switch to end", func() bool {
		orders := service(t, s.now(), "orders")
		return orders.Next == "" && orders.Ready && len(orders.Outdated) == 0
	})
	s.expectChanged("other orders, new billing, new billing-db")
	if billing, orders := service(t, s.now(), "billing"), service(t, s.now(), "orders"); orders.StartedAt.Before(*billing.StartedAt) {
		t.Error("orders restarted before billing was there")
	}
}

func TestSwitchThatFailsLeavesWhatRuns(t *testing.T) {
	t.Parallel()
	s := newStack(t, strings.Replace(shop(t), "test ! -e billing-is-slow", "false", 1), "mail")
	s.mode("int", "billing")
	mustUp(t, s.c, s.ws)
	s.mark()
	// It ends before it is ready.
	s.ws = reopen(t, s.c, s.ws, strings.Replace(testkit.Read(s.ws.File), "    command: sleep 1000\n    port", "    command: exit 3\n    port", 1))

	result := s.ask("local", "billing")
	want := "orders still runs with its old configuration, because billing failed\nbilling ended with exit code 3 before it was ready"
	if got := failures(result); got != want {
		t.Errorf("the failures are\n%s\nwant\n%s", got, want)
	}
	s.expectChanged("new billing-db")
	orders := service(t, result.Workspace, "orders")
	if !orders.State.Active() || !strings.Contains(strings.Join(result.Workspace.Warnings, "\n"),
		"orders still runs with its old configuration, because billing failed. To try again: lazydev restart orders") {
		t.Errorf("orders is %s, warnings: %q", orders.State, result.Workspace.Warnings)
	}
	if got := environmentOf(t, s.c, s.ws, "orders")["BILLING"]; got != "https://billing.int" {
		t.Errorf("orders has the address %s", got)
	}

	// The same choice tries again, once the cause is gone.
	s.ws = reopen(t, s.c, s.ws, strings.NewReplacer("exit 3", "sleep 1000", `command: "false"`, `command: "true"`).Replace(testkit.Read(s.ws.File)))
	s.expectDid(s.mode("local", "billing"), "billing started, orders restarted")
	s.expectChanged("other orders, new billing, new billing-db")
	if warnings := s.now().Warnings; len(warnings) > 0 {
		t.Errorf("warnings = %q", warnings)
	}
}

// A service that cannot start again as it would be keeps what it has.
func TestSwitchThatCannotRestart(t *testing.T) {
	t.Parallel()
	s := newStack(t, shop(t))
	result := s.ask("off", "billing")
	if got := failures(result); !strings.Contains(got, "orders still runs with its old configuration, because BILLING has no value, because billing is off") ||
		!strings.Contains(got, "billing still runs on this machine, because a service that keeps its old configuration uses it") {
		t.Errorf("the failures are\n%s", got)
	}
	s.expectChanged("")
	s.expectDid(s.mode("int", "billing"), "orders restarted, billing stopped, billing-db stopped")
}

func TestSwitchOrder(t *testing.T) {
	t.Parallel()
	// The file has them in another order than their needs.
	s := newStack(t, `services:
  front: { command: "echo front >> order; exec sleep 1000", depends_on: [middle], env: { A: "${api.url}" } }
  middle: { command: "echo middle >> order; exec sleep 1000", ready: { command: "true" }, depends_on: [back], env: { A: "${api.url}" } }
  back: { command: "echo back >> order; exec sleep 1000", ready: { command: "true" }, env: { A: "${api.url}" } }
  other: { command: "echo other >> order; exec sleep 1000" }
  api: { command: sleep 1000, port: `+fmt.Sprint(testkit.FreePort(t))+`, ready: { command: "true" }, remotes: { int: https://api.int } }
`)
	order := func() string { return strings.Join(strings.Fields(testkit.Read(s.path("order"))), " ") }
	testkit.WaitFor(t, "the first start", func() bool { return len(order()) == len("front middle back other") })
	testkit.Write(t, s.path("order"), "")
	s.expectDid(s.mode("int", "api"), "front restarted, middle restarted, back restarted, api stopped")
	testkit.WaitFor(t, "the order of the needs", func() bool { return order() == "back middle front" })
	s.expectChanged("other front, other middle, other back, gone api")
}

// Nothing is stopped that the user started, or that something else needs.
func TestSwitchStopsWhatBecameUseless(t *testing.T) {
	t.Parallel()
	content := `services:
  orders:
    command: sleep 1000
    depends_on: [mock]
    configs: { real: { depends_on: [], env: { REAL: 1 } } }
  mock: { command: sleep 1000, depends_on: [mock-data] }
  mock-data: { command: sleep 1000 }
  tool: { command: sleep 1000 }
`
	for name, test := range map[string]struct {
		started [][]string
		then    string
		changed string
	}{
		"as a need":        {[][]string{{"orders"}}, "orders restarted, mock stopped, mock-data stopped", "other orders, gone mock, gone mock-data"},
		"by its name":      {[][]string{{"orders"}, {"mock"}}, "orders restarted", "other orders"},
		"by its name only": {[][]string{{"orders", "mock-data"}}, "orders restarted, mock stopped", "other orders, gone mock"},
		"all of them":      {[][]string{{}}, "orders restarted, mock stopped, mock-data stopped", "other orders, gone mock, gone mock-data"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStack(t, content, test.started[0]...)
			for _, names := range test.started[1:] {
				mustUp(t, s.c, s.ws, names...)
			}
			s.expectDid(s.config("real", "orders"), test.then)
			s.expectChanged(test.changed)
		})
	}
}

// Who restarts a service by its name does not ask to keep it.
func TestSwitchStopsANeedThatWasRestarted(t *testing.T) {
	t.Parallel()
	s := newStack(t, `services:
  orders: { command: sleep 1000, depends_on: [db], remotes: { int: https://orders.int } }
  db: { command: sleep 1000 }
  web: { command: sleep 1000 }
`, "orders", "web")
	restart(t, s.c, s.ws, "db")
	s.expectDid(s.mode("int", "orders"), "orders stopped, db stopped")

	mustUp(t, s.c, s.ws, "web", "db")
	s.expectDid(s.mode("local", "orders"), "orders started")
	s.expectDid(s.mode("int", "orders"), "orders stopped")
	if got := states(s.now()); got != "orders=remote db=running web=running" {
		t.Errorf("states = %s", got)
	}
}

// What the user stopped stays down.
func TestSwitchLeavesWhatIsDown(t *testing.T) {
	t.Parallel()
	s := newStack(t, shop(t))
	down(t, s.c, s.ws, "web", "orders")
	s.mark()
	s.expectDid(s.mode("int", "billing"), "billing stopped, billing-db stopped")
	s.expectChanged("gone billing, gone billing-db")

	if _, err := s.c.Down(t.Context(), s.ws.ID); err != nil {
		t.Fatal(err)
	}
	s.mark()
	s.expectDid(s.mode("local", "billing"), "")
	s.expectChanged("")
}

func TestOnChangeNone(t *testing.T) {
	t.Parallel()
	s := newStack(t, fmt.Sprintf(`services:
  web:
    command: sleep 1000
    on_change: none
    files: [{ target: env.json, set: { api: "${orders.url}" } }]
    configs: { logs: { env: { LEVEL: debug } } }
  orders: { command: sleep 1000, port: %d, ready: { command: "true" }, remotes: { int: https://orders.int } }
`, testkit.FreePort(t)))
	s.expectDid(s.mode("int", "orders"), "web updated, orders stopped")
	s.expectChanged("gone orders")
	if got := testkit.Read(s.path("env.json")); !strings.Contains(got, "https://orders.int") {
		t.Errorf("the file is %s", got)
	}
	if web := service(t, s.now(), "web"); len(web.Outdated) > 0 || web.OnChange != api.OnChangeNone {
		t.Errorf("%+v", web)
	}

	// The process cannot see a new variable, so the user has to restart it.
	s.mark()
	result := s.askConfig("logs", "web")
	s.expectDid(s.fine(result), "web left")
	if want := "with its old LEVEL, because its on_change is none"; result.Steps[0].Reason != want {
		t.Errorf("the reason is %q, want %q", result.Steps[0].Reason, want)
	}
	s.expectChanged("")
	if web := service(t, s.now(), "web"); strings.Join(web.Outdated, " ") != "LEVEL" {
		t.Errorf("outdated = %v", web.Outdated)
	}
	restart(t, s.c, s.ws, "web")
	if web := service(t, s.now(), "web"); len(web.Outdated) > 0 {
		t.Errorf("outdated = %v", web.Outdated)
	}
}

// A watcher must not wake up for a file whose content is already right.
func TestSwitchWritesOnlyTheFilesThatChange(t *testing.T) {
	t.Parallel()
	s := newStack(t, `services:
  web:
    command: sleep 1000
    on_change: none
    files:
      - { target: api.json, set: { api: "${orders.url}" } }
      - { target: name.json, set: { name: shop } }
  orders: { command: sleep 1000, remotes: { int: https://orders.int, dev: https://orders.dev }, mode: dev }
`)
	before := modified(t, s.path("name.json"))
	s.expectDid(s.mode("int", "orders"), "web updated")
	if !modified(t, s.path("name.json")).Equal(before) {
		t.Error("name.json was written again")
	}
	if got := testkit.Read(s.path("api.json")); !strings.Contains(got, "orders.int") {
		t.Errorf("api.json is %s", got)
	}
}

// The second choice comes while what the first one needs is not ready. The first
// one must leave no trace.
func TestLastSwitchWins(t *testing.T) {
	t.Parallel()
	s := newStack(t, shop(t))
	s.mode("int", "billing")
	s.mark()
	testkit.Write(t, s.path("billing-is-slow"), "")

	first := make(chan api.ActionResult, 1)
	go func() {
		result, err := s.c.SetMode(t.Context(), s.ws.ID, api.ModeRequest{Services: []string{"billing"}, Mode: "local", SwitchOptions: patient()})
		if err != nil {
			t.Error(err)
		}
		first <- result
	}()
	waitState(t, s.c, s.ws.ID, "billing", api.StateStarting)
	s.expectDid(s.mode("int", "billing"), "billing stopped, billing-db stopped")
	if result := <-first; !result.Overtaken || len(result.Failures) > 0 {
		t.Errorf("the first answer is %+v", result)
	}
	// orders never knew.
	s.expectChanged("")
}

func TestQuickSwitchesInARow(t *testing.T) {
	t.Parallel()
	s := newStack(t, shop(t))
	none := 0
	for _, mode := range []string{"int", "local", "staging", "local", "int", "staging"} {
		s.answer(s.c.SetMode(t.Context(), s.ws.ID, api.ModeRequest{
			Services: []string{"billing"}, Mode: mode, SwitchOptions: api.SwitchOptions{WaitMS: &none},
		}))
	}
	s.mode("int", "billing")
	s.mode("staging", "billing")
	if got := states(s.now()); got != "web=running orders=running billing=remote billing-db=stopped mail=running" {
		t.Errorf("states = %s", got)
	}
	if got := environmentOf(t, s.c, s.ws, "orders")["BILLING"]; got != "https://billing.staging" {
		t.Errorf("orders has the address %s", got)
	}
	for _, name := range []string{"web", "mail"} {
		if runOf(service(t, s.now(), name)) != s.runs[name] {
			t.Errorf("%s has another process", name)
		}
	}
}

// A stop by the user wins over what a switch had left to do.
func TestStopDuringASwitch(t *testing.T) {
	t.Parallel()
	for name, services := range map[string][]string{"one": {"orders"}, "all": {}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStack(t, shop(t))
			s.mode("int", "billing")
			testkit.Write(t, s.path("billing-is-slow"), "")
			none := 0
			s.answer(s.c.SetMode(t.Context(), s.ws.ID, api.ModeRequest{
				Services: []string{"billing"}, Mode: "local", SwitchOptions: api.SwitchOptions{WaitMS: &none},
			}))
			waitState(t, s.c, s.ws.ID, "billing", api.StateStarting)
			if _, err := s.c.Down(t.Context(), s.ws.ID, services...); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(s.path("billing-is-slow")); err != nil {
				t.Fatal(err)
			}
			want := "web=running orders=stopped billing=running billing-db=running mail=running"
			if name == "all" {
				want = "web=stopped orders=stopped billing=stopped billing-db=stopped mail=stopped"
			}
			waitStates(t, s.c, s.ws, want)
			// Another choice goes after the switch, so nothing is left of it.
			s.askConfig("", "mail")
			if got := states(s.now()); got != want {
				t.Errorf("states = %s", got)
			}
		})
	}
}

func TestSwitchWithAnInvalidFile(t *testing.T) {
	t.Parallel()
	s := newStack(t, shop(t))
	content := testkit.Read(s.ws.File)
	testkit.Write(t, s.ws.File, strings.Replace(content, "depends_on: [billing]", "depends_on: [biling]", 1))
	ws, err := s.c.Open(t.Context(), api.OpenRequest{Dir: filepath.Dir(s.ws.File)})
	if err != nil || len(ws.Problems) == 0 {
		t.Fatalf("%+v, %v", ws.Problems, err)
	}
	_, err = s.c.SetMode(t.Context(), s.ws.ID, api.ModeRequest{Services: []string{"billing"}, Mode: "int", SwitchOptions: patient()})
	if errorCode(err) != api.CodeInvalidWorkspace || !strings.Contains(err.Error(), "biling") {
		t.Errorf("got %v", err)
	}
	s.expectChanged("")
	if mode := service(t, s.now(), "billing").Mode; mode != "local" {
		t.Errorf("the mode is %s", mode)
	}
	s.ws = reopen(t, s.c, s.ws, content)
	s.mode("int", "billing")
}

// An edit of the file waits for the user, also when another choice comes.
func TestSwitchLeavesWhatTheFileChanged(t *testing.T) {
	t.Parallel()
	s := newStack(t, shop(t))
	s.ws = reopen(t, s.c, s.ws, strings.Replace(testkit.Read(s.ws.File), "mail: { command: sleep 1000", "mail: { command: sleep 1000, env: { A: 1 }", 1))
	s.expectDid(s.mode("int", "billing"), "orders restarted, billing stopped, billing-db stopped")
	if mail := service(t, s.now(), "mail"); runOf(mail) != s.runs["mail"] || strings.Join(mail.Outdated, " ") != "A" {
		t.Errorf("mail: %+v", mail)
	}
}

// How a service says that it is ready is not its own business.
func TestSwitchOfReadyOnly(t *testing.T) {
	t.Parallel()
	s := newStack(t, `services:
  orders: { command: sleep 1000, ready: { command: "true" }, configs: { slow: { ready: { command: "true", timeout: 9m } } } }
`)
	s.expectDid(s.config("slow", "orders"), "")
	s.expectChanged("")
	if orders := service(t, s.now(), "orders"); len(orders.Outdated) > 0 || orders.Config != "slow" {
		t.Errorf("%+v", orders)
	}
}

// A task that already ran has nothing to do again, unless it would do something
// else.
func TestSwitchRunsATaskAgainOnlyIfItChanges(t *testing.T) {
	t.Parallel()
	s := newStack(t, `services:
  orders: { command: sleep 1000, depends_on: [migrate], env: { API: "${api.url}" }, configs: { loud: { env: { LEVEL: 1 } } } }
  migrate:
    type: task
    command: echo started >> migrate.runs
    allow_remote: true
    configs: { more: { env: { MORE: 1 } } }
  api: { command: sleep 1000, remotes: { int: https://api.int, dev: https://api.dev }, mode: dev }
`)
	s.expectDid(s.mode("int", "api"), "orders restarted")
	s.expectDid(s.config("loud", "orders"), "orders restarted")
	if got := s.starts("migrate"); got != 1 {
		t.Errorf("the task ran %d times", got)
	}
}

// Without a restart, only the choice changes. The same one applies it later.
func TestChoiceWithoutARestart(t *testing.T) {
	t.Parallel()
	s := newStack(t, shop(t))
	setMode(t, s.c, s.ws, "int", "billing")
	s.expectChanged("gone billing")
	if orders := service(t, s.now(), "orders"); strings.Join(orders.Outdated, " ") != "BILLING" {
		t.Errorf("outdated = %v", orders.Outdated)
	}
	// Another choice has nothing to do with it.
	s.expectDid(s.config("", "mail"), "")
	s.expectDid(s.mode("int", "billing"), "orders restarted, billing-db stopped")
	s.expectChanged("other orders, gone billing, gone billing-db")
}

// An automatic restart after a switch does not wait for what left.
func TestNeedsAfterASwitch(t *testing.T) {
	t.Parallel()
	s := newStack(t, `services:
  orders: { command: sleep 1000, restart: on-failure, depends_on: [billing] }
  billing: { command: sleep 1000, remotes: { int: https://billing.int } }
`)
	s.expectDid(s.mode("int", "billing"), "billing stopped")
	s.expectChanged("gone billing")
	kill(t, *service(t, s.now(), "orders").PID)
	testkit.WaitFor(t, "orders to be back", func() bool {
		orders := service(t, s.now(), "orders")
		return orders.State == api.StateRunning && runOf(orders) != s.runs["orders"]
	})
}

func TestPresetSwitchesOnce(t *testing.T) {
	t.Parallel()
	s := newStack(t, strings.Replace(shop(t), "orders: { command: sleep 1000", "orders: { command: "+counted("orders"), 1)+
		"presets:\n  remote: { billing: int, web: { mode: local } }\n  all-local: {}\n")
	preset := func(name string) string {
		return s.fine(s.answer(s.c.SetPreset(t.Context(), s.ws.ID, api.PresetRequest{Preset: name, SwitchOptions: patient()})))
	}
	s.expectDid(preset("remote"), "orders restarted, billing stopped, billing-db stopped")
	s.expectDid(preset("all-local"), "billing started, billing-db started, orders restarted")
	testkit.WaitFor(t, "one restart for each preset", func() bool { return s.starts("orders") == 3 })
	result, err := s.c.UpPreset(t.Context(), s.ws.ID, "remote")
	if err != nil || len(result.Failures) > 0 {
		t.Fatal(err, result.Failures)
	}
	s.expectDid(did(result), "orders restarted, billing stopped, billing-db stopped")
}

// A start that another request stopped did not fail.
func TestStopOfAStart(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services: { slow: { command: sleep 1000, ready: { command: "false" } } }`+"\n")
	answered := make(chan api.ActionResult, 1)
	go func() {
		result, err := c.Up(t.Context(), ws.ID)
		if err != nil {
			t.Error(err)
		}
		answered <- result
	}()
	waitState(t, c, ws.ID, "slow", api.StateStarting)
	down(t, c, ws)
	if result := <-answered; len(result.Failures) > 0 || strings.Join(result.Replaced, " ") != "slow" {
		t.Errorf("failures %+v, replaced %v", result.Failures, result.Replaced)
	}
}

func modified(t *testing.T, path string) time.Time {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.ModTime()
}

func kill(t *testing.T, pid int) {
	t.Helper()
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
}
