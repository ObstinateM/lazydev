package e2e

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// demoRequired turns the reasons to skip the test of the demo into failures,
// so that CI cannot pass without it.
const demoRequired = "LAZYDEV_TEST_DEMO"

// demo is a copy of examples/shop with its own ports.
type demo struct {
	*terminal
	chrome string
	// ports has the port of each service in this copy.
	ports map[string]int
	// password is the one of the database, from the terminal.
	password string
}

// The test follows the README of examples/shop with the real Node.js services,
// Angular, Postgres and a browser.
func TestDemo(t *testing.T) {
	t.Parallel()
	d := newDemo(t)

	d.must("up")
	d.settle()
	d.expectPage(map[string]string{"Catalog": "local", "Orders": "local", "Billing": "local"}, "invoice LOC-3")
	if got := d.count(); got != "3" {
		t.Errorf("the seed gave %s orders", got)
	}
	d.post("/orders?product=backpack")
	if got := d.count(); got != "4" {
		t.Errorf("%s orders after a new one", got)
	}

	// Billing leaves this machine. Orders calls it from a file, the page through
	// the proxy of its dev server, and nobody else uses it.
	before := d.processes()
	d.must("mode", "billing", "integration")
	d.settle()
	d.expectPage(map[string]string{"Catalog": "local", "Orders": "local", "Billing": "integration"}, "invoice INT-4")
	d.expectRestarts(before, "orders", "web")
	if billing := d.status()["billing"]; billing.State != api.StateRemote {
		t.Errorf("billing is %s", billing.State)
	}

	before = d.processes()
	d.must("config", "catalog", "sale")
	d.settle()
	d.expectPage(map[string]string{"Catalog": "local"}, "Sale: 20 % off")
	d.expectRestarts(before, "catalog")

	// The password comes from the terminal, and only shows on request.
	for _, service := range []string{"orders", "orders-db"} {
		if out := d.must("config", service); strings.Contains(out, d.password) || !strings.Contains(out, "********") {
			t.Errorf("lazydev config %s shows the password, or no stars:\n%s", service, out)
		}
	}
	if out := d.must("config", "orders", "--reveal"); !strings.Contains(out, d.password) {
		t.Errorf("--reveal does not show the password:\n%s", out)
	}

	// The data stays, and the seed does not come back.
	d.must("down")
	d.must("up")
	d.settle()
	if got := d.count(); got != "4" {
		t.Errorf("%s orders after down and up", got)
	}
	if got := strings.Count(d.must("logs", "orders-db", "--tail", "all"), "seed started"); got != 1 {
		t.Errorf("%d seeds", got)
	}

	// Only the page runs here, and the database is not needed any more.
	d.must("preset", "front-only")
	d.settle()
	d.expectPage(map[string]string{"Catalog": "integration", "Orders": "integration", "Billing": "integration"}, "Umbrella")
	for name, service := range d.status() {
		if want := map[string]bool{"web": true, "fake-integration": true}[name]; want != (service.State == api.StateRunning) {
			t.Errorf("%s is %s", name, service.State)
		}
	}
}

// newDemo copies what the repository has of the example, with the dependencies
// that npm installed next to it.
func newDemo(t *testing.T) *demo {
	t.Helper()
	skip := func(format string, args ...any) {
		t.Helper()
		if os.Getenv(demoRequired) != "" {
			t.Fatalf(format, args...)
		}
		t.Skipf(format, args...)
	}
	source, err := filepath.Abs("../../examples/shop")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath("node"); err != nil {
		skip("the test of the demo needs Node.js: %v", err)
	}
	modules := filepath.Join(source, "node_modules")
	if _, err := os.Stat(filepath.Join(modules, "@angular", "cli")); err != nil {
		skip("the test of the demo needs its dependencies. To install them, run npm ci in examples/shop")
	}
	chrome := findChrome()
	if chrome == "" {
		skip("the test of the demo needs Google Chrome or Chromium")
	}
	if os.Getenv(demoRequired) != "" {
		testkit.RunDocker(t, "version")
	}

	file := testkit.Read(filepath.Join(source, "lazydev.yaml"))
	image := regexp.MustCompile(`image: (\S+)`).FindStringSubmatch(file)
	if image == nil {
		t.Fatal("the demo has no image")
	}
	d := &demo{terminal: dockerTerminal(t, "", image[1]), chrome: chrome, ports: map[string]int{}}
	d.copy(source)
	if err := os.Symlink(modules, filepath.Join(d.dir, "node_modules")); err != nil {
		t.Fatal(err)
	}
	d.choosePorts()
	d.password = fmt.Sprintf("secret-%d", rand.Int64())
	d.env = append(d.env, "SHOP_DB_PASSWORD="+d.password)
	return d
}

// copy leaves out what is not in git.
func (d *demo) copy(source string) {
	d.t.Helper()
	out, err := exec.Command("git", "-C", source, "ls-files", "--cached", "--others", "--exclude-standard").Output()
	if err != nil {
		d.t.Fatalf("cannot list the files of the demo: %v", err)
	}
	for name := range strings.Lines(string(out)) {
		name = strings.TrimSpace(name)
		content, err := os.ReadFile(filepath.Join(source, name))
		if err == fs.ErrNotExist {
			continue
		} else if err != nil {
			d.t.Fatal(err)
		}
		testkit.Write(d.t, filepath.Join(d.dir, name), string(content))
	}
}

// choosePorts writes local files with other ports, so that several copies can
// run at the same time.
func (d *demo) choosePorts() {
	d.t.Helper()
	for _, service := range []string{"web", "catalog", "orders", "billing", "orders-db", "fake-integration"} {
		d.ports[service] = testkit.FreePort(d.t)
	}
	integration := fmt.Sprintf("http://localhost:%d", d.ports["fake-integration"])
	testkit.Write(d.t, filepath.Join(d.dir, "integration", "lazydev.local.yaml"),
		fmt.Sprintf("services: { fake-integration: { port: %d } }\n", d.ports["fake-integration"]))
	local := "services:\n"
	for _, service := range []string{"web", "orders-db"} {
		local += fmt.Sprintf("  %s: { port: %d }\n", service, d.ports[service])
	}
	for _, service := range []string{"catalog", "orders", "billing"} {
		local += fmt.Sprintf("  %s: { port: %d, remotes: { integration: %s/%[1]s } }\n", service, d.ports[service], integration)
	}
	testkit.Write(d.t, filepath.Join(d.dir, "lazydev.local.yaml"), local)
}

// settle waits until the services that run here are ready, and the switch
// under way is over.
func (d *demo) settle() {
	d.t.Helper()
	var waiting []string
	testkit.WaitFor(d.t, "the services to settle", func() bool {
		waiting = nil
		for name, service := range d.status() {
			switch {
			case service.Next != "":
			case service.State == api.StateRunning && service.Ready:
				continue
			case slices.Contains([]api.State{api.StateRemote, api.StateStopped}, service.State):
				continue
			}
			waiting = append(waiting, name+" "+string(service.State))
		}
		return len(waiting) == 0
	})
}

// processes returns what identifies the run of each service.
func (d *demo) processes() map[string]string {
	runs := map[string]string{}
	for name, service := range d.status() {
		if service.State == api.StateRunning {
			// An image has a container and no process id.
			runs[name] = fmt.Sprintf("%d %s since %s", *cmp.Or(service.PID, new(int)), service.Container, service.StartedAt.Format(time.RFC3339Nano))
		}
	}
	return runs
}

// expectRestarts checks that these services have another process than before,
// and that the other ones that ran before and still run have the same.
func (d *demo) expectRestarts(before map[string]string, names ...string) {
	d.t.Helper()
	for name, run := range d.processes() {
		if before[name] == "" {
			continue
		}
		if restarted := run != before[name]; restarted != slices.Contains(names, name) {
			d.t.Errorf("%s restarted: %t, %s then %s", name, restarted, before[name], run)
		}
	}
}

// count returns the number of orders in the database.
func (d *demo) count() string { return d.sql("select count(*) from orders") }

func (d *demo) post(path string) {
	d.t.Helper()
	response, err := http.Post(fmt.Sprintf("http://localhost:%d%s", d.ports["orders"], path), "", nil)
	if err != nil {
		d.t.Fatal(err)
	}
	defer response.Body.Close()
	if body, _ := io.ReadAll(response.Body); response.StatusCode != http.StatusCreated {
		d.t.Fatalf("POST %s answered %s: %s", path, response.Status, body)
	}
}

var (
	panels = regexp.MustCompile(`<app-api-panel [^>]*name="(\w+)"[^>]* data-from="(\w+)"`)
	body   = regexp.MustCompile(`(?s)<body>.*</body>`)
	tags   = regexp.MustCompile(`<[^>]*>`)
	spaces = regexp.MustCompile(`\s+`)
)

// expectPage opens the page in a browser until the panels say that their
// answers came from these places, and the page has the text.
func (d *demo) expectPage(from map[string]string, text string) {
	d.t.Helper()
	var shown map[string]string
	var page string
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); {
		html := d.open()
		shown = map[string]string{}
		for _, panel := range panels.FindAllStringSubmatch(html, -1) {
			shown[panel[1]] = panel[2]
		}
		page = spaces.ReplaceAllString(tags.ReplaceAllString(body.FindString(html), ""), " ")
		good := strings.Contains(page, text)
		for name, where := range from {
			good = good && shown[name] == where
		}
		if good {
			return
		}
	}
	d.t.Fatalf("the page never showed %v and %q. Its last state was %v:\n%s", from, text, shown, page)
}

// open returns what the page has once its scripts ran.
func (d *demo) open() string {
	d.t.Helper()
	ctx, cancel := context.WithTimeout(d.t.Context(), testkit.Patience)
	defer cancel()
	cmd := exec.CommandContext(ctx, d.chrome, "--headless", "--disable-gpu", "--no-first-run", "--user-data-dir="+testkit.Dir(d.t),
		"--virtual-time-budget=3000", "--dump-dom", fmt.Sprintf("http://localhost:%d/", d.ports["web"]))
	out, err := cmd.Output()
	if err != nil && ctx.Err() == nil {
		d.t.Logf("the browser ended with: %v", err)
	}
	return string(out)
}

func findChrome() string {
	names := []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"}
	for _, name := range slices.Insert(names, 0, cmp.Or(os.Getenv("CHROME"), names[0])) {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	return ""
}
