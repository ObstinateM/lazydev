package tui_test

import (
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

func TestConfigTabShowsTheFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is missing")
	}
	services, local := billing(t)
	shop := newShop(t, services+`  web:
    command: sleep 1000
    files:
      - target: src/environment.ts
        template: environment.tmpl
      - target: config/local.json
        set: { services.billing.url: "${billing.url}", debug: true }
`)
	testkit.Write(t, filepath.Join(shop.dir, "environment.tmpl"), "export const url = '${billing.url}';\n")
	target := testkit.Write(t, filepath.Join(shop.dir, "src/environment.ts"), "export const url = '';\n")
	for _, args := range [][]string{{"init", "-q"}, {"add", "src"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = shop.dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}

	screen := shop.open(120, 45)
	screen.Press("j", "j", "0", "]", "esc")
	screen.ExpectLine("src/environment.ts")
	screen.ExpectLine("from the template")
	screen.ExpectLine("environment.tmpl")
	screen.ExpectLine("nothing from LazyDev is in it now, git tracks it")
	screen.ExpectLine("${billing.url}", local)
	screen.ExpectLine("config/local.json")
	screen.ExpectLine("only the keys below change")
	screen.ExpectLine("nothing from LazyDev is in it now, git does not ignore it")
	screen.ExpectLine("services.billing.url", local)
	screen.ExpectLine("debug", "true")
	screen.ExpectNo("No variables", "until a restart")

	shop.up("web")
	screen.ExpectLine("written by LazyDev, git tracks it")
	shop.setMode("integration", "billing")
	screen.ExpectLine("a restart writes it again")
	screen.ExpectLine("services.billing.url", "https://billing.int.example.com")
	screen.ExpectLine("runs with " + local + " until a restart")
	screen.Press("r")
	screen.ExpectNo("until a restart", "a restart writes it again")
	testkit.WaitFor(t, "the file with the other address", func() bool {
		return testkit.Read(target) == "export const url = 'https://billing.int.example.com';"
	})
	screen.ExpectLine("● web")

	// The warning is with the workspace.
	screen.Press("1", "]")
	screen.ExpectLine("Warning", "web: git tracks src/environment.ts and does not ignore")
	checkFrames(t, screen)

	// A template can change without a word from the daemon, while the tab is
	// closed and while it is open.
	testkit.Write(t, filepath.Join(shop.dir, "environment.tmpl"), "${nobody.url}\n")
	screen.Press("2")
	screen.Expect("environment.tmpl", "${nobody.url}", `named "nobody"`)
	testkit.Write(t, filepath.Join(shop.dir, "environment.tmpl"), "${nothing.url}\n")
	screen.Expect("environment.tmpl", "${nothing.url}", `named "nothing"`)
	screen.ExpectNo("a restart writes it again")
	screen.Resize(60, 20)
	checkFrames(t, screen)
}

// The files of a shared service are those of the workspace that started it.
func TestConfigTabShowsTheFilesOfASharedService(t *testing.T) {
	s, shop, blog := newTeam(t, `  db:
    command: sleep 1000
    files: [{ target: .env, set: { URL: "${mail.url}" } }]
  mail: { command: sleep 1000, port: 4001, remotes: { int: https://mail.int } }
`)
	if _, err := s.client.SetMode(t.Context(), s.open(blog).ID, api.ModeRequest{Services: []string{"mail"}, Mode: "int", SwitchOptions: noRestart}); err != nil {
		t.Fatal(err)
	}
	s.up(shop, "web")
	s.up(blog, "site")
	screen := s.start("blog", 130, 35)
	screen.ExpectLine("● db")
	screen.Press("0", "]", "esc", "j", "j")
	screen.ExpectLine(".env")
	screen.ExpectLine("written for shop, which started the service")
	screen.ExpectLine("URL", "https://mail.int")
	screen.ExpectLine("runs with http://localhost:4001, as shop started it")
	s.down(shop)
	screen.ExpectLine("a restart writes it again")
	screen.ExpectLine("runs with http://localhost:4001 until a restart")
	checkFrames(t, screen)
}
