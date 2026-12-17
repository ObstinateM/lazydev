package daemon_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

func (m *team) path(name string) string { return filepath.Join(m.dir, name) }

func (m *team) read(name string) string { return testkit.Read(m.path(name)) }

func (m *team) warns(name, text string) bool {
	m.t.Helper()
	return strings.Contains(strings.Join(m.open(name).Warnings, "\n"), text)
}

func (m *team) restore(name string, request api.RestoreRequest) api.RestoreResult {
	m.t.Helper()
	result, err := m.client.Restore(m.t.Context(), m.open(name).ID, request)
	if err != nil {
		m.t.Fatal(err)
	}
	return result
}

// writers are two workspaces that share api, which writes a file. Nobody needs
// billing, so each workspace has it in its own mode.
func writers() map[string]string {
	return map[string]string{
		"team/data": `services:
  api:
    path: app
    command: sleep 1000
    files: [{ target: .env, set: { URL: "${billing.url}" } }]
  billing: { command: sleep 1000, port: 3002, remotes: { int: https://b.int } }
`,
		"shop": "include: [team/data.yaml]\nservices: { web: { command: sleep 1000, depends_on: [api] } }\n",
		"blog": "include: [team/data.yaml]\nservices: { site: { command: sleep 1000, depends_on: [api] } }\n",
	}
}

// A shared service has one set of files. They follow who started it, as its
// variables do.
func TestFilesFollowTheWorkspaceThatStarted(t *testing.T) {
	t.Parallel()
	m := newTeam(t, "", writers())
	env := testkit.Write(t, m.path("team/app/.env"), "MINE=1\n")
	setMode(t, m.client, m.open("blog"), "int", "billing")
	m.up("shop", "web")
	const local, remote = "MINE=1\nURL=http://localhost:3002\n", "MINE=1\nURL=https://b.int\n"
	if got := testkit.Read(env) + "\n"; got != local {
		t.Fatalf(".env = %q", got)
	}
	before, err := os.Stat(env)
	if err != nil {
		t.Fatal(err)
	}

	blog := m.up("blog", "site")
	m.expect("blog", "site=running(blog) api=running(blog shop) billing=remote")
	if after, err := os.Stat(env); err != nil || !os.SameFile(before, after) || testkit.Read(env)+"\n" != local {
		t.Errorf("blog wrote the file again: %q, %v", testkit.Read(env), err)
	}
	if one := service(t, blog, "api"); !slices.Equal(one.Differs, []string{".env"}) || len(one.Outdated) != 0 {
		t.Errorf("differs = %q, outdated = %q", one.Differs, one.Outdated)
	}
	want := "api runs as the workspace shop started it, with another .env than here. To restart it as here, for all: lazydev restart api"
	if !slices.Contains(blog.Warnings, want) {
		t.Errorf("warnings = %q", blog.Warnings)
	}
	if one := service(t, m.open("shop"), "api"); len(one.Differs)+len(one.Outdated) != 0 {
		t.Errorf("shop has differs = %q, outdated = %q", one.Differs, one.Outdated)
	}

	// It stays so until blog, now alone, restarts it.
	m.down("shop")
	if one := service(t, m.open("blog"), "api"); !slices.Equal(one.Outdated, []string{".env"}) || testkit.Read(env)+"\n" != local {
		t.Errorf("outdated = %q, .env = %q", one.Outdated, testkit.Read(env))
	}
	restart(t, m.client, m.open("blog"), "api")
	if got := testkit.Read(env) + "\n"; got != remote {
		t.Errorf(".env = %q", got)
	}
	m.restore("blog", api.RestoreRequest{})
	if got := testkit.Read(env); got != "MINE=1" {
		t.Errorf("the restored .env = %q", got)
	}
}

// What an included file writes does not depend on who includes it.
func TestTemplatesOfAnIncludedFile(t *testing.T) {
	t.Parallel()
	first, second := testkit.FreePort(t), testkit.FreePort(t)
	m := newTeam(t, "", map[string]string{
		"team/data": fmt.Sprintf(`services:
  api: { path: app, command: sleep 1000, port: %d, files: [{ target: own.ts, template: model.tmpl }] }
`, first),
		"shop": fmt.Sprintf(`include: [team/data.yaml]
services:
  web: { command: sleep 1000, port: %d, files: [{ target: web.ts, template: team/app/model.tmpl }] }
`, second),
	})
	testkit.Write(t, m.path("team/app/model.tmpl"), "${api.url}\n")
	m.up("shop")
	if own, web := m.read("team/app/own.ts"), m.read("web.ts"); own != fmt.Sprintf("http://localhost:%d", first) || web != own {
		t.Errorf("own.ts = %q, web.ts = %q", own, web)
	}

	testkit.Write(t, m.path("team/app/model.tmpl"), "${web.url}\n")
	result, err := m.client.Restart(t.Context(), m.open("shop").ID)
	if err != nil {
		t.Fatal(err)
	}
	want := m.path("team/app/model.tmpl") + `:1:1: ${web.url}, but no service is named "web". The services are: api. ` +
		"A file only sees its own services and those of the files that it includes"
	if len(result.Failures) != 1 || result.Failures[0].Service != "api" || !strings.Contains(result.Failures[0].Message, want) {
		t.Errorf("failures = %+v", result.Failures)
	}
	if web := m.read("web.ts"); web != fmt.Sprintf("http://localhost:%d", second) {
		t.Errorf("web.ts = %q", web)
	}
}

func TestFileThatLeftAnIncludedFile(t *testing.T) {
	t.Parallel()
	files := writers()
	files["team/my.data"] = files["team/data"] // the name is a part of the ids
	files["shop"] = strings.ReplaceAll(files["shop"], "data.yaml", "my.data.yaml")
	m := newTeam(t, "", files)
	env := testkit.Write(t, m.path("team/app/.env"), "MINE=1\n")
	m.up("shop", "web")
	m.write("team/my.data", "services: { api: { path: app, command: sleep 1000 } }\n")
	if !m.warns("shop", "LazyDev changed "+env+", and the workspace file does not mention it any more") {
		t.Errorf("warnings = %q", m.open("shop").Warnings)
	}
	m.restore("shop", api.RestoreRequest{})
	if got := testkit.Read(env); got != "MINE=1" {
		t.Errorf("the restored .env = %q", got)
	}
	if m.warns("shop", env) {
		t.Errorf("the warning stays: %q", m.open("shop").Warnings)
	}
}

// Two workspaces that know nothing of each other may write the same file. The
// last start wins, nothing of a person is lost, and both say it.
func TestWorkspacesThatWriteTheSameFile(t *testing.T) {
	t.Parallel()
	one := func(name, value string) string {
		return "services: { " + name + ": { command: sleep 1000, files: [{ target: .env, set: { URL: " + value + ", " + name + ": 1 } }] } }\n"
	}
	m := newTeam(t, "", map[string]string{"shop": one("web", "first"), "blog": one("site", "second")})
	env := testkit.Write(t, m.path(".env"), "MINE=1\n")
	m.up("shop")
	if m.warns("shop", ".env") {
		t.Errorf("a warning without a reason: %q", m.open("shop").Warnings)
	}
	testkit.Write(t, env, m.read(".env")+"\nEDITED=1\n")

	m.up("blog")
	if got := m.read(".env"); got != "MINE=1\nURL=second\nweb=1\nEDITED=1\nsite=1" {
		t.Errorf(".env = %q", got)
	}
	lost := "web: .env has other values than the ones that it started with, because site of the workspace blog writes the same file, and started later"
	won := "site: .env had other values for web of the workspace shop, which still runs"
	if !m.warns("shop", lost) || !m.warns("blog", won) {
		t.Errorf("shop warns %q\nblog warns %q", m.open("shop").Warnings, m.open("blog").Warnings)
	}

	// The other way round, once shop restarts.
	restart(t, m.client, m.open("shop"), "web")
	if got := m.read(".env"); got != "MINE=1\nURL=first\nweb=1\nEDITED=1\nsite=1" {
		t.Errorf(".env = %q", got)
	}
	if !m.warns("shop", "web: .env had other values for site of the workspace blog") || !m.warns("blog", "site: .env has other values than") {
		t.Errorf("shop warns %q\nblog warns %q", m.open("shop").Warnings, m.open("blog").Warnings)
	}

	// A file that shop drops is still the business of blog.
	m.write("shop", "services: { web: { command: sleep 1000 } }\n")
	if m.warns("shop", "does not mention it any more") {
		t.Errorf("shop would take the file away: %q", m.open("shop").Warnings)
	}
	m.down("shop")
	if m.warns("blog", "other values") {
		t.Errorf("the warning stays: %q", m.open("blog").Warnings)
	}

	result := m.restore("blog", api.RestoreRequest{})
	if len(result.Files) != 1 || result.Files[0].Outcome != api.OutcomeEdited || !strings.Contains(m.read(".env"), "EDITED=1") {
		t.Errorf("a restore took the changes of a person: %+v", result)
	}
	result = m.restore("blog", api.RestoreRequest{Force: true})
	if got := m.read(".env"); got != "MINE=1" || !strings.Contains(testkit.Read(result.Files[0].Copy), "EDITED=1") {
		t.Errorf(".env = %q, and the copy has %q", got, testkit.Read(result.Files[0].Copy))
	}
}

// A template takes the place of what another workspace generated, and of the
// changes of a person in it. Those are in a copy.
func TestTemplateOverTheFileOfAnotherWorkspace(t *testing.T) {
	t.Parallel()
	m := newTeam(t, "", map[string]string{
		"shop": "services: { web: { command: sleep 1000, files: [{ target: .env, set: { URL: first } }] } }\n",
		"blog": "services: { site: { command: sleep 1000, files: [{ target: .env, content: \"URL=second\\n\" }] } }\n",
	})
	env := testkit.Write(t, m.path(".env"), "MINE=1\n")
	m.up("shop")
	testkit.Write(t, env, m.read(".env")+"\nEDITED=1\n")
	restart(t, m.client, m.open("shop"), "web") // this content is now one of LazyDev too

	blog := strings.Join(m.up("blog").Warnings, "\n")
	_, after, found := strings.Cut(blog, "A copy is in ")
	kept, _, _ := strings.Cut(after, ". To change")
	if !found || testkit.Read(kept) != "MINE=1\nURL=first\nEDITED=1" || m.read(".env") != "URL=second" {
		t.Errorf("warnings %q, copy %q, .env %q", blog, testkit.Read(kept), m.read(".env"))
	}
	m.restore("shop", api.RestoreRequest{})
	if got := m.read(".env"); got != "MINE=1" {
		t.Errorf("the restored .env = %q", got)
	}
}

// A person often has a personal workspace next to the one of the project, with
// the same names. Each one hears at once that the other one wrote the file.
func TestTwoWorkspacesWithTheSameNamesWriteAFile(t *testing.T) {
	t.Parallel()
	one := func(value string) string {
		return "name: shop\nservices: { web: { command: sleep 1000, files: [{ target: .env, set: { URL: " + value + " } }] } }\n"
	}
	m := newTeam(t, "", map[string]string{"first": one("a"), "second": one("b"), "third": one("b")})
	shop := m.up("first")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	events, err := m.client.Events(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	m.up("second")
	want := "because web of the workspace shop (" + m.path("second.yaml") + ") writes the same file"
	for told := false; !told; {
		event, err := events.Next()
		if err != nil {
			t.Fatalf("no event about the first workspace: %v", err)
		}
		told = event.Workspace != nil && event.Workspace.ID == shop.ID && strings.Contains(strings.Join(event.Workspace.Warnings, "\n"), want)
	}

	// The same content is no reason to warn.
	m.down("first")
	m.up("third")
	if m.warns("second", "other values") || m.warns("third", "other values") {
		t.Errorf("second warns %q\nthird warns %q", m.open("second").Warnings, m.open("third").Warnings)
	}
}
