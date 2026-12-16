package testkit

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// SmallImage has a shell and the usual tools, for 4 MB.
const SmallImage = "busybox:1.37"

// Docker skips the test when Docker is missing, and gets the images that the
// test needs. It returns a home whose containers and volumes are removed at
// the end: those with the label of this very home, and nothing else.
func Docker(t testing.TB, images ...string) (dir string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "docker", "version", "--format", "{{.Server.Version}}").CombinedOutput(); err != nil {
		t.Skipf("this test needs Docker, which is missing or does not run: %v %s", err, bytes.TrimSpace(out))
	}
	for _, image := range append(images, SmallImage) {
		if exec.Command("docker", "image", "inspect", image).Run() != nil {
			RunDocker(t, "pull", "--quiet", image)
		}
	}

	dir = Home(t)
	// This runs after the end of the daemon, and before the home is gone.
	t.Cleanup(func() {
		label := "label=" + HomeLabel(t, dir)
		if left := RunDocker(t, "ps", "--all", "--quiet", "--filter", label); left != "" {
			t.Errorf("the daemon left containers: %s", RunDocker(t, "ps", "--all", "--filter", label))
			RunDocker(t, append([]string{"rm", "--force", "--volumes"}, strings.Fields(left)...)...)
		}
		if left := RunDocker(t, "volume", "ls", "--quiet", "--filter", label); left != "" {
			RunDocker(t, append([]string{"volume", "rm"}, strings.Fields(left)...)...)
		}
	})
	return dir
}

// HomeLabel is the label of everything that the daemon of a home creates.
func HomeLabel(t testing.TB, dir string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return "lazydev.home=" + real
}

// RunDocker runs a docker command that has to succeed, and returns its output.
func RunDocker(t testing.TB, args ...string) string {
	t.Helper()
	// The context of the test is over during its cleanup.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// FakeDocker writes a docker command made of a shell script, for what cannot
// be asked from the real one. It returns a PATH where it comes first.
func FakeDocker(t testing.TB, script string) (path string) {
	t.Helper()
	dir := Dir(t)
	file := Write(t, filepath.Join(dir, "docker"), "#!/bin/sh\n"+script)
	if err := os.Chmod(file, 0o755); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%s:%s", dir, os.Getenv("PATH"))
}

// RealDocker returns the path of the docker command.
func RealDocker(t testing.TB) string {
	t.Helper()
	path, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal(err)
	}
	return path
}
