// Package output keeps what the services print.
package output

import (
	"io"
	"os"
	"path/filepath"
)

// Store gives each run of a service a place to write to. Services are named by
// their id, which is safe as a file name.
type Store interface {
	// Open starts a new run. The daemon closes the writer at the end of it.
	Open(service string) (io.WriteCloser, error)
}

// Files keeps the last run of each service in one file, without any limit.
type Files struct{ Dir string }

func (f Files) Open(service string) (io.WriteCloser, error) {
	return os.OpenFile(filepath.Join(f.Dir, service+".log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
}
