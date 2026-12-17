package api

// VolumesRequest asks for the volumes that keep the data of databases. Env is
// the environment of the client, which chooses the Docker engine.
type VolumesRequest struct {
	Env Environment `json:"env,omitempty"`
}

// Volume is a Docker volume that keeps a folder of a database. LazyDev never
// removes one by itself: "lazydev db reset" does, or a person.
type Volume struct {
	Name string `json:"name"`
	// Service is the database, as workspace/service.
	Service string `json:"service"`
	// Path is the folder of the container that it keeps.
	Path string `json:"path"`
	// File is the workspace file that defines the database, or "" when LazyDev
	// does not know it any more.
	File string `json:"file"`
	// Gone tells that this file does not exist any more.
	Gone bool `json:"gone"`
}
