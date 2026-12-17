package tui

import (
	"slices"
	"strings"

	"github.com/ObstinateM/lazydev/internal/api"
)

// files shows what LazyDev writes for a service, below its variables.
func (t theme) files(service api.Service, config api.Config, width int) []string {
	var lines []string
	for i, file := range config.Files {
		if i > 0 || len(config.Variables)+len(config.Removed) > 0 || service.HasConfigs() {
			lines = append(lines, "")
		}
		lines = append(lines, paragraph(t.path, file.Target, width)...)
		rows := values{theme: t, width: width - 2}
		add := func(text span) { rows.lines = append(rows.lines, paragraph(text.style, text.text, rows.width)...) }
		switch file.Source {
		case api.SourceTemplate:
			add(span{"from the template " + short(file.Template), t.muted})
		case api.SourceContent:
			add(span{"from the workspace file", t.muted})
		case api.SourceSet:
			add(span{"only the keys below change", t.muted})
		case api.SourceOriginal:
			next := "another config wrote it, and the next start puts the original back"
			if file.State != api.FileGenerated {
				next = "another config wrote it, and it stays as it is because somebody changed it"
			}
			add(span{next, t.busy})
		}
		add(fileState(t, file.File))
		if file.Error != "" {
			add(span{file.Error, t.bad})
		}
		reason := why(service, file.Target)
		switch {
		case reason == "" || file.Error != "":
		case slices.Contains(service.Outdated, file.Target):
			add(span{"a restart writes it again", t.busy})
		default:
			add(span{"written for " + service.StartedBy.Name + ", which started the service", t.busy})
		}
		for _, v := range file.Values {
			rows.names = min(max(rows.names, len(v.Name)+2), rows.width/3)
		}
		for _, v := range file.Values {
			if v.Running != nil && *v.Running == v.Value {
				rows.variable(v, "")
			} else {
				rows.variable(v, reason)
			}
		}
		for _, line := range rows.lines {
			lines = append(lines, "  "+line)
		}
	}
	return lines
}

// fileState says what became of a file, and what git does with it. Values that
// can end up in a commit stand out.
func fileState(t theme, file api.File) span {
	words := []string{map[api.FileState]string{
		api.FileUntouched: "nothing from LazyDev is in it now",
		api.FileGenerated: "written by LazyDev",
		api.FileEdited:    "written by LazyDev, and changed by somebody since",
		api.FileDeleted:   "removed by somebody since LazyDev wrote it",
	}[file.State]}
	if words[0] == "" {
		words[0] = string(file.State) // from a newer daemon
	}
	style := t.muted
	switch file.Git {
	case api.GitTracked:
		words, style = append(words, "git tracks it"), t.busy
	case api.GitUntracked:
		words, style = append(words, "git does not ignore it"), t.busy
	case api.GitIgnored:
		words = append(words, "git ignores it")
	case api.GitHidden:
		words = append(words, "git does not look at its changes")
	}
	if file.State == api.FileUntouched {
		style = t.muted
	}
	return span{strings.Join(words, ", "), style}
}
