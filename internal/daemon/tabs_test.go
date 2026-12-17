package daemon_test

import (
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// The daemon says where the clients show each service, so that they all show
// the same split.
func TestTabOfEachService(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  orders: { command: sleep 1000 }
  db: { image: postgres:18 }
  idp: { command: ./start-idp.sh, infra: true }
  cache: { image: redis:8, infra: false }
  front: { command: sleep 1000, infra: false }
  migrate: { command: ./migrate, type: task }
  fixtures: { image: loader:1, type: task }
`)
	want := map[string]api.Tab{
		"orders": api.TabApps, "db": api.TabInfra, "idp": api.TabInfra, "cache": api.TabApps,
		"front": api.TabApps, "migrate": api.TabTasks, "fixtures": api.TabTasks,
	}
	for name, tab := range want {
		if got := service(t, ws, name).Tab; got != tab {
			t.Errorf("%s is in %q, want %q", name, got, tab)
		}
	}
}
