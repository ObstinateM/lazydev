package tui_test

import (
	"fmt"
	"strings"
	"testing"
)

func TestMouse(t *testing.T) {
	var services strings.Builder
	for i := range 30 {
		fmt.Fprintf(&services, "  service-%02d: { command: sleep 1000 }\n", i)
	}
	screen := newShop(t, services.String()).open(80, 24)

	screen.Click("service-03")
	screen.Expect("4 of 30")
	screen.Click("[1]")
	if got := focused(t, screen.Styled()); got != "[1]" {
		t.Fatalf("the click gives the focus to %q", got)
	}
	screen.Click("service-05")
	screen.Expect("6 of 30")
	if got := focused(t, screen.Styled()); got != "[2]" {
		t.Fatalf("the click gives the focus to %q", got)
	}

	// The wheel shows other rows and leaves the selection.
	screen.Wheel("service-05", 3)
	screen.Expect("service-06", "service-16", "6 of 30")
	screen.ExpectNo("service-05")
	screen.Click("service-16")
	screen.Expect("17 of 30")
	screen.Wheel("service-16", -20)
	screen.Expect("service-00")
	// A key brings the selected row back.
	screen.Press("j")
	screen.Expect("service-17", "18 of 30")

	screen.Click("Info")
	screen.ExpectLine("Name", "service-17")
	if got := focused(t, screen.Styled()); got != "[0]" {
		t.Fatalf("the click gives the focus to %q", got)
	}
}

func TestMouseInAMenu(t *testing.T) {
	screen := newShop(t, twoServices).open(80, 24)
	screen.Press("?")
	screen.Click("Next tab")
	screen.Click("Next tab")
	screen.ExpectNo("─── Global")
	screen.Expect("No configuration to show yet")

	screen.Press("?")
	screen.Wheel("Next tab", 10)
	screen.Expect("First row")
	screen.Click("[1]")
	screen.ExpectNo("First row")
}
