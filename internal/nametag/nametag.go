// Package nametag puts the name of a service in front of its lines when the
// logs of several services come together. The terminal UI and the command line
// use the same names and colours.
package nametag

import (
	"hash/fnv"
	"image/color"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/ObstinateM/lazydev/internal/api"
)

// palette has the colours of the names. Each one keeps a contrast of 3 or more
// on the usual dark and light backgrounds, and is far from the red and the green
// that tell a state. They come from the fixed part of the 256 colours, so they
// look the same everywhere. A terminal with 16 colours gets basic, where two
// names may share one.
var palette = [...]struct {
	fixed string
	basic color.Color
}{
	{"33", lipgloss.Blue},
	{"130", lipgloss.BrightMagenta},
	{"30", lipgloss.Cyan},
	{"163", lipgloss.Magenta},
	{"137", lipgloss.BrightBlue},
	{"135", lipgloss.BrightMagenta},
	{"31", lipgloss.BrightCyan},
	{"104", lipgloss.BrightBlue},
}

// Tags are the names of some services, ready to be shown.
type Tags struct {
	// Width is the one of every label.
	Width int
	tags  map[string]Tag
}

// Tag is the name of one service.
type Tag struct {
	// Label is the name, shorter when it is too long, and padded.
	Label string
	// colour is an index in palette.
	colour int
}

// New returns the tags of the services in shown. No label is wider than a limit
// above 0, and two services never have the same one.
//
// all has every service of the workspace in the order of the files, because the
// colour of one depends on those before it in its own file: two of them get the
// same only when the file has more services than colours. So a colour is the same
// on every machine and in every workspace that includes the file, and a service
// added at the end of the file changes no other. The price is that services of
// two files may share a colour, whatever their number.
func New(all, shown []api.Service, limit int) Tags {
	t := Tags{tags: map[string]Tag{}}
	names := make([]string, len(shown))
	for i, service := range shown {
		names[i] = service.Name
	}
	for _, name := range names {
		label := name
		if limit > 0 && len(name) > limit {
			label = shorten(name, names, limit)
		}
		t.tags[name] = Tag{Label: label}
		t.Width = max(t.Width, lipgloss.Width(label))
	}
	// used has the services of each file for each colour.
	used := map[string]*[len(palette)]int{}
	for _, service := range all {
		file := used[service.File]
		if file == nil {
			file = new([len(palette)]int)
			used[service.File] = file
		}
		hash := fnv.New32a()
		hash.Write([]byte(service.Name))
		colour := int(hash.Sum32() % uint32(len(palette)))
		for file[colour] > slices.Min(file[:]) {
			colour = (colour + 1) % len(palette)
		}
		file[colour]++
		if tag, found := t.tags[service.Name]; found {
			tag.Label += strings.Repeat(" ", t.Width-lipgloss.Width(tag.Label))
			t.tags[service.Name] = Tag{tag.Label, colour}
		}
	}
	return t
}

// Limit is the widest label for a screen of some width. The text of the lines
// matters more than the names.
func Limit(width int) int { return max(8, min(width/4, 24)) }

// Of returns the tag of a service.
func (t Tags) Of(service string) Tag { return t.tags[service] }

// Style is the colour of the name in a terminal.
func (t Tag) Style(profile colorprofile.Profile) lipgloss.Style {
	c := palette[t.colour]
	fixed := lipgloss.Color(c.fixed)
	return lipgloss.NewStyle().Foreground(lipgloss.Complete(profile)(c.basic, fixed, fixed))
}

// shorten cuts a name, which only has simple characters. It keeps the beginning
// and the end, as names often share one of them, and moves the cut until no
// other name looks the same.
func shorten(name string, others []string, width int) string {
	const gap = "…"
	width--
	unique := func(cut func(name string) string) bool {
		for _, other := range others {
			if other != name && len(other) > width+1 && cut(other) == cut(name) {
				return false
			}
		}
		return true
	}
	for i := range width + 1 {
		start := (width - width/2 + i) % (width + 1)
		cut := func(name string) string { return name[:start] + gap + name[len(name)-(width-start):] }
		if unique(cut) {
			return cut(name)
		}
	}
	// The names only differ far from both ends: show the first difference.
	from := 0
	for _, other := range others {
		same := 0
		for other != name && same < min(len(name), len(other)) && name[same] == other[same] {
			same++
		}
		from = max(from, same)
	}
	return gap + name[from:min(len(name), from+width)]
}
