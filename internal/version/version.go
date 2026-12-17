// Package version says which LazyDev this is, and which of two versions is the
// newer one.
package version

import (
	"cmp"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
)

// Unknown is the version of a build that says nothing about its source, such
// as one made with -buildvcs=false outside a module download.
const Unknown = "dev"

// Info describes one build of LazyDev.
type Info struct {
	// Version is a tag such as v0.2.0, a pseudo-version of Go such as
	// v0.0.0-20261217101500-1a2b3c4d5e6f, or Unknown.
	Version string
	// Commit is the full hash of the commit, or "" when the build does not know
	// it, as with go install of a tagged version.
	Commit string
	// Modified tells that the source had changes that were not committed.
	Modified bool
	// Go is the version of the toolchain, and Platform the system and the
	// processor, such as darwin/arm64.
	Go, Platform string
}

// Resolve completes what a release build received with -ldflags. Without it,
// the version and the commit come from what go build and go install record in
// every binary.
func Resolve(version, commit string) Info {
	info := Info{Version: version, Commit: commit, Go: runtime.Version(), Platform: runtime.GOOS + "/" + runtime.GOARCH}
	if build, ok := debug.ReadBuildInfo(); ok {
		if info.Version == "" && build.Main.Version != "(devel)" {
			info.Version = build.Main.Version
		}
		for _, setting := range build.Settings {
			switch {
			case setting.Key == "vcs.revision" && info.Commit == "":
				info.Commit = setting.Value
			case setting.Key == "vcs.modified" && commit == "":
				info.Modified = setting.Value == "true"
			}
		}
	}
	info.Version = cmp.Or(info.Version, Unknown)
	return info
}

// ShortCommit is the commit as git shows it in a log, or "unknown".
func (i Info) ShortCommit() string {
	if i.Commit == "" {
		return "unknown"
	}
	short := i.Commit[:min(len(i.Commit), 12)]
	if i.Modified {
		short += " with changes"
	}
	return short
}

// Order is how the version of a daemon stands to the one of its client.
type Order int

const (
	Same Order = iota
	Older
	Newer
	// Other is a different version, when one of the two is not a version
	// number, so that nobody can tell which is newer.
	Other
)

// String is the name of an order in JSON.
func (o Order) String() string {
	switch o {
	case Same:
		return "same"
	case Older:
		return "older"
	case Newer:
		return "newer"
	}
	return "other"
}

// Compare tells how the version of a daemon stands to the one of its client.
// Versions follow semantic versioning, with a v in front. What comes after a +
// does not count, as in a pseudo-version of a build with changes.
func Compare(daemon, client string) Order {
	if daemon == client {
		return Same
	}
	d, dOK := parse(daemon)
	c, cOK := parse(client)
	if !dOK || !cOK {
		return Other
	}
	switch order := compareParsed(d, c); {
	case order < 0:
		return Older
	case order > 0:
		return Newer
	}
	return Same
}

type semantic struct {
	numbers    [3]int
	prerelease []string
}

func parse(text string) (semantic, bool) {
	var v semantic
	text, ok := strings.CutPrefix(text, "v")
	if !ok {
		return v, false
	}
	text, _, _ = strings.Cut(text, "+")
	core, prerelease, hasPrerelease := strings.Cut(text, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, part := range parts {
		number, err := strconv.Atoi(part)
		if err != nil || number < 0 {
			return v, false
		}
		v.numbers[i] = number
	}
	if hasPrerelease {
		v.prerelease = strings.Split(prerelease, ".")
	}
	return v, true
}

// compareParsed follows the rules of semver.org: a prerelease comes before its
// release, and its parts compare as numbers when they are numbers.
func compareParsed(a, b semantic) int {
	for i := range a.numbers {
		if order := cmp.Compare(a.numbers[i], b.numbers[i]); order != 0 {
			return order
		}
	}
	switch {
	case len(a.prerelease) == 0 && len(b.prerelease) == 0:
		return 0
	case len(a.prerelease) == 0:
		return 1
	case len(b.prerelease) == 0:
		return -1
	}
	for i := range min(len(a.prerelease), len(b.prerelease)) {
		x, y := a.prerelease[i], b.prerelease[i]
		xNumber, xErr := strconv.Atoi(x)
		yNumber, yErr := strconv.Atoi(y)
		var order int
		switch {
		case xErr == nil && yErr == nil:
			order = cmp.Compare(xNumber, yNumber)
		case xErr == nil:
			order = -1
		case yErr == nil:
			order = 1
		default:
			order = strings.Compare(x, y)
		}
		if order != 0 {
			return order
		}
	}
	return cmp.Compare(len(a.prerelease), len(b.prerelease))
}
