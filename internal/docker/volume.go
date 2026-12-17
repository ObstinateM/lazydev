package docker

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
)

// Volume keeps a folder of a container.
type Volume struct {
	Name, Path string
	// ID tells this volume from the others that had or will have its name. It is
	// given once, at the creation. The date of Docker would not do: it has no
	// fraction of a second. A volume of an earlier version of LazyDev has "".
	ID string
}

// Volumes tells which volumes of an owner exist, and gives an ID to the
// missing ones, for CreateVolumes. It fails when one of them belongs to
// somebody else.
func (d *Docker) Volumes(ctx context.Context, owner Owner, volumes []Volume) (existing, missing []Volume, err error) {
	if existing, err = d.existing(ctx, owner, volumes); err != nil {
		return nil, nil, err
	}
	for _, volume := range volumes {
		if !slices.ContainsFunc(existing, func(other Volume) bool { return other.Name == volume.Name }) {
			volume.ID = rand.Text()
			missing = append(missing, volume)
		}
	}
	return existing, missing, nil
}

// CreateVolumes creates the missing volumes of an owner.
func (d *Docker) CreateVolumes(ctx context.Context, owner Owner, missing []Volume) error {
	if len(missing) == 0 {
		return nil
	}
	for _, volume := range missing {
		args := append([]string{"volume", "create", "--label", labelPath + "=" + volume.Path, "--label", labelID + "=" + volume.ID}, owner.labels()...)
		if _, err := d.run(ctx, d.limit, "", append(args, volume.Name)...); err != nil {
			return err
		}
	}
	// Docker says nothing when the volume appeared in the meantime, with other
	// labels.
	created, err := d.existing(ctx, owner, missing)
	if err != nil {
		return err
	}
	for _, volume := range missing {
		if !slices.Contains(created, volume) {
			return notOurs("volume", volume.Name)
		}
	}
	return nil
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
	output, err := d.run(ctx, d.limit, "", "volume", "ls", "--filter", "name="+owner.Container(), "--format", `{{.Name}}{{"\t"}}{{.Label "`+labelID+`"}}`+columns)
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
		volume := volumes[i]
		volume.ID = row[1]
		found = append(found, volume)
	}
	return found, nil
}

// Kept is a volume of a database, as the labels of its owner describe it.
type Kept struct {
	Name string
	// Service is the id of the service, and Label the name that a person knows.
	Service, Label string
	// Path is the folder of the container that it keeps.
	Path string
}

// KeptVolumes lists the volumes that the daemon of a home created, whatever the
// workspace. It changes nothing.
func (d *Docker) KeptVolumes(ctx context.Context, home string) ([]Kept, error) {
	format := `{{.Name}}{{"\t"}}{{.Label "` + labelName + `"}}{{"\t"}}{{.Label "` + labelPath + `"}}` + columns
	output, err := d.run(ctx, d.limit, "", "volume", "ls", "--filter", "label="+labelHome+"="+home, "--format", format)
	if err != nil {
		return nil, err
	}
	owner := Owner{Home: home}
	var all []Kept
	for _, row := range rows(output) {
		if len(row) != 5 {
			continue
		}
		owner.Service = row[4]
		if !owner.owns(row) {
			continue
		}
		all = append(all, Kept{Name: row[0], Label: row[1], Path: row[2], Service: row[4]})
	}
	slices.SortFunc(all, func(a, b Kept) int { return strings.Compare(a.Label+"\x00"+a.Name, b.Label+"\x00"+b.Name) })
	return all, nil
}
