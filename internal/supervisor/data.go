package supervisor

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ObstinateM/lazydev/internal/docker"
)

// volumeState is what LazyDev knows of the content of one volume. Nothing
// known means that the data may matter.
type volumeState string

const (
	// volumeNew: LazyDev created the volume, and has only opened it to a seed
	// since.
	volumeNew volumeState = "new"
	// volumeSeeded: a seed succeeded on it.
	volumeSeeded volumeState = "seeded"
	// volumeKept: its data was there without a seed, and the user was told.
	volumeKept volumeState = "kept"
)

// volumeRecord is the file that remembers the state of a volume. Docker cannot:
// the labels of a volume never change after its creation.
type volumeRecord struct {
	// ID is the one of the volume. The same name with another id is another
	// volume, of which nothing is known.
	ID    string      `json:"id"`
	State volumeState `json:"state"`
}

// volumeRecords is a folder with one file per volume.
type volumeRecords struct{ dir string }

func (r volumeRecords) path(volume docker.Volume) string {
	return filepath.Join(r.dir, volume.Name+recordExtension)
}

// state returns "" when nothing is known for sure, which is not an error.
func (r volumeRecords) state(volume docker.Volume) volumeState {
	var rec volumeRecord
	data, err := os.ReadFile(r.path(volume))
	if err != nil || json.Unmarshal(data, &rec) != nil || rec.ID != volume.ID {
		return ""
	}
	return rec.State
}

// save returns once the disk has the new state, or nothing with "". Data
// written after that must never be taken for new, even after a power cut.
func (r volumeRecords) save(volume docker.Volume, state volumeState) error {
	if r.state(volume) == state {
		return nil
	}
	path := r.path(volume)
	if state == "" {
		if err := os.Remove(path); err != nil {
			return err
		}
		return flush(r.dir)
	}
	content, err := json.MarshalIndent(volumeRecord{volume.ID, state}, "", "  ")
	if err != nil {
		return err
	}
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, append(content, '\n'), 0o600); err != nil {
		return err
	}
	if err := flush(temporary); err != nil {
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		return err
	}
	return flush(r.dir)
}

// forget cleans up after a volume that is gone. Its record already means
// nothing, so a failure does not matter.
func (r volumeRecords) forget(volume docker.Volume) { _ = os.Remove(r.path(volume)) }

// flush waits until a file, or the list of the files of a folder, is on disk.
func flush(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}

// data is what the containers of a service keep.
type data struct {
	volumes []docker.Volume
	// due is true when the seed has to run before anybody else gets the data.
	due bool
	// seed is what the status says of it.
	seed SeedStatus
}

// openData makes sure that the volumes of a service exist, and decides whether
// its seed runs.
//
// It only does on new data: LazyDev created each of the volumes, now or at an
// earlier start, and opened them for nothing but a seed since. A volume stops
// being new before the service opens for any other reason, and for good. So a
// doubt ends with a seed that does not run, and the one who knows can run it
// by hand.
func (s *Supervisor) openData(ctx context.Context, d *docker.Docker, owner docker.Owner, spec Spec) (data, error) {
	existing, missing, err := d.Volumes(ctx, owner, owner.Volumes(spec.Image.Data))
	if err != nil {
		return data{}, err
	}
	result := data{volumes: append(existing, missing...), seed: SeedStatus{Known: true}}
	isNew, seeded, kept, doubt := true, false, len(missing) == 0, false
	for _, volume := range existing {
		state := s.volumes.state(volume)
		isNew = isNew && state == volumeNew
		seeded = seeded || state == volumeSeeded
		kept = kept && state == volumeKept
	}
	switch seed := spec.Seed; {
	case seeded: // the part that was seeded matters, whatever became of the rest
		result.seed.Done = true
	case seed == nil: // it may come in the file before the next start
		result.seed.Skipped, result.seed.Untold = "it was not in the file when the database started", true
	case !isNew:
		doubt = true
		result.seed.Skipped, result.seed.Untold = "LazyDev cannot be sure that its data is new", !kept
	case seed.Skipped != "":
		result.seed.Skipped, result.seed.Untold = seed.Skipped, true
	case seed.Problem != "":
		return data{}, fmt.Errorf("the seed cannot run: %s", seed.Problem)
	default:
		result.due = true
	}

	// The records come before the volumes. A crash in between leaves a record
	// that means nothing. The other way round, it would leave a volume that is
	// new and that nobody knows.
	for _, volume := range result.volumes {
		state := s.volumes.state(volume)
		switch {
		case result.due:
			state = volumeNew
		case doubt:
			state = volumeKept
		case state == volumeNew:
			state = ""
		}
		if err := s.volumes.save(volume, state); err != nil {
			return data{}, fmt.Errorf("cannot remember the state of the data: %w", err)
		}
	}
	if err := d.CreateVolumes(ctx, owner, missing); err != nil {
		return data{}, err
	}
	if len(missing) > 0 {
		s.options.Log.Info("data volumes created", "service", spec.Label, "count", len(missing))
	}
	return result, nil
}
