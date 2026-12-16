package daemon_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

func TestOpenListsStoppedServices(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, "name: shop\nservices:\n  orders: { command: run, port: 3001, path: apps/orders }\n  web: { command: run }\n")
	if ws.Name != "shop" || len(ws.Services) != 2 {
		t.Fatalf("unexpected workspace: %+v", ws)
	}
	orders := ws.Services[0]
	if orders.State != api.StateStopped || orders.PID != nil || *orders.Port != 3001 || orders.Command != "run" ||
		orders.Path != filepath.Join(filepath.Dir(ws.File), "apps/orders") {
		t.Errorf("unexpected service: %+v", orders)
	}

	all, err := c.Workspaces(t.Context())
	if err != nil || len(all) != 1 || all[0].ID != ws.ID {
		t.Errorf("workspaces = %+v, %v", all, err)
	}
}

func TestOpenRefusals(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	dir := testkit.Dir(t)
	file := testkit.Write(t, filepath.Join(dir, "bad.yaml"), "services:\n  orders:\n    command: run\n    prot: 1\n")

	_, err := c.Open(t.Context(), api.OpenRequest{Dir: dir, File: "bad.yaml"})
	var failure *api.Error
	if !errors.As(err, &failure) || failure.Code != api.CodeInvalidWorkspace || len(failure.Problems) != 1 {
		t.Fatalf("got %v, want an invalid workspace with one problem", err)
	}
	if p := failure.Problems[0]; p.File != file || p.Line != 4 || p.Column != 5 || !strings.Contains(p.Message, "prot") {
		t.Errorf("unexpected problem: %+v", p)
	}
	if !strings.Contains(err.Error(), file+":4:5: unknown key") {
		t.Errorf("message = %q, want the file and the line", err)
	}

	for name, request := range map[string]api.OpenRequest{
		"nothing in the folder": {Dir: dir},
		"missing file":          {Dir: dir, File: "absent.yaml"},
	} {
		if _, err := c.Open(t.Context(), request); errorCode(err) != api.CodeWorkspaceNotFound {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if _, err := c.Open(t.Context(), api.OpenRequest{Dir: "relative"}); errorCode(err) != api.CodeBadRequest {
		t.Errorf("relative folder: got %v", err)
	}
	if _, err := c.Workspace(t.Context(), "absent"); errorCode(err) != api.CodeWorkspaceNotFound {
		t.Errorf("unknown id: got %v", err)
	}
}

func TestInvalidEditKeepsTheRunningStack(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, "services: { a: { command: sleep 1000 } }\n")
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}

	testkit.Write(t, ws.File, "services: { a: { comand: sleep 1000 } }\n")
	again, err := c.Open(t.Context(), api.OpenRequest{Dir: filepath.Dir(ws.File)})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(again.Error, "comand") || service(t, again, "a").State != api.StateRunning {
		t.Errorf("want the error next to the running service, got %+v", again)
	}
	if _, err := c.Restart(t.Context(), ws.ID); errorCode(err) != api.CodeInvalidWorkspace {
		t.Errorf("restart with an invalid file: got %v", err)
	}
	if _, err := c.Down(t.Context(), ws.ID); err != nil {
		t.Errorf("down with an invalid file: %v", err)
	}
	waitState(t, c, ws.ID, "a", api.StateStopped)
}

func TestServiceRemovedFromTheFileCanStillBeStopped(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, "services: { a: { command: sleep 1000 }, b: { command: sleep 1000 } }\n")
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, ws.File, "services: { b: { command: sleep 1000 } }\n")
	edited, err := c.Open(t.Context(), api.OpenRequest{Dir: filepath.Dir(ws.File)})
	if err != nil {
		t.Fatal(err)
	}
	a := service(t, edited, "a")
	if a.State != api.StateRunning {
		t.Fatalf("the removed service is not shown as running: %+v", a)
	}
	if _, err := c.Down(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	if testkit.Exists(*a.PID) {
		t.Error("the removed service is still running")
	}
	after, err := c.Workspace(t.Context(), ws.ID)
	if err != nil || len(after.Services) != 1 {
		t.Errorf("the removed service is still listed: %+v, %v", after, err)
	}
}
