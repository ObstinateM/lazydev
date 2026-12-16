package docker

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// HasImage tells whether an image is on this machine.
func (d *Docker) HasImage(ctx context.Context, image string) (bool, error) {
	_, err := d.run(ctx, d.limit, "", "image", "inspect", "--format", "{{.Id}}", image)
	var no refusal
	if errors.As(err, &no) {
		return false, nil
	}
	return err == nil, err
}

// Pull returns the command that downloads an image. Progress reads what it
// prints.
func (d *Docker) Pull(image string) string { return d.command("pull", image) }

// Progress sums up what docker pull prints. Without a terminal, that is a line
// each time that a layer changes, and no number of bytes.
type Progress struct {
	image  string
	report func(string)
	line   string
	// layers has the step of each layer that was named.
	layers map[string]step
}

type step int

const (
	downloading step = iota
	downloaded
	unpacked
)

// steps reads the words of Docker. The others do not change the step.
var steps = map[string]step{
	"Download complete": downloaded, "Pull complete": unpacked, "Already exists": unpacked,
}

// NewProgress calls report with a short sentence each time that it changes.
func NewProgress(image string, report func(string)) *Progress {
	report("downloading " + image)
	return &Progress{image: image, report: report, layers: map[string]step{}}
}

func (p *Progress) Write(output []byte) (int, error) {
	p.line += string(output)
	for {
		line, rest, ended := strings.Cut(p.line, "\n")
		if !ended {
			return len(output), nil
		}
		p.line = rest
		p.read(strings.TrimSpace(line))
	}
}

func (p *Progress) read(line string) {
	// Only a layer has an id of 12 characters before the colon.
	layer, words, _ := strings.Cut(line, ": ")
	if len(layer) != 12 || strings.Trim(layer, "0123456789abcdef") != "" {
		return
	}
	p.layers[layer] = max(p.layers[layer], steps[words])
	here, ready := 0, 0
	for _, step := range p.layers {
		if step >= downloaded {
			here++
		}
		if step == unpacked {
			ready++
		}
	}
	if here < len(p.layers) {
		p.report(fmt.Sprintf("downloading %d of %d layers of %s", here, len(p.layers), p.image))
	} else {
		p.report(fmt.Sprintf("unpacking %d of %d layers of %s", ready, len(p.layers), p.image))
	}
}
