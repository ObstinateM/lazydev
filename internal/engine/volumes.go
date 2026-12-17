package engine

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/docker"
)

// Volumes lists the volumes that keep the data of databases, with the file
// that defines each database. The data of a workspace whose file is gone stays
// until a person removes it, so this is how they find it.
func (e *Engine) Volumes(ctx context.Context, env api.Environment) ([]api.Volume, error) {
	d, err := docker.Connect(ctx, env, e.dockerLimit)
	if err != nil {
		return nil, err
	}
	kept, err := d.KeptVolumes(ctx, e.home)
	if err != nil {
		return nil, err
	}
	files := map[string]string{}
	e.mu.Lock()
	for _, o := range e.opened {
		for _, service := range o.definition.Services {
			files[service.ID] = service.File
		}
		for _, service := range o.removed {
			files[service.ID] = service.File
		}
	}
	e.mu.Unlock()
	all := []api.Volume{}
	for _, volume := range kept {
		file, ok := files[volume.Service]
		if !ok {
			// The id of a service begins with the one of its workspace file.
			workspace, _, _ := strings.Cut(volume.Service, ".")
			file, _ = e.known.File(workspace)
		}
		_, err := os.Stat(file)
		all = append(all, api.Volume{
			Name: volume.Name, Service: volume.Label, Path: volume.Path, File: file,
			Gone: file != "" && errors.Is(err, fs.ErrNotExist),
		})
	}
	return all, nil
}
