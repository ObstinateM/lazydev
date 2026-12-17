package workspace_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/workspace"
)

// tree writes files in a new folder, by relative path.
func tree(t *testing.T, files map[string]string) (dir string) {
	t.Helper()
	dir = realDir(t)
	for name, content := range files {
		write(t, filepath.Join(dir, name), content)
	}
	return dir
}

func loadFile(t *testing.T, path string) *workspace.Workspace {
	t.Helper()
	ws, err := workspace.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

func names(ws *workspace.Workspace) string {
	var all []string
	for _, service := range ws.Services {
		all = append(all, service.Name)
	}
	return strings.Join(all, " ")
}

// team is a small example in three files. Two routes lead to the databases.
func team() map[string]string {
	return map[string]string{
		"shop/lazydev.yaml": `name: shop
include:
  - ../billing/lazydev.yaml
  - ../databases.yaml
services:
  orders:
    path: apps/orders
    command: run
    depends_on: [billing, orders-db]
    env: { BILLING_URL: "${billing.url}/v1", DB_PORT: "${orders-db.port}" }
`,
		"billing/lazydev.yaml": `name: billing
shell: mise exec --
include: [../databases.yaml]
services:
  billing: { path: api, command: run, port: 3002, depends_on: [billing-db] }
`,
		"databases.yaml": `services:
  orders-db: { command: run, port: 5433 }
  billing-db: { command: run, port: 5434 }
`,
	}
}

func TestIncludeJoinsTheServicesOfOtherFiles(t *testing.T) {
	dir := tree(t, team())
	shop := loadFile(t, filepath.Join(dir, "shop/lazydev.yaml"))

	// The services of the file itself come first. A file that two routes lead to
	// counts once.
	if got := names(shop); got != "orders billing orders-db billing-db" {
		t.Errorf("services are %s", got)
	}
	billing := shop.Service("billing")
	for what, pair := range map[string][2]string{
		"folder of orders":     {shop.Service("orders").Dir, filepath.Join(dir, "shop/apps/orders")},
		"folder of billing":    {billing.Dir, filepath.Join(dir, "billing/api")},
		"folder of orders-db":  {shop.Service("orders-db").Dir, dir},
		"shell of billing":     {billing.Shell.Value, "mise exec --"},
		"shell of orders":      {shop.Service("orders").Shell.Value, ""},
		"shell of orders-db":   {shop.Service("orders-db").Shell.Value, ""},
		"origin of orders":     {shop.Service("orders").Origin, "shop"},
		"origin of billing":    {billing.Origin, "billing"},
		"origin of billing-db": {shop.Service("billing-db").Origin, "databases"},
		"file of billing":      {billing.Pos.File, filepath.Join(dir, "billing/lazydev.yaml")},
	} {
		if pair[0] != pair[1] {
			t.Errorf("%s = %q, want %q", what, pair[0], pair[1])
		}
	}

	// A service is the same one in every workspace that has it.
	for file, name := range map[string]string{"billing/lazydev.yaml": "billing", "databases.yaml": "orders-db"} {
		alone := loadFile(t, filepath.Join(dir, file))
		if alone.Service(name).ID != shop.Service(name).ID {
			t.Errorf("%s has two ids: %s and %s", name, alone.Service(name).ID, shop.Service(name).ID)
		}
		if i := slices.IndexFunc(shop.Includes, func(i workspace.Include) bool { return i.ID == alone.ID }); i < 0 ||
			shop.Includes[i].File != alone.File || shop.Includes[i].Name != alone.Name {
			t.Errorf("%s is not among the includes: %+v", file, shop.Includes)
		}
	}
	if len(shop.Includes) != 2 {
		t.Errorf("includes = %+v, want two", shop.Includes)
	}
}

func TestAFileMayOnlyInclude(t *testing.T) {
	files := team()
	files["all.yaml"] = "include: [shop/lazydev.yaml]\n"
	all := loadFile(t, filepath.Join(tree(t, files), "all.yaml"))
	if got := names(all); got != "orders billing orders-db billing-db" || all.Name != "all" {
		t.Errorf("%s has %s", all.Name, got)
	}
}

// One file is included once, whatever the way to write its path.
func TestRoutesToTheSameInclude(t *testing.T) {
	home := realDir(t)
	t.Setenv("HOME", home)
	file := write(t, filepath.Join(home, "Team/Databases.yaml"), "services: { db: { command: run } }\n")
	if err := os.Symlink(file, filepath.Join(home, "link.yaml")); err != nil {
		t.Fatal(err)
	}
	routes := []string{"~/Team/Databases.yaml", file, "../link.yaml", "../Team/../Team/Databases.yaml"}
	if _, err := os.Stat(filepath.Join(home, "team")); err == nil {
		routes = append(routes, "../team/databases.yaml")
	}
	content := "include:\n"
	for _, route := range routes {
		content += "  - " + route + "\n"
	}
	ws := loadFile(t, write(t, filepath.Join(home, "shop/lazydev.yaml"), content))
	if names(ws) != "db" || len(ws.Includes) != 1 || ws.Includes[0].File != file {
		t.Errorf("services are %s, includes are %+v", names(ws), ws.Includes)
	}
}

func TestIncludeRefusesMistakes(t *testing.T) {
	const good = "services: { a: { command: run } }\n"
	for _, test := range []struct {
		name  string
		files map[string]string
		// want has every line of the error. DIR stands for the folder.
		want []string
	}{
		{"a cycle", map[string]string{
			"lazydev.yaml": "include: [b.yaml]\n" + good,
			"b.yaml":       "include: [c/c.yaml]\nservices: { b: { command: run } }\n",
			"c/c.yaml":     "services: { c: { command: run } }\ninclude:\n  - ../lazydev.yaml\n",
		}, []string{
			"DIR/c/c.yaml:3:5: include makes a cycle: DIR/lazydev.yaml includes DIR/b.yaml, which includes DIR/c/c.yaml, which includes DIR/lazydev.yaml",
			"  included by DIR/b.yaml:1:11",
			"  included by DIR/lazydev.yaml:1:11",
		}},
		{"a cycle further away", map[string]string{
			"lazydev.yaml": "include: [b.yaml]\n" + good,
			"b.yaml":       "include: [c.yaml]\nservices: { b: { command: run } }\n",
			"c.yaml":       "include: [b.yaml]\nservices: { c: { command: run } }\n",
		}, []string{
			"DIR/c.yaml:1:11: include makes a cycle: DIR/b.yaml includes DIR/c.yaml, which includes DIR/b.yaml",
			"  included by DIR/b.yaml:1:11",
			"  included by DIR/lazydev.yaml:1:11",
		}},
		{"itself", map[string]string{"lazydev.yaml": "include: [./lazydev.yaml]\n" + good}, []string{
			"DIR/lazydev.yaml:1:11: a file cannot include itself",
		}},
		{"the name of one of its own services", map[string]string{
			"lazydev.yaml": "include: [b.yaml]\nservices:\n  db: { command: run }\n",
			"b.yaml":       "services:\n  other: { command: run }\n  db: { command: run }\n",
		}, []string{
			`DIR/lazydev.yaml:3:3: two different services are named "db": this one and the one at DIR/b.yaml:3:3. Rename one of them`,
		}},
		{"the same name in two includes", map[string]string{
			"lazydev.yaml": "include:\n  - b.yaml\n  - c.yaml\n",
			"b.yaml":       "services:\n  db: { command: run }\n",
			"c.yaml":       "services:\n  other: { command: run }\n  db: { command: run }\n",
		}, []string{
			`DIR/lazydev.yaml:3:5: two different services are named "db": the one at DIR/b.yaml:2:3 and the one at DIR/c.yaml:3:3. Rename one of them`,
		}},
		{"mistakes in an include", map[string]string{
			"lazydev.yaml": "include: [b.yaml]\nservices:\n  web: { command: run, depends_on: [c, b, nope], env: { URL: \"${b.url}\" } }\n",
			"b.yaml":       "include: [c.yaml]\nservices:\n  b: { command: run, port: high }\n  d: { comand: run }\n",
			"c.yaml":       "services:\n\tc: { command: run }\n",
		}, []string{
			`DIR/b.yaml:3:28: port of service "b" must be a whole number, not "high"`,
			`DIR/b.yaml:4:3: service "d" has no command and no image`,
			`DIR/b.yaml:4:8: unknown key "comand" in service "d", the known keys are: *`,
			"  included by DIR/lazydev.yaml:1:11",
			"DIR/c.yaml:2:1: a tab cannot indent YAML, use spaces",
			"  included by DIR/b.yaml:1:11",
			"  included by DIR/lazydev.yaml:1:11",
		}},
		{"a file that is gone", map[string]string{
			"lazydev.yaml": "include: [../b.yaml]\nservices: { web: { command: run, depends_on: [b] } }\n",
		}, []string{"DIR/lazydev.yaml:1:11: cannot include PARENT/b.yaml: there is no such file"}},
		{"a folder", map[string]string{
			"lazydev.yaml": "include: [b]\n" + good, "b/lazydev.yaml": "services: { b: { command: run } }\n",
		}, []string{"DIR/lazydev.yaml:1:11: cannot include DIR/b: it is a folder, write the path of the file in it"}},
		{"an address", map[string]string{"lazydev.yaml": "include: [\"https://example.com/b.yaml\"]\n" + good}, []string{
			`DIR/lazydev.yaml:1:11: include only takes files of this machine, not "https://example.com/b.yaml"`,
		}},
		{"no list", map[string]string{"lazydev.yaml": "include: b.yaml\n" + good}, []string{
			`DIR/lazydev.yaml:1:10: include must be a list of files, such as [b.yaml], not "b.yaml"`,
		}},
		{"a map in the list", map[string]string{"lazydev.yaml": "include: [{ file: b.yaml }]\n" + good}, []string{
			"DIR/lazydev.yaml:1:11: a path in include must be text, not a map",
		}},
		// A service means the same in every workspace, so it cannot use what only
		// one of them has.
		{"a service of the file that includes", map[string]string{
			"lazydev.yaml": "include: [b.yaml]\n" + good,
			"b.yaml":       "services:\n  b: { command: run, depends_on: [a], env: { A: \"${a.url}\" } }\n",
		}, []string{
			`DIR/b.yaml:2:35: service "b" depends on "a", which does not exist. The services are: b. A file only sees its own services and those of the files that it includes`,
			`DIR/b.yaml:2:50: variable A of service "b" uses ${a.url}, but no service is named "a". The services are: b. A file only sees its own services and those of the files that it includes`,
			"  included by DIR/lazydev.yaml:1:11",
		}},
		{"a preset with a service of a file that has mistakes", map[string]string{
			"lazydev.yaml": "include: [b.yaml]\nservices: { a: { command: run } }\npresets: { one: { b: int, gone: local, a: int } }\n",
			"b.yaml":       "services:\n  b: { command: run, remotes: high }\n",
		}, []string{
			`DIR/lazydev.yaml:3:43: mode of "a" in preset "one" must be one of: local, off, not "int"`,
			`DIR/b.yaml:2:31: remotes of service "b" *`,
			"  included by DIR/lazydev.yaml:1:11",
		}},
		{"a preset of an include with a service of the file that includes", map[string]string{
			"lazydev.yaml": "include: [b.yaml]\n" + good,
			"b.yaml":       "services: { b: { command: run } }\npresets: { one: { a: local } }\n",
		}, []string{
			`DIR/b.yaml:2:19: preset "one" has "a", which does not exist. The services are: b. A file only sees its own services and those of the files that it includes`,
			"  included by DIR/lazydev.yaml:1:11",
		}},
		{"a cycle of services in an include", map[string]string{
			"lazydev.yaml": "include: [b.yaml]\nservices: { a: { command: run, depends_on: [b] } }\n",
			"b.yaml":       "services:\n  b: { command: run, depends_on: [c] }\n  c: { command: run, depends_on: [b] }\n",
		}, []string{
			"DIR/b.yaml:3:35: depends_on makes a cycle: b needs c, c needs b",
			"  included by DIR/lazydev.yaml:1:11",
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := tree(t, test.files)
			_, err := workspace.Load(filepath.Join(dir, "lazydev.yaml"))
			var problems workspace.Problems
			if !errors.As(err, &problems) {
				t.Fatalf("got %v, want problems", err)
			}
			got := strings.Split(strings.NewReplacer(dir, "DIR", filepath.Dir(dir), "PARENT").Replace(err.Error()), "\n")
			same := slices.EqualFunc(got, test.want, func(got, want string) bool {
				before, any := strings.CutSuffix(want, "*")
				return got == want || any && strings.HasPrefix(got, before)
			})
			if !same {
				t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(test.want, "\n"))
			}
		})
	}
}

// A workspace is read again when one of its files changes, also one that does
// not exist yet.
func TestSourcesTellWhatChanged(t *testing.T) {
	files := team()
	dir := tree(t, files)
	if err := os.Symlink(filepath.Join(dir, "databases.yaml"), filepath.Join(dir, "link.yaml")); err != nil {
		t.Fatal(err)
	}
	shop := write(t, filepath.Join(dir, "shop/lazydev.yaml"), "include: [../billing/lazydev.yaml, ../link.yaml]\n")
	sources := func() workspace.Sources {
		t.Helper()
		_, sources, _ := workspace.Read(shop)
		if sources.Changed() {
			t.Fatal("nothing changed since the reading")
		}
		return sources
	}
	before := sources()
	for _, change := range []struct {
		what string
		do   func() error
	}{
		{"an edit", func() error {
			return os.WriteFile(filepath.Join(dir, "databases.yaml"), []byte(files["databases.yaml"]+"  more: { command: run }\n"), 0o644)
		}},
		{"a mistake", func() error { return os.WriteFile(filepath.Join(dir, "databases.yaml"), []byte("nothing"), 0o644) }},
		{"an edit of the broken file", func() error {
			return os.WriteFile(filepath.Join(dir, "databases.yaml"), []byte(files["databases.yaml"]), 0o644)
		}},
		{"a file that goes away", func() error { return os.Remove(filepath.Join(dir, "billing/lazydev.yaml")) }},
		{"a file that comes back", func() error {
			return os.WriteFile(filepath.Join(dir, "billing/lazydev.yaml"), []byte(files["billing/lazydev.yaml"]), 0o644)
		}},
		{"a link to another file", func() error {
			return errors.Join(os.Remove(filepath.Join(dir, "link.yaml")), os.Symlink(filepath.Join(dir, "billing/lazydev.yaml"), filepath.Join(dir, "link.yaml")))
		}},
	} {
		if err := change.do(); err != nil {
			t.Fatal(err)
		}
		if !before.Changed() {
			t.Errorf("%s is not seen", change.what)
		}
		before = sources()
	}
}

// A long chain is read in full, each file once.
func TestIncludesOfIncludes(t *testing.T) {
	files := map[string]string{"lazydev.yaml": "include: [1.yaml, 2.yaml, 5.yaml]\n"}
	for i := 1; i <= 5; i++ {
		files[fmt.Sprintf("%d.yaml", i)] = fmt.Sprintf("include: [%d.yaml]\nservices: { s%d: { command: run, depends_on: [s5] } }\n", i+1, i)
	}
	files["5.yaml"] = "services: { s5: { command: run } }\n"
	ws := loadFile(t, filepath.Join(tree(t, files), "lazydev.yaml"))
	if names(ws) != "s1 s2 s3 s4 s5" || len(ws.Includes) != 5 {
		t.Errorf("services are %s, with %d includes", names(ws), len(ws.Includes))
	}
}
