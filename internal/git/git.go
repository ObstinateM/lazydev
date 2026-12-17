// Package git asks git what it does with a file. LazyDev works without git, so
// no answer is never an error.
package git

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/ObstinateM/lazydev/internal/process"
)

// limit is how long git has for one question. The user waits for the answer.
const limit = time.Second

// literal makes git take names such as "[id].json" as they are, and not as
// patterns.
const literal = "--literal-pathspecs"

// State is what git does with a file.
type State string

const (
	// Unknown: the file is in no repository, or git gave no answer.
	Unknown State = ""
	// Tracked: a commit can contain the changes of the file.
	Tracked State = "tracked"
	// Hidden: git tracks the file and was told to ignore its changes, with
	// `git update-index --skip-worktree` or --assume-unchanged.
	Hidden State = "hidden"
	// Untracked: git does not know the file, and would show it as a new one.
	Untracked State = "untracked"
	// Ignored: a .gitignore names the file.
	Ignored State = "ignored"
)

// States returns the state of some files, which may not exist yet, by path.
func States(ctx context.Context, paths []string) map[string]State {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	repositories := map[string][]string{}
	for _, path := range paths {
		if root := repository(path); root != "" {
			repositories[root] = append(repositories[root], path)
		}
	}
	states := map[string]State{}
	for root, inside := range repositories {
		files := make([]string, len(inside))
		for i, path := range inside {
			files[i], _ = filepath.Rel(root, path)
		}
		// A capital letter is a normal file, S has skip-worktree, and a small
		// letter has assume-unchanged.
		listed, err := run(ctx, root, "", append([]string{literal, "ls-files", "-v", "-z", "--"}, files...)...)
		if err != nil {
			continue
		}
		known := map[string]State{}
		for _, line := range strings.Split(listed, "\x00") {
			if mark, name, found := strings.Cut(line, " "); found {
				known[name] = Tracked
				if mark == "S" || mark != strings.ToUpper(mark) {
					known[name] = Hidden
				}
			}
		}
		// This command refuses the literal names of the others, where "./" does the
		// same. Its code is 1 when none of the files is ignored.
		out, err := run(ctx, root, "./"+strings.Join(files, "\x00./"), "check-ignore", "-z", "--stdin")
		if exit := (*exec.ExitError)(nil); err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
			continue
		}
		ignored := strings.Split(out, "\x00")
		for i, path := range inside {
			switch {
			case known[files[i]] != "":
				states[path] = known[files[i]]
			case slices.Contains(ignored, "./"+files[i]):
				states[path] = Ignored
			default:
				states[path] = Untracked
			}
		}
	}
	return states
}

// Unmodified tells whether git tracks a file and has its exact content.
func Unmodified(ctx context.Context, path string) bool {
	root := repository(path)
	if root == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	file, _ := filepath.Rel(root, path)
	if _, err := run(ctx, root, "", literal, "ls-files", "--error-unmatch", "--", file); err != nil {
		return false
	}
	_, err := run(ctx, root, "", literal, "diff", "--quiet", "--no-ext-diff", "--", file)
	return err == nil
}

// repository returns the folder of the repository that has a file, or "". It
// spares a useless git command, which would offer to install git on a Mac that
// does not have it.
func repository(path string) string {
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		if dir == filepath.Dir(dir) {
			return ""
		}
	}
}

// run executes a git command that only reads, and returns what it prints.
func run(ctx context.Context, root, input string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-optional-locks"}, args...)...)
	cmd.Dir = root
	// A daemon that a git hook started has variables that point at the
	// repository of the hook.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(variable string) bool { return strings.HasPrefix(variable, "GIT_") })
	cmd.Stdin = strings.NewReader(input)
	var out bytes.Buffer
	cmd.Stdout = &out
	// git may start other programs, which end with it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = limit / 10
	err := process.Launch(cmd)
	if err == nil {
		err = cmd.Wait()
	}
	return out.String(), err
}
