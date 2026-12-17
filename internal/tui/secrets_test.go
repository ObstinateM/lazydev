package tui_test

import (
	"path/filepath"
	"strings"
	"testing"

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
	screen.Press("]")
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
	screen.Press("]")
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
	screen.Press("]")
	screen.ExpectLine("LEVEL", "info")
	screen.ExpectNo("secrets: v")
	screen.Press("v")
	screen.ExpectLine("Disabled: nothing is hidden here")
}

func TestTheScreenNamesTheLocalFileAndWhatIsMissing(t *testing.T) {
	shop := newShop(t, withSecrets)
	local := testkit.Write(t, filepath.Join(shop.dir, "lazydev.local.yaml"), "{}\n")
	screen := shop.openOnAll(150, 40)
	screen.Press("1", "]")
	screen.ExpectLine("Local file", "/")
	screen.Expect("lazydev.local.yaml")
	screen.Press("2", "j", "space")
	screen.Expect("LAZY_TOKEN, which is not set in", "Nothing was started")
	screen.Press("esc")
	testkit.Write(t, local, "services: { orders: { prot: 1 } }\n")
	screen.Press("1")
	screen.Expect(":1:23", `unknown key "prot"`)
}
