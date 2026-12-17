package api

import "strings"

// PresetState is the part of a workspace about its presets: named combinations
// of modes and configs. `lazydev preset --json` prints it alone.
type PresetState struct {
	// Preset is the one in force: the one that was chosen last, or else the
	// default one of the file. It is "" when there is none. One that left the file
	// since it was chosen is still there, see the warnings.
	Preset string `json:"preset"`
	// PresetModified tells that some mode or config is not what the preset says,
	// because of a later choice or of an edit of the file.
	PresetModified bool `json:"preset_modified"`
	// DefaultPreset is the one of the file, which applies when nobody chose.
	DefaultPreset string `json:"default_preset"`
	// DefaultChanges is what would change if every choice was forgotten.
	DefaultChanges []Change `json:"default_changes"`
	// Presets has all those that can be chosen.
	Presets []Preset `json:"presets"`
}

// Preset is a combination that can be chosen.
type Preset struct {
	Name string `json:"name"`
	// Changes is what it would change now.
	Changes []Change `json:"changes"`
}

// Change is what a choice does to one service. Those to which nothing happens
// are left out.
type Change struct {
	Service string `json:"service"`
	// FromMode and FromConfig are those of now, Mode and Config those of after.
	FromMode   string `json:"from_mode"`
	Mode       string `json:"mode"`
	FromConfig string `json:"from_config"`
	Config     string `json:"config"`
	// Stops tells that the service runs and would stop, because it leaves this
	// machine, or because nothing needs it any more when Unneeded is true.
	Stops    bool `json:"stops"`
	Unneeded bool `json:"unneeded"`
	// Starts tells that what runs would need the service, which does not run.
	Starts bool `json:"starts"`
	// Outdated names what changes for a service that runs, as in Service. Its own
	// mode and config may be the same, when the address of another service
	// changes.
	Outdated []string `json:"outdated"`
	// Restarts tells that the service would restart for it, and Updates that its
	// files would be written while it runs.
	Restarts bool `json:"restarts"`
	Updates  bool `json:"updates"`
	// Keeps names the part of Outdated that the service would keep until the user
	// restarts it.
	Keeps []string `json:"keeps"`
	// AlsoFor has the names of the other workspaces that use a service which
	// restarts: it does so for them too.
	AlsoFor []string `json:"also_for"`
	// Problem says why the service could not start again as it would be. It then
	// keeps what it has. It is "" otherwise.
	Problem string `json:"problem"`
	// StaysFor has the names of the other workspaces that use a service which
	// stays local for this reason. The new mode applies once it has stopped.
	StaysFor []string `json:"stays_for"`
	// RunsAs is the workspace that started the service with other choices than
	// the new ones, or "". These apply after a restart from here.
	RunsAs string `json:"runs_as"`
	// Skips is "task", or "seed" for the one of a database, when it would not run
	// any more at the next start, because it would use something remote. It is ""
	// otherwise. A seed only runs on new data, so this may change nothing.
	Skips string `json:"skips"`
}

// String says which mode and which config the service would get, for a person. It
// is "" when both stay.
func (c Change) String() string {
	var parts []string
	if c.Mode != c.FromMode {
		parts = append(parts, c.FromMode+" to "+c.Mode)
	}
	if c.Config != c.FromConfig {
		parts = append(parts, "config "+c.FromConfig+" to "+c.Config)
	}
	return strings.Join(parts, ", ")
}

// Effect says in a few words what happens to the service, for a person. It is ""
// when only its mode or its config changes.
func (c Change) Effect() string {
	switch {
	case c.Stops && c.Unneeded:
		return "stops, nothing needs it"
	case c.Stops:
		return "stops"
	case len(c.StaysFor) > 0:
		return "stays local for " + strings.Join(c.StaysFor, ", ")
	case c.Problem != "":
		return "cannot restart"
	case c.Restarts && len(c.AlsoFor) > 0:
		return "restarts, also for " + strings.Join(c.AlsoFor, ", ")
	case c.Restarts:
		return "restarts"
	case c.Starts:
		return "starts"
	case c.Updates && len(c.Keeps) > 0:
		return "new files, then needs a restart"
	case c.Updates:
		return "new files, no restart"
	case len(c.Keeps) > 0:
		return "needs a restart"
	case c.Unneeded:
		return "not needed any more"
	case c.RunsAs != "":
		return "runs as in " + c.RunsAs
	case c.Skips != "":
		return c.Skips + " skipped"
	}
	return ""
}

// PresetRequest chooses the modes and the configs of every service at once. The
// services that the preset does not mention return to their own defaults. The
// daemon remembers it for this workspace, and never writes it to the file.
type PresetRequest struct {
	// Preset is one of the workspace, or "" to forget every choice. The default
	// preset of the file applies then, if there is one.
	Preset string `json:"preset"`
	SwitchOptions
}

// UpRequest is an ActionRequest that may choose a preset first. When something
// is wrong with either of the two, nothing changes.
type UpRequest struct {
	ActionRequest
	Preset string `json:"preset,omitempty"`
}
