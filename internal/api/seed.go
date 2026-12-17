package api

// Seed is the command that fills a database when its data is new, and what
// became of it. It runs on this machine, like the command of a service.
type Seed struct {
	Command string `json:"command"`
	// Path is the absolute folder that the command runs in.
	Path string `json:"path"`
	// Done tells whether a seed succeeded on the data that the database runs
	// with. It is null when that is not known, because the database does not run.
	Done *bool `json:"done"`
	// Skipped says why the seed did not run by itself on data that has none, or
	// "".
	Skipped string `json:"skipped"`
	// Error says why the last seed of this run of the database failed, or "".
	Error string `json:"error"`
}

// SeedRequest runs the seed of one database by hand, while it runs. The answer
// comes at the end of the seed. A client that leaves earlier does not stop it.
type SeedRequest struct {
	Service string `json:"service"`
	// Env is the whole environment of the client, as in ActionRequest.
	Env Environment `json:"env,omitempty"`
	// Again allows a seed on data that already has one. Without it, the answer is
	// CodeAlreadySeeded.
	Again bool `json:"again,omitempty"`
}
