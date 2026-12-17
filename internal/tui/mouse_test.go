package tui_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/testkit"
)

func TestMouse(t *testing.T) {
	var services strings.Builder
	for i := range 30 {
		fmt.Fprintf(&services, "  service-%02d: { command: sleep 1000 }\n", i)
	}
	screen := newShop(t, services.String()).open(80, 24)

	screen.Click("service-03")
	screen.Expect("5 of 31")
	screen.Click("[1]")
	if got := focused(t, screen.Styled()); got != "[1]" {
		t.Fatalf("the click gives the focus to %q", got)
	}
	screen.Click("service-05")
	screen.Expect("7 of 31")
	if got := focused(t, screen.Styled()); got != "[2]" {
		t.Fatalf("the click gives the focus to %q", got)
	}

	// The wheel shows other rows and leaves the selection.
	screen.Wheel("service-05", 4)
	screen.Expect("service-07", "service-16", "7 of 31")
	screen.ExpectNo("service-05")
	screen.Click("service-16")
	screen.Expect("18 of 31")
	screen.Wheel("service-16", -20)
	screen.Expect("service-00")
	// A key brings the selected row back.
	screen.Press("j")
	screen.Expect("service-17", "19 of 31")

	screen.Click("Info")
	screen.ExpectLine("Name", "service-17")
	if got := focused(t, screen.Styled()); got != "[0]" {
		t.Fatalf("the click gives the focus to %q", got)
	}
}

func TestMouseInAMenu(t *testing.T) {
	screen := newShop(t, twoServices).open(80, 26)
	screen.Press("?")
	screen.Click("Next tab")
	screen.Click("Next tab")
	screen.ExpectNo("─── Global")
	// The text wraps in a narrow panel.
	screen.Expect("Images and infra: true go")

	screen.Press("?")
	screen.Wheel("Next tab", 10)
	screen.Expect("First row")
	screen.Click("[1]")
	screen.ExpectNo("First row")
}

func TestClickOnTheTitleOfAProblemKeepsTheOpenTab(t *testing.T) {
	shop := newShop(t, "  orders: { comand: run }\n")
	screen := shop.start(120, 35)
	screen.Expect("Invalid file")
	content := testkit.Write(t, filepath.Join(testkit.Dir(t), "new.yaml"), "name: shop\nservices:\n"+twoServices)
	t.Setenv("EDITOR", "cp '"+content+"'")
	screen.Press("e")
	screen.ExpectLine("○ orders")
	screen.Press("j", "0", "]", "]", "esc")
	screen.ExpectLine("Process id")

	// The file becomes invalid for a daemon that has never seen a valid one.
	testkit.Write(t, shop.file, "name: shop\nservices:\n  orders: { comand: run }\n")
	if err := shop.client.StopDaemon(t.Context()); err != nil {
		t.Fatal(err)
	}
	screen.Expect("Start it again?")
	testkit.Daemon(t, shop.home.Dir)
	screen.Expect("Invalid file")
	screen.Click("Invalid file")
	testkit.Write(t, shop.file, "name: shop\nservices:\n"+twoServices)
	screen.Press("e")
	screen.ExpectLine("Process id")
}
