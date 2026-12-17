package daemon_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
)

// configured are workspaces that may want a shared service with other configs.
func configured() map[string]string {
	return map[string]string{
		"data": `services:
  api:
    command: echo base >> api; sleep 1000
    depends_on: [db]
    configs: { alone: { command: echo alone >> api; sleep 1000, depends_on: [] } }
  db: { command: sleep 1000 }
`,
		"shop": "include: [data.yaml]\nservices: { web: { command: sleep 1000, depends_on: [api] } }\n",
		"blog": "include: [data.yaml]\nservices: { site: { command: sleep 1000, depends_on: [api] } }\n",
	}
}

func (m *team) config(name, config, service string) api.ActionResult {
	m.t.Helper()
	result, err := m.client.SetConfig(m.t.Context(), m.open(name).ID, api.ConfigRequest{Services: []string{service}, Config: config, SwitchOptions: noRestart})
	if err != nil || len(result.Failures) != 0 {
		m.t.Fatalf("config: %+v, %v", result.Failures, err)
	}
	return result
}

func TestASharedServiceKeepsItsConfig(t *testing.T) {
	m := newTeam(t, "", configured())
	shop := m.up("shop")
	waitFile(t, shop, "api", "base")
	m.config("blog", "alone", "api")
	blog := m.up("blog")
	// What api really needs counts for both, whatever the config that blog wants.
	m.expect("blog", "site=running(blog) api=running(blog shop) db=running(blog shop)")
	one := service(t, blog, "api")
	if one.Config != "alone" || one.StartedBy == nil || one.StartedBy.Name != "shop" || len(one.Outdated) != 0 ||
		!slices.Equal(one.Differs, []string{"command", "depends_on"}) {
		t.Errorf("unexpected service: %+v", one)
	}
	want := "api keeps its config default, because the workspace shop started it. To restart it with alone, for all: lazydev restart api"
	if !slices.Contains(blog.Warnings, want) {
		t.Errorf("warnings = %q", blog.Warnings)
	}
	if one := service(t, m.open("shop"), "api"); len(one.Differs) != 0 || len(one.Outdated) != 0 || one.StartedBy.Name != "shop" {
		t.Errorf("unexpected service of shop: %+v", one)
	}

	// Alone, blog only has to restart it.
	m.down("shop")
	blog = m.expect("blog", "site=running(blog) api=running(blog) db=running(blog)")
	if one := service(t, blog, "api"); !slices.Equal(one.Outdated, []string{"command", "depends_on"}) || len(one.Differs) != 0 || one.StartedBy != nil {
		t.Errorf("unexpected service: %+v", one)
	}
	restart(t, m.client, blog, "api")
	waitFile(t, blog, "api", "base\nalone")
}

// A choice of one workspace does not run a task again on the data of another.
func TestASharedTaskKeepsTheConfigOfItsRun(t *testing.T) {
	files := configured()
	files["data"] = `services:
  db: { command: sleep 1000 }
  migrate:
    type: task
    command: echo base >> migrate
    depends_on: [db]
    configs: { full: { command: echo full >> migrate } }
`
	files["shop"] = strings.ReplaceAll(files["shop"], "[api]", "[migrate]")
	files["blog"] = strings.ReplaceAll(files["blog"], "[api]", "[migrate]")
	m := newTeam(t, "", files)
	shop := m.up("shop")
	m.config("blog", "full", "migrate")
	for range 2 {
		m.up("blog")
		m.expect("blog", "site=running(blog) db=running(blog shop) migrate=done(blog shop)")
		waitFile(t, shop, "migrate", "base")
	}
	// By its name, it runs as blog wants it. A change of the file is for all.
	m.up("blog", "migrate")
	waitFile(t, shop, "migrate", "base\nfull")
	m.write("data", strings.Replace(files["data"], "echo full", "echo more", 1))
	m.up("blog", "site")
	waitFile(t, shop, "migrate", "base\nfull\nmore")
}

// Whether a service only serves others is a question for each workspace: what
// needs it in one file says nothing about another one that has the same service.
func TestWhatServesOthersCountsPerWorkspace(t *testing.T) {
	files := configured()
	files["data"] = "services: { db: { command: sleep 1000 } }\n"
	files["shop"] = "include: [data.yaml]\nservices: { web: { command: sleep 1000, depends_on: [db], mode: int, remotes: { int: https://web.example.com } } }\n"
	files["tool"] = "include: [data.yaml]\nservices: { view: { command: sleep 1000 } }\n"
	files["all"] = "include: [shop.yaml, tool.yaml]\n"
	m := newTeam(t, "", files)
	// In shop, only the remote service needs the database.
	m.up("shop")
	m.expect("shop", "web=remote db=stopped")
	m.up("all")
	m.expect("all", "web=remote db=stopped view=running(all)")
	// In tool, nothing needs it, so it is there for itself.
	m.up("tool")
	m.expect("tool", "view=running(all tool) db=running(tool)")
	// That it runs changes nothing for the others.
	m.up("all")
	m.expect("all", "web=remote db=running(tool) view=running(all tool)")
}
