package daemon

import (
	"io"
	"os"
	"sync"
)

// LogLimit is the size of the log of the daemon, in bytes. What it had before
// moves to a second file of the same size, with ".1" at the end of its name.
const LogLimit = 1 << 20

// LimitLog returns a writer that keeps the log of the daemon under LogLimit.
// An output that is not the file at this path, such as a terminal, is returned
// unchanged.
func LimitLog(output io.Writer, path string) io.Writer {
	opened, ok := output.(*os.File)
	if !ok {
		return output
	}
	mine, err := opened.Stat()
	if err != nil {
		return output
	}
	if there, err := os.Stat(path); err != nil || !os.SameFile(mine, there) {
		return output
	}
	return &logFile{file: opened, path: path}
}

// logFile is emptied in place and never renamed, because it is also the
// standard error of the daemon: what Go writes there when the daemon crashes
// must stay in the file that people look at. This works because the client
// opened it to append.
type logFile struct {
	mu   sync.Mutex
	file *os.File
	path string
}

func (l *logFile) Write(line []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if info, err := l.file.Stat(); err == nil && info.Size()+int64(len(line)) > LogLimit {
		// Without room for the copy, the limit matters more than the past.
		_ = l.keep(info.Size())
		_ = l.file.Truncate(0)
	}
	return l.file.Write(line)
}

// keep copies the end of the log next to it.
func (l *logFile) keep(size int64) error {
	from, err := os.Open(l.path)
	if err != nil {
		return err
	}
	defer from.Close()
	to, err := os.OpenFile(l.path+".1", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer to.Close()
	_, err = io.Copy(to, io.NewSectionReader(from, max(0, size-LogLimit), LogLimit))
	return err
}
