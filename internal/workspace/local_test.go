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

const shared = `name: shop
services:
  billing:
    path: apps/billing
    command: run
    port: 3002
    mode: integration
    remotes: { integration: https://int.example.com, staging: https://staging.example.com }
    env: { LOG_LEVEL: info, CACHE: "on" }
    config: plain
    configs:
      plain: {}
      debug: { env: { LOG_LEVEL: debug, CACHE: null } }
  orders: { command: run, depends_on: [billing], env: { URL: "${billing.url}" } }
`

// withLocal loads a workspace file with the local one beside it.
func withLocal(t *testing.T, main, local string) (*workspace.Workspace, string, error) {
	t.Helper()
	dir := tree(t, map[string]string{"lazydev.yaml": main, "lazydev.local.yaml": local})
	ws, err := workspace.Load(filepath.Join(dir, "lazydev.yaml"))
	return ws, dir, err
}

func TestTheLocalFileWinsKeyByKey(t *testing.T) {
	ws, dir, err := withLocal(t, shared, `services:
  billing:
    path: ../elsewhere
    mode: staging
    config: debug
    remotes: { mine: http://localhost:9999 }
    env: { LOG_LEVEL: warn, TOKEN: not-a-real-secret }
    configs:
      debug: { command: run --debug }
      trace: { env: { TRACE: 1 } }
  orders: { depends_on: [tool] }
  tool: { command: mine }
`)
	if err != nil {
		t.Fatal(err)
	}
	billing := ws.Service("billing")
	if billing.Dir != filepath.Join(filepath.Dir(dir), "elsewhere") || billing.Command.Value != "run" || billing.Port.Value != 3002 {
		t.Errorf("billing is %+v", billing)
	}
	if modes := strings.Join(billing.Modes(), " "); billing.DefaultMode() != "staging" || !strings.Contains(modes, "integration") || !strings.Contains(modes, "mine") {
		t.Errorf("mode %s among %s", billing.DefaultMode(), modes)
	}
	if billing.DefaultConfig() != "debug" || strings.Join(billing.ConfigNames(), " ") != "default plain debug trace" {
		t.Errorf("config %s among %s", billing.DefaultConfig(), billing.ConfigNames())
	}
	env := func(config string) string {
		var all []string
		for name, value := range billing.With(config).Env {
			all = append(all, name+"="+value.Value.String())
		}
		slices.Sort(all)
		return strings.Join(all, " ")
	}
	if got := env("default"); got != "CACHE=on LOG_LEVEL=warn TOKEN=not-a-real-secret" {
		t.Errorf("env = %s", got)
	}
	if got := env("debug"); got != "LOG_LEVEL=debug TOKEN=not-a-real-secret" || billing.With("debug").Command.Value != "run --debug" {
		t.Errorf("env of debug = %s", got)
	}
	if needs := ws.Service("orders").DependsOn; len(needs) != 1 || needs[0].Value != "tool" {
		t.Errorf("a list is replaced, got %+v", needs)
	}

	// A service of the shared file keeps its place and its id. What the local
	// file adds says so.
	main, local := filepath.Join(dir, "lazydev.yaml"), filepath.Join(dir, "lazydev.local.yaml")
	if got := names(ws); got != "billing orders tool" || ws.Name != "shop" {
		t.Errorf("%s has %s", ws.Name, got)
	}
	alone := loadFile(t, write(t, filepath.Join(realDir(t), "lazydev.yaml"), shared))
	if strings.TrimPrefix(alone.Service("billing").ID, alone.ID) != strings.TrimPrefix(billing.ID, ws.ID) {
		t.Errorf("the id changed to %s", billing.ID)
	}
	for what, pair := range map[string][2]string{
		"place of billing": {billing.Pos.File, main}, "place of tool": {ws.Service("tool").Pos.File, local},
		"file of tool": {ws.Service("tool").File, main}, "place of the mode": {billing.Mode.Pos.String(), local + ":4:11"},
		"place of the token": {billing.Env["TOKEN"].Pos.String(), local + ":7:36"}, "local files": {strings.Join(ws.Locals, " "), local},
	} {
		if pair[0] != pair[1] {
			t.Errorf("%s = %s, want %s", what, pair[0], pair[1])
		}
	}
}

func TestNullRemoves(t *testing.T) {
	ws, _, err := withLocal(t, shared, `services:
  billing:
    mode: null
    remotes: { integration: null }
    env: { CACHE: ~ }
    configs: { plain: null, debug: { env: { CACHE: 'off' } } }
    config: null
  orders: null
`)
	if err != nil {
		t.Fatal(err)
	}
	billing := ws.Service("billing")
	if _, found := billing.Env["CACHE"]; found || names(ws) != "billing" || billing.DefaultMode() != "local" || strings.Join(billing.Modes(), " ") != "local staging off" {
		t.Errorf("got %s with %v, %+v", names(ws), billing.Modes(), billing.Env)
	}
	if debug := billing.With("debug").Env["CACHE"].Value.String(); debug != "off" {
		t.Errorf("CACHE of debug = %s", debug)
	}

	// In the env of a config, null keeps its own meaning.
	ws, _, err = withLocal(t, shared, "services: { billing: { configs: { debug: { env: { LOG_LEVEL: null } } } } }\n")
	if err != nil {
		t.Fatal(err)
	}
	if env := ws.Service("billing").With("debug").Env; len(env) != 0 {
		t.Errorf("debug still has %v", env)
	}
}

func TestALocalFileWithNothing(t *testing.T) {
	for name, content := range map[string]string{"empty": "", "comments": "# services:\n#   a: {}\n", "a document": "---\n", "null": "null\n"} {
		t.Run(name, func(t *testing.T) {
			ws, _, err := withLocal(t, shared, content)
			if err != nil || names(ws) != "billing orders" || len(ws.Locals) != 1 {
				t.Errorf("%v, %v", ws, err)
			}
		})
	}
}

func TestAnchorsOfTheTwoFilesStayApart(t *testing.T) {
	ws, _, err := withLocal(t, `services:
  a: &base { command: run, env: { A: 1 } }
  b: { <<: *base, env: &env { B: 1 } }
  c: { command: run, env: *env }
`, `services:
  a: { env: &base { MINE: 1 } }
  b: { env: { <<: *base } }
`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, service := range ws.Services {
		var all []string
		for name := range service.Env {
			all = append(all, name)
		}
		slices.Sort(all)
		got = append(got, service.Name+":"+strings.Join(all, ","))
	}
	if strings.Join(got, " ") != "a:A,MINE b:B,MINE c:B" {
		t.Errorf("got %s", got)
	}
}

// Each error says which of the two files a person has to open, and where.
func TestErrorsNameTheFileTheyComeFrom(t *testing.T) {
	const main, local = "lazydev.yaml", "lazydev.local.yaml"
	for name, test := range map[string]struct{ local, want string }{
		"syntax":                    {"services:\n  orders: {\n", local + ":3:1: "},
		"not a map":                 {"- orders\n", local + ":1:1: the local file must be a map, not a list"},
		"unknown key":               {"services:\n  orders: { comand: x }\n", local + `:2:13: unknown key "comand" in service "orders"`},
		"key twice":                 {"services:\n  orders: { env: { A: 1, A: 2 } }\n", local + `:2:26: "A" appears twice in services.orders.env`},
		"wrong type":                {"services:\n  orders: { env: [A] }\n", local + `:2:18: env of service "orders" must be a map, not a list`},
		"unknown reference":         {"services:\n  orders:\n    env:\n      A: \"x ${nobody.url}\"\n", local + `:4:13: variable A of service "orders" uses ${nobody.url}`},
		"after the merge":           {"services:\n  billing: { mode: nowhere }\n", local + `:2:20: `},
		"empty value":               {"services:\n  orders:\n", local + ":2:10: services.orders has no value. Write what it changes, or null to remove it"},
		"nothing to remove":         {"services: { orders: { path: null } }\n", local + ":1:29: services.orders.path is null, which removes it, and lazydev.yaml has no such key"},
		"a service by mistake":      {"services: { ordres: { path: x } }\n", local + `:1:13: service "ordres" has no command and no image. lazydev.yaml has no service of this name, so the local file adds one`},
		"the shared one, after all": {"services: { billing: { remotes: { integration: null } } }\n", main + `:7:11: `},
		"a name that went away":     {"services: { billing: null }\n", main + `:14:40: `},
	} {
		t.Run(name, func(t *testing.T) {
			_, dir, err := withLocal(t, shared, test.local)
			var problems workspace.Problems
			if !errors.As(err, &problems) {
				t.Fatalf("got %v", err)
			}
			if text := strings.ReplaceAll(problems[0].String(), dir+"/", ""); !strings.HasPrefix(text, test.want) {
				t.Errorf("got  %s\nwant %s", text, test.want)
			}
			// The shared file is right by itself, so its errors name the other one.
			for _, problem := range problems {
				blamed := strings.HasSuffix(problem.Message, ". Only "+local+" makes this wrong")
				if here := filepath.Base(problem.Pos.File) == main; here != blamed {
					t.Errorf("%s", problem)
				}
			}
		})
	}
}

func TestMistakesOfTheSharedFileStayItsOwn(t *testing.T) {
	_, dir, err := withLocal(t, "services:\n  a: { command: run, mode: nowhere }\n", "services:\n  a: { port: many }\n")
	var problems workspace.Problems
	if !errors.As(err, &problems) || len(problems) != 2 {
		t.Fatalf("got %v", err)
	}
	if problems[0].Pos.File != filepath.Join(dir, "lazydev.yaml") || strings.Contains(problems[0].Message, "local.yaml") ||
		problems[1].Pos.File != filepath.Join(dir, "lazydev.local.yaml") {
		t.Errorf("got %v", problems)
	}
}

func TestEachFileHasItsOwnLocalFile(t *testing.T) {
	files := team()
	files["shop/lazydev.local.yml"] = "services: { orders: { path: mine } }\n"
	files["databases.local.yaml"] = "services: { orders-db: { port: 6000 } }\n"
	dir := tree(t, files)
	shop := loadFile(t, filepath.Join(dir, "shop/lazydev.yaml"))
	if shop.Service("orders").Dir != filepath.Join(dir, "shop/mine") || shop.Service("orders-db").Port.Value != 6000 {
		t.Errorf("orders in %s, port %d", shop.Service("orders").Dir, shop.Service("orders-db").Port.Value)
	}
	if want := []string{filepath.Join(dir, "shop/lazydev.local.yml"), filepath.Join(dir, "databases.local.yaml")}; !slices.Equal(shop.Locals, want) {
		t.Errorf("local files = %v, want %v", shop.Locals, want)
	}

	// The local file of the one that includes sees the others, but changes only
	// its own services.
	write(t, filepath.Join(dir, "shop/lazydev.local.yml"), "services: { billing: { command: mine } }\n")
	if _, err := workspace.Load(filepath.Join(dir, "shop/lazydev.yaml")); err == nil || !strings.Contains(err.Error(), "shop/lazydev.local.yml:1:13: two different services are named") {
		t.Errorf("got %v", err)
	}

	// An error in the local file of an included one has the route to it.
	write(t, filepath.Join(dir, "shop/lazydev.local.yml"), "")
	write(t, filepath.Join(dir, "databases.local.yaml"), "services: { orders-db: { port: x } }\n")
	_, err := workspace.Load(filepath.Join(dir, "shop/lazydev.yaml"))
	if err == nil || !strings.Contains(err.Error(), "databases.local.yaml:1:32: ") || !strings.Contains(err.Error(), "included by "+dir) {
		t.Errorf("got %v", err)
	}
}

func TestTwoLocalFilesAreRefused(t *testing.T) {
	dir := tree(t, map[string]string{"lazydev.yaml": shared, "lazydev.local.yaml": "", "lazydev.local.yml": ""})
	_, err := workspace.Load(filepath.Join(dir, "lazydev.yaml"))
	if err == nil || !strings.Contains(err.Error(), "lazydev.local.yml:1:1: lazydev.local.yaml already completes this workspace file. Keep one of the two") {
		t.Errorf("got %v", err)
	}
}

// Nothing takes a local file for a workspace: half of one would start.
func TestALocalFileIsNoWorkspace(t *testing.T) {
	dir := tree(t, map[string]string{"lazydev.local.yaml": shared, "shop.yaml": shared, "shop.local.yaml": shared, "all.yaml": "include: [shop.local.yaml]\n"})
	if path, err := workspace.Find(workspace.Query{Dir: dir}); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("found %s, %v", path, err)
	}
	if files := workspace.Files(dir); len(files) != 2 {
		t.Errorf("the workspaces are %v", files)
	}
	const want = "shop.local.yaml is not a workspace by itself, it completes shop.yaml"
	if _, err := workspace.Load(filepath.Join(dir, "shop.local.yaml")); !errors.Is(err, workspace.ErrNotFound) || !strings.Contains(err.Error(), want) {
		t.Errorf("got %v", err)
	}
	if _, err := workspace.Load(filepath.Join(dir, "all.yaml")); err == nil || !strings.Contains(err.Error(), "all.yaml:1:11: cannot include "+filepath.Join(dir, "shop.local.yaml")+": it is not a workspace by itself, it completes shop.yaml") {
		t.Errorf("got %v", err)
	}
	_, _, err := withLocal(t, shared, "services: { orders: { files: [{ target: lazydev.local.yaml, content: x }] } }\n")
	if err == nil || !strings.Contains(err.Error(), "is a workspace file, and LazyDev never changes it") {
		t.Errorf("got %v", err)
	}
}

func TestSourcesIncludeTheLocalFile(t *testing.T) {
	dir := tree(t, team())
	read := func() workspace.Sources {
		t.Helper()
		_, sources, _ := workspace.Read(filepath.Join(dir, "shop/lazydev.yaml"))
		if sources.Changed() {
			t.Fatal("changed at once")
		}
		return sources
	}
	for _, local := range []string{"shop/lazydev.local.yaml", "databases.local.yml"} {
		path := filepath.Join(dir, local)
		for _, change := range []struct {
			name string
			make func() error
		}{
			{"appears", func() error { return os.WriteFile(path, []byte("name: a\n"), 0o600) }},
			{"changes", func() error { return os.WriteFile(path, []byte("name: other\n"), 0o600) }},
			{"breaks", func() error { return os.WriteFile(path, []byte("{"), 0o600) }},
			{"disappears", func() error { return os.Remove(path) }},
		} {
			sources := read()
			if err := change.make(); err != nil {
				t.Fatal(err)
			}
			if !sources.Changed() {
				t.Errorf("%s %s, and nothing sees it", local, change.name)
			}
		}
	}
}

func TestIdentifyTakesTheNameOfTheLocalFile(t *testing.T) {
	dir := tree(t, map[string]string{"lazydev.yaml": "name: shop\nservices: 3\n", "lazydev.local.yaml": "name: mine\n"})
	if ws, err := workspace.Identify(filepath.Join(dir, "lazydev.yaml"), ""); err != nil || ws.Name != "mine" {
		t.Errorf("%+v, %v", ws, err)
	}
}

func TestSecretsOfTheTwoFilesAddUp(t *testing.T) {
	ws, _, err := withLocal(t, `secrets: [TOKEN]
services:
  a:
    command: run
    env: { TOKEN: x, MINE: y }
    files: [{ target: a.json, set: { db.password: z } }]
`, "secrets: [MINE, db.password, TOKEN]\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"TOKEN", "MINE", "db.password"} {
		if !ws.Secret(name) {
			t.Errorf("%s is not a secret", name)
		}
	}
	if ws.Secret("OTHER") {
		t.Error("everything is a secret")
	}

	// Those of an included file stay secrets in the one that includes it.
	files := team()
	files["databases.yaml"] += "  extra: { command: run, env: { PASSWORD: x } }\nsecrets: [PASSWORD]\n"
	if shop := loadFile(t, filepath.Join(tree(t, files), "shop/lazydev.yaml")); !shop.Secret("PASSWORD") {
		t.Error("the secret of databases.yaml is lost")
	}
}

func TestMistakesAboutSecrets(t *testing.T) {
	const service = "services: { a: { command: run, env: { TOKEN: x } } }\n"
	// A typo would show the value that it is meant to hide.
	refuses(t, service+"secrets: [TOKNE]\n", 2, 11, `secrets has "TOKNE", but no service has a variable with this name, nor a key of set`)
	refuses(t, service+"secrets: TOKEN\n", 2, 10, "secrets must be a list of names, such as [DB_PASSWORD]")
	refuses(t, service+"secrets: [3]\n", 2, 11, "must be text")
}

// The message of an error is shown and logged, so it must not repeat a value.
func TestErrorsDoNotRepeatAValue(t *testing.T) {
	const secret = "not-a-real-secret"
	for name, content := range map[string]string{
		"env as a text":       "services: { a: { command: run, env: TOKEN=" + secret + " } }\n",
		"name with the value": "services: { a: { command: run, env: { 'TOKEN=" + secret + "': } } }\n",
		"alias by mistake":    "services: { a: { command: run, env: { TOKEN: *" + secret + " } } }\n",
		"address":             "services: { a: { command: run, port: 1, remotes: { int: 'http://me:" + secret + "@host:99999' } } }\n",
		"set as a text":       "services: { a: { command: run, files: [{ target: .env, set: " + secret + " }] } }\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := withLocal(t, "services: { b: { command: run } }\n", content)
			if err == nil || strings.Contains(err.Error(), secret) {
				t.Errorf("got %v", err)
			}
			if !strings.Contains(fmt.Sprint(err), "lazydev.local.yaml:1:") {
				t.Errorf("no position in %v", err)
			}
		})
	}
}

func TestReferencesToTheEnvironment(t *testing.T) {
	ws := load(t, `services:
  a:
    command: run
    env: { A: "${env.HOME_OF_A}", B: "x${env.B:-a default: $1}y", C: "${env.C:-}" }
`)
	env := ws.Service("a").Env
	for name, want := range map[string]string{"A": "${env.HOME_OF_A}", "B": "${env.B:-a default: $1}", "C": "${env.C:-}"} {
		if r := env[name].Value.References(); len(r) != 1 || !r[0].IsEnvironment() || r[0].String() != want {
			t.Errorf("%s has %+v, want %s", name, r, want)
		}
	}
	const start = "services: { b: { command: run, port: 1 }, a: { command: run, env: { A: \""
	for text, reason := range map[string]string{
		"${env.A-B}":           "is not the name of a variable",
		"${env.1A}":            "is not the name of a variable",
		"${env.A:-${env.B}}":   "a default value cannot have a reference",
		"${b.url:-x}":          "only a variable of the environment can have a default value, as in ${env.NAME:-value}",
		"${env.A:-not closed ": "has no closing",
	} {
		content := start + text + "\" } } }\n"
		refuses(t, content, 1, strings.Index(content, "${")+1, reason)
	}
	// Where a service is cannot depend on the terminal that looks at it.
	const hint = `cannot read the environment, only env and files can. A person who needs another value writes it in lazydev.local.yaml`
	for key, rest := range map[string]string{"port": ", command: run", "path": ", command: run", "command": "", "image": ", port: 1, container_port: 1"} {
		refuses(t, "services:\n  b: { "+key+": \"${env.A:-1}\""+rest+" }\n", 2, 8+len(key)+2, key+` of service "b" `+hint)
	}
	refuses(t, "services: { a: { command: run, remotes: { int: \"https://${env.A}\" } } }\n", 1, 48, hint)
	refuses(t, "services: { env: { command: run } }\n", 1, 13, `no service can be named "env", because ${env.NAME} reads the environment`)
}
