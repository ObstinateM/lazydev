package workspace_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/edit"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

func TestLoadReadsTheFilesOfAService(t *testing.T) {
	dir := realDir(t)
	ws, err := workspace.Load(write(t, filepath.Join(dir, "lazydev.yaml"), `services:
  billing: { command: run, port: 3002 }
  web:
    path: apps/web
    command: run
    files:
      - target: ./src/../src/env.ts
        template: env.ts.tmpl
      - target: app.ini
        content: "url = ${billing.url}"
      - target: config/local.json
        set: { services.billing.url: "${billing.url}", "ports[0]": "${billing.port}", tag: !!str 5 }
      - target: .env.local
        set: { A.B: x }
      - target: settings
        format: yaml
        set: { a: true }
`))
	if err != nil {
		t.Fatal(err)
	}
	files := ws.Service("web").Files
	if len(files) != 5 {
		t.Fatalf("%d files", len(files))
	}
	for i, want := range []struct {
		target, source string
		format         edit.Format
	}{
		{"src/env.ts", "template", ""}, {"app.ini", "content", ""}, {"config/local.json", "set", edit.JSON},
		{".env.local", "set", edit.Env}, {"settings", "set", edit.YAML},
	} {
		if f := files[i]; f.Target.Value != want.target || f.Source() != want.source || f.Format != want.format {
			t.Errorf("file %d: %s, %s, %s, want %+v", i, f.Target.Value, f.Source(), f.Format, want)
		}
	}
	if want := filepath.Join(dir, "apps/web/env.ts.tmpl"); files[0].Template.Value != want {
		t.Errorf("template = %s, want %s", files[0].Template.Value, want)
	}
	set := files[2].Set
	if got := set[0].Key.String() + " " + set[1].Key.String(); got != "services.billing.url ports[0]" {
		t.Errorf("keys = %s", got)
	}
	// Quotes are needed around a reference in braces, and a port stays a number.
	if set[0].Kind != edit.Text || set[1].Kind != edit.Number || set[1].Strict || set[2].Kind != edit.Text || !set[2].Strict {
		t.Errorf("kinds: %+v", set)
	}
}

func TestLoadTakesATemplateFromAnotherFolder(t *testing.T) {
	home := realDir(t)
	t.Setenv("HOME", home)
	ws, err := workspace.Load(write(t, filepath.Join(realDir(t), "lazydev.yaml"), `services:
  a:
    command: run
    files:
      - { target: a, template: ~/models/a.tmpl }
      - { target: b, template: /models/b.tmpl }
      - { target: c, template: ../c.tmpl }
`))
	if err != nil {
		t.Fatal(err)
	}
	files := ws.Services[0].Files
	for i, want := range []string{filepath.Join(home, "models/a.tmpl"), "/models/b.tmpl", filepath.Join(filepath.Dir(filepath.Dir(ws.File)), "c.tmpl")} {
		if files[i].Template.Value != want {
			t.Errorf("template = %s, want %s", files[i].Template.Value, want)
		}
	}
}

func TestLoadRefusesMistakesAboutFiles(t *testing.T) {
	file := func(entry string) string {
		return "services:\n  billing: { command: run, port: 3002 }\n  web:\n    command: run\n    files:\n      - { " + entry + " }\n"
	}
	for _, test := range []struct {
		entry        string
		line, column int
		reason       string
	}{
		{"content: x", 6, 9, `a file of service "web" has no target, the file to write`},
		{"target: ../other/.env, set: { A: 1 }", 6, 19,
			`the target "../other/.env" must be a file inside the folder of service "web", written relative to it`},
		{"target: a/../../b, content: x", 6, 19, "must be a file inside the folder"},
		{"target: /etc/hosts, content: x", 6, 19, "must be a file inside the folder"},
		{"target: ~/.zshrc, content: x", 6, 19, "must be a file inside the folder"},
		{"target: ., content: x", 6, 19, "must be a file inside the folder"},
		{"target: config/, content: x", 6, 19, "must be a file inside the folder"},
		{"target: '', content: x", 6, 19, "the target of a file"},
		{"target: a", 6, 9, `the file a of service "web" needs one of template, content and set, and has none`},
		{"target: a, content: x, set: { A: 1 }", 6, 9, "needs one of template, content and set, and has content and set"},
		{"target: a, sets: {}", 6, 22, `"sets"`},
		{"target: a.ini, set: { A: 1 }", 6, 19,
			"the name of a.ini does not tell its format, which set needs: add format: env, json or yaml. For any other format, use a template"},
		{"target: a, format: toml, set: { A: 1 }", 6, 30, `the format of a file must be env, json or yaml, not "toml"`},
		{"target: a, format: env, content: x", 6, 30, `the format of the file a of service "web" only goes with set`},
		{"target: a.json, set: {}", 6, 32, `set of a.json of service "web" is empty`},
		{"target: a.json, set: [a]", 6, 32, `set of a.json of service "web" must be a map`},
		{"target: a.json, set: { a: { b: 1 } }", 6, 37,
			`a in set of a.json of service "web" must be a single value, not a map. Write the whole path as the key: a.name`},
		{"target: a.json, set: { a: [1] }", 6, 37, `a in set of a.json of service "web"`},
		{"target: a.json, set: { a: 1, a.b: 2 }", 6, 40, `a and a.b in set of a.json of service "web" exclude each other`},
		{"target: a.json, set: { 'a[x]': 1 }", 6, 34, `the key "a[x]" in set of a.json of service "web"`},
		{"target: a.json, set: { a..b: 1 }", 6, 34, `the key "a..b" in set of a.json of service "web"`},
		{"target: .env, set: { 'A B': 1 }", 6, 32, `"A B" is not a valid variable name in set of .env of service "web"`},
		{"target: .env, set: { A: '${biling.url}' }", 6, 36,
			`A in set of .env of service "web" uses ${biling.url}, but no service is named "biling"`},
		{"target: a, content: 'x ${HOME}'", 6, 34,
			"${HOME} is not a reference such as ${billing.url}. For this exact text, write $${HOME}"},
		{"target: lazydev.yaml, set: { a: 1 }", 6, 19, `the target lazydev.yaml of service "web" is a workspace file, and LazyDev never changes it`},
		{"target: a, template: ./x/../a", 6, 19, `the file a of service "web" is its own template`},
	} {
		t.Run(test.entry, func(t *testing.T) { refuses(t, file(test.entry), test.line, test.column, test.reason) })
	}
	refuses(t, "services:\n  web:\n    command: run\n    files: a\n", 4, 12, `files of service "web" must be a list`)
	refuses(t, "services:\n  web:\n    image: x\n    files: [{ target: a, content: x }]\n", 4, 23,
		`service "web" runs an image, so it cannot have files`)
}

// The last service that starts must not change a file under another one.
func TestLoadRefusesServicesThatDisagreeOnAFile(t *testing.T) {
	for _, test := range []struct{ first, second, reason string }{
		{"content: x", "content: x", ""},
		{"content: x", "content: y", "their contents differ"},
		{"template: /x", "template: /x", ""},
		{"template: x", "template: y", "their templates differ"},
		{"set: { A: 1 }", "content: x", "one uses set and the other one content"},
		{"set: { A: 1 }", "set: { A: 1, B: 2 }", ""},
		{"set: { A: 1 }", "set: { B: 2, A: 2 }", "they do not give the same value to A"},
	} {
		content := "services:\n  one: { path: app, command: run, files: [{ target: .env, " + test.first + " }] }\n" +
			"  two: { command: run, files: [{ target: app/.env, " + test.second + " }] }\n"
		path := write(t, filepath.Join(realDir(t), "lazydev.yaml"), content)
		_, err := workspace.Load(path)
		want := `services "one" and "two" both write ` + filepath.Join(filepath.Dir(path), "app/.env") + ", and " + test.reason
		if test.reason == "" && err != nil || test.reason != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s with %s gives %v, want %q", test.first, test.second, err, test.reason)
		}
	}
	refuses(t, "services:\n  a:\n    command: run\n    files:\n      - { target: .env, content: x }\n      - { target: ./.ENV, content: x }\n",
		6, 19, `the target .ENV appears twice in files of service "a"`)
}

func TestFilesOfAConfigReplaceTheList(t *testing.T) {
	ws, err := workspace.Load(write(t, filepath.Join(realDir(t), "lazydev.yaml"), `services:
  web:
    path: apps/web
    command: run
    files: [{ target: a, template: a.tmpl }, { target: b, content: x }]
    configs:
      same: { command: other }
      other: { files: [{ target: b, content: y }, { target: c, template: c.tmpl }] }
      none: { files: [] }
`))
	if err != nil {
		t.Fatal(err)
	}
	for config, want := range map[string]string{"default": "a b, then c", "same": "a b, then c", "other": "b c, then a", "none": ", then a b c"} {
		s := ws.Services[0].With(config)
		names := func(files []*workspace.File) string {
			var all []string
			for _, f := range files {
				all = append(all, f.Target.Value)
			}
			return strings.Join(all, " ")
		}
		if got := names(s.Files) + ", then " + names(s.OtherFiles()); got != want {
			t.Errorf("%s: %s, want %s", config, got, want)
		}
	}
	if got, want := ws.Services[0].With("other").Files[1].Template.Value, filepath.Join(filepath.Dir(ws.File), "apps/web/c.tmpl"); got != want {
		t.Errorf("template = %s, want %s", got, want)
	}
	refuses(t, "services:\n  a:\n    command: run\n    configs:\n      b: { files: [{ target: ../x, content: x }] }\n", 5, 30,
		"must be a file inside the folder")
	// The two configs can be chosen together.
	refuses(t, "services:\n  a: { command: run, files: [{ target: x, content: '1' }] }\n  b:\n    command: run\n"+
		"    configs: { c: { files: [{ target: x, content: '2' }] } }\n", 5, 39, "and their contents differ")
}

// Included files may have targets too. A mistake is told once, where the person
// can repair it.
func TestFilesOfIncludedWorkspaces(t *testing.T) {
	t.Parallel()
	const service = "services: { %s: { path: ../app, command: run, files: [{ target: %s, set: { A: %s } }] } }\n"
	of := func(name, target, value string) string { return fmt.Sprintf(service, name, target, value) }
	for _, test := range []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{
			"they agree",
			map[string]string{"shop/lazydev.yaml": "include: [../one/a.yaml]\n" + of("web", ".env", "1"), "one/a.yaml": of("api", ".env", "1")},
			nil,
		},
		{
			"with an included file",
			map[string]string{"shop/lazydev.yaml": "include: [../one/a.yaml]\n" + of("web", ".env", "1"), "one/a.yaml": of("api", ".env", "2")},
			[]string{`shop/lazydev.yaml:2:66: services "web" and "api" both write DIR/app/.env, and they do not give the same value to A`},
		},
		{
			"between two included files",
			map[string]string{
				"shop/lazydev.yaml": "include: [../one/a.yaml, ../two/b.yaml]\n",
				"one/a.yaml":        of("api", ".env", "2"), "two/b.yaml": of("job", ".env", "3"),
			},
			[]string{`shop/lazydev.yaml:1:26: services "api" and "job" both write DIR/app/.env, and they do not give the same value to A`},
		},
		{
			"inside an included file",
			map[string]string{
				"shop/lazydev.yaml": "include: [../one/a.yaml]\n" + of("web", "web.env", "1"),
				"one/a.yaml":        "include: [../two/b.yaml]\n" + of("api", ".env", "2"), "two/b.yaml": of("job", ".env", "3"),
			},
			[]string{`one/a.yaml:2:66: services "api" and "job" both write DIR/app/.env, and they do not give the same value to A`},
		},
		{
			"an included file is a target",
			map[string]string{
				"shop/lazydev.yaml": "include: [../app/a.yaml]\n" + of("web", "A.yaml", "1"), "app/a.yaml": of("api", ".env", "1"),
			},
			[]string{`shop/lazydev.yaml:2:66: the target A.yaml of service "web" is a workspace file, and LazyDev never changes it`},
		},
		{
			"the file that includes is a target",
			map[string]string{"app/shop.yaml": "include: [../one/a.yaml]\n", "one/a.yaml": of("api", "shop.yaml", "1")},
			[]string{`app/shop.yaml:1:11: the target shop.yaml of service "api" is a workspace file, and LazyDev never changes it`},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := tree(t, test.files)
			file := filepath.Join(dir, "shop/lazydev.yaml")
			if _, found := test.files["app/shop.yaml"]; found {
				file = filepath.Join(dir, "app/shop.yaml")
			}
			_, err := workspace.Load(file)
			var got []string
			var problems workspace.Problems
			if errors.As(err, &problems) {
				for _, p := range problems {
					got = append(got, strings.ReplaceAll(strings.TrimPrefix(p.Pos.String(), dir+"/")+": "+p.Message, dir, "DIR"))
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, test.want) {
				t.Errorf("got  %q\nwant %q", got, test.want)
			}
		})
	}
}
