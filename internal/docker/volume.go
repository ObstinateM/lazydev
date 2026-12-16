package docker

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// Volume keeps a folder of a container.
type Volume struct{ Name, Path string }

// CreateVolumes makes sure that the volumes of an owner exist. created is true
// when none did, so that the data is new.
func (d *Docker) CreateVolumes(ctx context.Context, owner Owner, volumes []Volume) (created bool, err error) {
	existing, err := d.existing(ctx, owner, volumes)
	if err != nil || len(existing) == len(volumes) {
		return false, err
	}
	for _, volume := range volumes {
		if slices.Contains(existing, volume) {
			continue
		}
		args := append([]string{"volume", "create", "--label", labelPath + "=" + volume.Path}, owner.labels()...)
		if _, err := d.run(ctx, d.limit, "", append(args, volume.Name)...); err != nil {
			return false, err
		}
	}
	// Docker says nothing when the volume appeared in the meantime, with other
	// labels.
	_, err = d.existing(ctx, owner, volumes)
	return len(existing) == 0, err
}

// RemoveVolumes destroys the data of an owner for good. It removes all of the
// volumes or, when one of them is not free, none.
func (d *Docker) RemoveVolumes(ctx context.Context, owner Owner, volumes []Volume) error {
	existing, err := d.existing(ctx, owner, volumes)
	if err != nil {
		return err
	}
	for _, volume := range existing {
		users, err := d.run(ctx, d.limit, "", "ps", "--all", "--filter", "volume="+volume.Name, "--format", "{{.Names}}")
		if err != nil {
			return err
		}
		if users != "" {
			return fmt.Errorf("the volume %s is used by another container: %s", volume.Name, strings.Join(strings.Fields(users), ", "))
		}
	}
	for _, volume := range existing {
		if _, err := d.run(ctx, slow*d.limit, "", "volume", "rm", volume.Name); err != nil {
			return err
		}
	}
	return nil
}

// existing returns the volumes that are there. It fails when one of them
// belongs to somebody else.
func (d *Docker) existing(ctx context.Context, owner Owner, volumes []Volume) ([]Volume, error) {
	if len(volumes) == 0 {
		return nil, nil
	}
	output, err := d.run(ctx, d.limit, "", "volume", "ls", "--filter", "name="+owner.Container(), "--format", "{{.Name}}"+columns)
	if err != nil {
		return nil, err
	}
	var found []Volume
	for _, row := range rows(output) {
		i := slices.IndexFunc(volumes, func(v Volume) bool { return v.Name == row[0] })
		if i < 0 {
			continue
		}
		if !owner.owns(row) {
			return nil, notOurs("volume", row[0])
		}
		found = append(found, volumes[i])
	}
	return found, nil
}
