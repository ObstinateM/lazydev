package cli

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// complete teaches the shells the names of the workspace: services, modes,
// configs and presets. A completion reads the workspace file itself, and never
// starts the daemon: a shell waits for the answer at each tab.
func (a *app) complete(root *cobra.Command) {
	on := func(path string, f cobra.CompletionFunc) {
		if command, _, err := root.Find(strings.Fields(path)); err == nil && command != root {
			command.ValidArgsFunction = f
		}
	}
	all := func(*workspace.Service) bool { return true }
	// Most commands take no file, so a shell offers none, unless one is set below.
	var quiet func(*cobra.Command)
	quiet = func(command *cobra.Command) {
		command.ValidArgsFunction = cobra.NoFileCompletions
		for _, child := range command.Commands() {
			quiet(child)
		}
	}
	quiet(root)
	on("validate", func(_ *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return []string{"yaml", "yml"}, cobra.ShellCompDirectiveFilterFileExt
	})
	on("render", a.offer(func(ws *workspace.Workspace, args []string) []string {
		if len(args) > 0 {
			return nil
		}
		return serviceNames(ws, all)
	}))
	for _, path := range []string{"up", "down", "restart", "status", "logs", "files"} {
		on(path, a.offer(func(ws *workspace.Workspace, args []string) []string {
			return slices.DeleteFunc(serviceNames(ws, all), func(name string) bool { return slices.Contains(args, name) })
		}))
	}
	on("mode", a.offer(func(ws *workspace.Workspace, args []string) []string {
		switch len(args) {
		case 0:
			return serviceNames(ws, all)
		case 1:
			return modes(ws.Service(args[0]))
		}
		return nil
	}))
	on("config", a.offer(func(ws *workspace.Workspace, args []string) []string {
		switch len(args) {
		case 0:
			return serviceNames(ws, func(s *workspace.Service) bool { return len(s.Configs) > 1 })
		case 1:
			return configs(ws.Service(args[0]))
		}
		return nil
	}))
	presets := a.offer(func(ws *workspace.Workspace, args []string) []string {
		if len(args) > 0 {
			return nil
		}
		var names []string
		for _, preset := range ws.Presets {
			names = append(names, preset.Name)
		}
		return names
	})
	on("preset", presets)
	if up, _, err := root.Find([]string{"up"}); err == nil && up.Flags().Lookup("preset") != nil {
		_ = up.RegisterFlagCompletionFunc("preset", presets)
	}
	databases := a.offer(func(ws *workspace.Workspace, args []string) []string {
		if len(args) > 0 {
			return nil
		}
		return serviceNames(ws, func(s *workspace.Service) bool { return s.IsImage() })
	})
	on("db reset", databases)
	on("db seed", databases)
	on("files restore", a.offer(func(ws *workspace.Workspace, args []string) []string {
		switch len(args) {
		case 0:
			return serviceNames(ws, func(s *workspace.Service) bool { return len(targets(s)) > 0 })
		case 1:
			return targets(ws.Service(args[0]))
		}
		return nil
	}))
	if logs, _, err := root.Find([]string{"logs"}); err == nil {
		_ = logs.RegisterFlagCompletionFunc("tail", cobra.FixedCompletions([]string{"all"}, cobra.ShellCompDirectiveNoFileComp))
		for _, name := range []string{"grep", "since"} {
			if logs.Flags().Lookup(name) != nil {
				_ = logs.RegisterFlagCompletionFunc(name, cobra.NoFileCompletions)
			}
		}
	}
	_ = root.MarkPersistentFlagFilename("file", "yaml", "yml")
	_ = root.RegisterFlagCompletionFunc("workspace", func(*cobra.Command, []string, string) ([]cobra.Completion, cobra.ShellCompDirective) {
		return workspaceChoices(), cobra.ShellCompDirectiveNoFileComp
	})
}

// offer turns a function of the workspace into a completion. Without a
// workspace that can be read, there is nothing to offer.
func (a *app) offer(of func(ws *workspace.Workspace, args []string) []string) cobra.CompletionFunc {
	return func(_ *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
		ws := a.workspaceFile()
		if ws == nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return of(ws, args), cobra.ShellCompDirectiveNoFileComp
	}
}

// workspaceFile reads the workspace that the command would use, without the
// daemon: the one of -f, of -w, or of the folder.
func (a *app) workspaceFile() *workspace.Workspace {
	dir, err := os.Getwd()
	if err != nil {
		return nil
	}
	var path string
	if a.name != "" {
		path = fileNamed(a.name)
	} else if path, err = workspace.Find(workspace.Query{Dir: dir, File: a.file}); err != nil {
		return nil
	}
	if path == "" {
		return nil
	}
	ws, err := workspace.Load(path)
	if err != nil {
		return nil
	}
	return ws
}

// fileNamed finds the file of a workspace name: a personal one, or one of the
// list of a daemon that runs already.
func fileNamed(name string) string {
	for _, path := range personalFiles() {
		if baseName(path) == name {
			return path
		}
	}
	for _, ws := range listed() {
		if ws.Name == name && !ws.Missing {
			return ws.File
		}
	}
	return ""
}

// workspaceChoices are the names that -w takes.
func workspaceChoices() []string {
	var names []string
	for _, path := range personalFiles() {
		names = append(names, baseName(path))
	}
	for _, ws := range listed() {
		if !ws.Missing {
			names = append(names, ws.Name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

func personalFiles() []string {
	dir, err := home.ConfigDir()
	if err != nil {
		return nil
	}
	return workspace.Files(dir)
}

func baseName(path string) string { return strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)) }

// listed is the list of a daemon that runs, or nothing. It never starts one.
func listed() []api.Workspace {
	h, err := home.Resolve()
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	all, _ := client.New(h).Workspaces(ctx)
	return all
}

func serviceNames(ws *workspace.Workspace, keep func(*workspace.Service) bool) []string {
	var names []string
	for _, service := range ws.Services {
		if keep(service) {
			names = append(names, service.Name)
		}
	}
	return names
}

// modes have the address of each remote as their description.
func modes(service *workspace.Service) []string {
	if service == nil {
		return nil
	}
	names := []string{"local\ton this machine", "off\tnowhere"}
	for _, remote := range service.Remotes {
		names = append(names, remote.Name+"\t"+remote.Address.URL)
	}
	return names
}

func configs(service *workspace.Service) []string {
	if service == nil {
		return nil
	}
	var names []string
	for _, config := range service.Configs {
		names = append(names, config.Name)
	}
	return names
}

// targets are those of every config of the service.
func targets(service *workspace.Service) []string {
	if service == nil {
		return nil
	}
	var all []string
	for _, config := range service.Configs {
		for _, file := range config.Service.Files {
			if !slices.Contains(all, file.Target.Value) {
				all = append(all, file.Target.Value)
			}
		}
	}
	return all
}
