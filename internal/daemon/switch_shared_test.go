package daemon_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// effects describes changes, such as "orders restarts, mock stops".
func effects(changes []api.Change) string {
	var all []string
	for _, change := range changes {
		if effect := change.Effect(); effect != "" {
			all = append(all, change.Service+" "+effect)
		}
	}
	return strings.Join(all, ", ")
}

// wouldDo is what the menu of a service says about one of its modes.
func wouldDo(t *testing.T, options api.OptionList, name string) string {
	t.Helper()
	i := slices.IndexFunc(options.Options, func(o api.Option) bool { return o.Name == name })
	if i < 0 {
		t.Fatalf("no option %s in %+v", name, options)
	}
	return effects(options.Options[i].Changes)
}

// The menu promises what the switch then does, on the way there and back.
func TestOptionsSayWhatTheSwitchDoes(t *testing.T) {
	t.Parallel()
	s := newStack(t, shop(t))
	options := func() api.Options {
		t.Helper()
		options, err := s.c.Options(t.Context(), s.ws.ID, "billing")
		if err != nil {
			t.Fatal(err)
		}
		return options
	}
	now := options()
	if got := wouldDo(t, now.Mode, "local"); got != "" {
		t.Errorf("the current mode would do %s", got)
	}
	if got, want := wouldDo(t, now.Mode, "int"), "orders restarts, billing stops, billing-db stops, nothing needs it"; got != want {
		t.Errorf("int would do %s\nwant %s", got, want)
	}
	s.expectDid(s.mode("int", "billing"), "orders restarted, billing stopped, billing-db stopped")

	now = options()
	want := "orders restarts, billing starts, billing-db starts"
	for name, got := range map[string]string{
		"local": wouldDo(t, now.Mode, "local"), "the default": effects(now.Mode.DefaultChanges), "all": effects(now.Mode.AllDefaultChanges),
	} {
		if got != want {
			t.Errorf("%s would do %s\nwant %s", name, got, want)
		}
	}
	s.expectDid(s.mode("local", "billing"), "billing started, billing-db started, orders restarted")

	if _, err := s.c.Options(t.Context(), s.ws.ID, "nobody"); errorCode(err) != api.CodeServiceNotFound {
		t.Errorf("the options of an unknown service give %v", err)
	}
}

// sharedAPI are workspaces that share a service, whose configuration depends on
// the mode of another shared one.
func sharedAPI(t *testing.T) map[string]string {
	return map[string]string{
		"data": fmt.Sprintf(`services:
  api: { command: sleep 1000, env: { PAY: "${pay.url}" } }
  pay: { command: sleep 1000, port: %d, ready: { command: "true" }, remotes: { int: https://pay.int } }
`, testkit.FreePort(t)),
		"shop": "include: [data.yaml]\nservices: { web: { command: sleep 1000, depends_on: [api] } }\n",
		"blog": "include: [data.yaml]\nservices: { site: { command: sleep 1000, depends_on: [api] } }\n",
	}
}

func (m *team) switchTo(name, mode, service string) api.ActionResult {
	m.t.Helper()
	result, err := m.client.SetMode(m.t.Context(), m.open(name).ID, api.ModeRequest{Services: []string{service}, Mode: mode, SwitchOptions: patient()})
	if err != nil || len(result.Failures) > 0 {
		m.t.Fatalf("mode: %+v, %v", result.Failures, err)
	}
	return result
}

// A shared service has the choices of the workspace that started it. Only a
// switch there restarts it, for both.
func TestSwitchOfASharedService(t *testing.T) {
	t.Parallel()
	m := newTeam(t, "", sharedAPI(t))
	m.up("shop")
	m.up("blog", "site") // it does not use pay, which could not leave otherwise
	first, web, site := m.pid("shop", "api"), m.pid("shop", "web"), m.pid("blog", "site")

	// blog only joined.
	if got := did(m.switchTo("blog", "int", "pay")); got != "" {
		t.Errorf("the switch of blog did: %s", got)
	}
	if m.pid("shop", "api") != first {
		t.Error("blog restarted the service of shop")
	}

	options, err := m.client.Options(t.Context(), m.open("shop").ID, "pay")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := wouldDo(t, options.Mode, "int"), "api restarts, also for blog, pay stops"; got != want {
		t.Errorf("int would do %s\nwant %s", got, want)
	}
	if got := did(m.switchTo("shop", "int", "pay")); got != "api restarted, pay stopped" {
		t.Errorf("the switch of shop did: %s", got)
	}
	if m.pid("blog", "api") == first {
		t.Error("api did not restart")
	}
	if m.pid("shop", "web") != web || m.pid("blog", "site") != site {
		t.Error("what uses api restarted")
	}
}

// What a workspace does not need any more goes on for the other one.
func TestSwitchLeavesWhatAnotherWorkspaceUses(t *testing.T) {
	t.Parallel()
	files := two()
	files["shop"] = `include: [data.yaml]
services: { web: { command: sleep 1000, depends_on: [db], configs: { alone: { depends_on: [], env: { DB: none } } } } }
`
	m := newTeam(t, "", files)
	m.up("shop")
	m.up("blog")
	db := m.pid("shop", "db")
	result, err := m.client.SetConfig(t.Context(), m.open("shop").ID, api.ConfigRequest{Services: []string{"web"}, Config: "alone", SwitchOptions: patient()})
	if err != nil || len(result.Failures) > 0 || did(result) != "web restarted" {
		t.Fatalf("the switch did %s, %+v, %v", did(result), result.Failures, err)
	}
	m.expect("blog", "site=running(blog) db=running(blog)")
	if m.pid("blog", "db") != db {
		t.Error("db restarted")
	}
}
