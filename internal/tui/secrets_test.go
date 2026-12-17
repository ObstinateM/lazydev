package tui_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httputil"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

const theSecret = "not-a-real-secret"

const withSecrets = `  orders:
    command: 'echo "token $TOKEN"; sleep 1000'
    env:
      TOKEN: "${env.LAZY_TOKEN}"
      URL: "postgres://app:${env.LAZY_TOKEN}@localhost/db"
      LEVEL: info
    files: [{ target: .env, set: { KEY: "${env.LAZY_TOKEN}" } }]
  web: { command: sleep 1000, env: { OTHER: "${env.LAZY_TOKEN}" } }
`

func TestTheConfigTabHidesTheSecrets(t *testing.T) {
	t.Setenv("LAZY_TOKEN", theSecret)
	shop := newShop(t, withSecrets)
	testkit.Write(t, filepath.Join(shop.dir, "lazydev.local.yaml"), "services: { orders: { env: { LEVEL: debug } } }\n")
	shop.up()
	screen := shop.open(130, 40)
	screen.ExpectLine("token ********")
	screen.Press("0", "]", "esc")
	masked := func() {
		t.Helper()
		screen.ExpectLine("TOKEN", "********")
		screen.ExpectLine("from ${env.LAZY_TOKEN}")
		screen.ExpectLine("URL", "postgres://app:********@localhost/db")
		screen.ExpectLine("KEY", "********")
		screen.ExpectLine("LEVEL", "debug")
		screen.ExpectLine("Show the secrets: v")
		screen.ExpectNo(theSecret, "until a restart")
	}
	masked()

	screen.Press("v")
	screen.ExpectLine("TOKEN", theSecret)
	screen.ExpectLine("URL", "postgres://app:"+theSecret+"@localhost/db")
	screen.ExpectLine("KEY", theSecret)
	screen.Expect("The secrets are visible")
	screen.ExpectLine("Hide the secrets: v")
	checkFrames(t, screen)
	screen.Press("v")
	// They go at once, without an answer from the daemon.
	if strings.Contains(screen.Text(), theSecret) {
		t.Errorf("the secret is still there:\n%s", screen.Text())
	}
	masked()

	// Whatever takes the eyes away hides them, and nothing shows them again.
	for what, keys := range map[string][2]string{
		"another service": {"j", "k"}, "another tab": {"]", "["}, "another panel": {"1", "2"}, "a popup": {"?", "esc"},
	} {
		screen.Press("v")
		screen.ExpectLine("TOKEN", theSecret)
		screen.Press(keys[0])
		if strings.Contains(screen.Text(), theSecret) {
			t.Errorf("%s still shows the secret:\n%s", what, screen.Text())
		}
		screen.Press(keys[1])
		if strings.Contains(screen.Text(), theSecret) {
			t.Errorf("after %s the secret is back:\n%s", what, screen.Text())
		}
		masked()
	}

	// From the main panel too.
	screen.Press("0", "v")
	screen.ExpectLine("TOKEN", theSecret)
	screen.Press("esc")
	masked()
}

func TestAChangedSecretSaysSo(t *testing.T) {
	t.Setenv("LAZY_TOKEN", theSecret)
	shop := newShop(t, withSecrets)
	shop.up("orders")
	screen := shop.open(130, 40)
	screen.Press("0", "]", "esc")
	screen.ExpectLine("TOKEN", "********")
	shop.write(strings.Replace(withSecrets, `"${env.LAZY_TOKEN}"`, `"${env.LAZY_OTHER:-another}"`, 1))
	screen.ExpectLine("runs with another value until a restart")
	screen.ExpectLine("from ${env.LAZY_OTHER:-********}")
	screen.Press("v")
	screen.ExpectLine("runs with " + theSecret + " until a restart")
	screen.ExpectLine("from ${env.LAZY_OTHER:-another}")
}

func TestNothingToReveal(t *testing.T) {
	screen := newShop(t, "  web: { command: sleep 1000, env: { LEVEL: info } }\n").open(130, 40)
	screen.Press("0", "]", "esc")
	screen.ExpectLine("LEVEL", "info")
	screen.ExpectNo("secrets: v")
	screen.Press("v")
	screen.ExpectLine("Disabled: nothing is hidden here")
}

func TestTheScreenNamesTheLocalFileAndWhatIsMissing(t *testing.T) {
	shop := newShop(t, withSecrets)
	local := testkit.Write(t, filepath.Join(shop.dir, "lazydev.local.yaml"), "{}\n")
	screen := shop.openOnAll(240, 40) // wide enough for the paths on one row
	screen.Press("1", "]")
	screen.ExpectLine("Local file", "lazydev.local.yaml")
	screen.Press("2", "j", "space")
	screen.Expect("LAZY_TOKEN", "Nothing was started") // the rest wraps where the path ends
	screen.Press("esc")
	testkit.Write(t, local, "services: { orders: { prot: 1 } }\n")
	screen.Press("1")
	screen.Expect("lazydev.local.yaml:1:23:", `"prot"`)
}

// slowly puts a server between the UI and the daemon, which keeps each answer
// with secrets until the test lets it go. It returns the home of the UI.
func slowly(t *testing.T, daemon home.Home) (through home.Home, asked, release, answered chan struct{}) {
	t.Helper()
	through = home.Home{Dir: testkit.Home(t)}
	asked, release, answered = make(chan struct{}), make(chan struct{}), make(chan struct{})
	proxy := &httputil.ReverseProxy{
		FlushInterval: -1,
		Rewrite:       func(r *httputil.ProxyRequest) { r.Out.URL.Scheme, r.Out.URL.Host = "http", "daemon" },
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", daemon.Socket())
		}},
	}
	listener, err := net.Listen("unix", through.Socket())
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !r.URL.Query().Has("reveal") {
			proxy.ServeHTTP(w, r)
			return
		}
		asked <- struct{}{}
		<-release
		proxy.ServeHTTP(w, r)
		_ = http.NewResponseController(w).Flush()
		answered <- struct{}{}
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return through, asked, release, answered
}

// The answer can come after the user has left. It must not wait in the tab.
func TestALateAnswerIsNotKept(t *testing.T) {
	t.Setenv("LAZY_TOKEN", theSecret)
	shop := newShop(t, withSecrets)
	through, asked, release, answered := slowly(t, shop.home)
	shop.home = through
	screen := shop.open(130, 40)
	screen.Press("0", "]", "esc")
	screen.ExpectLine("TOKEN", "********")

	screen.Press("v")
	<-asked
	// Nothing is visible before the answer, so nothing says that it is.
	if strings.Contains(screen.Text(), "The secrets are visible") {
		t.Errorf("the secrets are still hidden:\n%s", screen.Text())
	}
	screen.Press("0", "]", "esc")
	release <- struct{}{}
	<-answered
	screen.ExpectLine("Command", "echo")
	screen.Press("0", "2", "0", "2", "0", "[", "esc")
	if strings.Contains(screen.Text(), theSecret) {
		t.Errorf("the secret shows without its key:\n%s", screen.Text())
	}
	screen.ExpectLine("TOKEN", "********")

	screen.Press("v")
	<-asked
	release <- struct{}{}
	<-answered
	screen.ExpectLine("TOKEN", theSecret)
	screen.Expect("The secrets are visible")
}
