package process

import (
	"io"
	"os"
	"sync"
)

// outputs are the pipes between a command and those who read what it prints.
// They are pipes and not a terminal, which would mix the two outputs, cut the
// lines at some width, and make programs ask questions, clear the screen or
// open a pager.
type outputs struct {
	// stdout and stderr belong to the command. They may be the same.
	stdout, stderr *os.File
	readers        []*os.File
	receivers      []io.Writer
}

func openOutputs(spec Spec) (*outputs, error) {
	o := &outputs{}
	add := func(receiver io.Writer) (*os.File, error) {
		reader, writer, err := os.Pipe()
		if err == nil {
			o.readers, o.receivers = append(o.readers, reader), append(o.receivers, receiver)
		}
		return writer, err
	}
	var err error
	if o.stdout, err = add(spec.Output); err != nil {
		return nil, err
	}
	o.stderr = o.stdout
	if spec.Errors != nil {
		if o.stderr, err = add(spec.Errors); err != nil {
			o.stdout.Close()
			o.closeReaders()
			return nil, err
		}
	}
	return o, nil
}

// copy hands over what the command prints. The result is closed once all of it
// was read.
func (o *outputs) copy() <-chan struct{} {
	var all sync.WaitGroup
	for i, reader := range o.readers {
		all.Go(func() { _, _ = io.Copy(o.receivers[i], reader) })
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		all.Wait()
	}()
	return done
}

func (o *outputs) closeWriters() {
	o.stdout.Close()
	if o.stderr != o.stdout {
		o.stderr.Close()
	}
}

func (o *outputs) closeReaders() {
	for _, reader := range o.readers {
		reader.Close()
	}
}
