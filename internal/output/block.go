package output

import (
	"bytes"
	"io"
	"os"
)

// blockSize is how much of a file is read at once.
const blockSize = 64 << 10

// block is a part of a file made of whole records.
type block struct {
	// start is the place of the first byte in the file.
	start   int64
	content []byte
	lines   []Line
}

func (b *block) end() int64 { return b.start + int64(len(b.content)) }

// parse fills lines with the records that keep accepts. It knows them by what a
// search needs, because the rest costs more to read.
func (b *block) parse(keep func(seq uint64, date int64) bool) {
	b.each(func(_ int64, record []byte) bool {
		if seq, date, _, ok := parseHead(record); !ok || !keep(seq, date) {
			return true
		}
		if line, ok := parse(record); ok {
			b.lines = append(b.lines, line)
		}
		return true
	})
}

// each gives the records with their place in the file, until it gets false.
func (b *block) each(visit func(at int64, record []byte) bool) {
	at := b.start
	for rest := b.content; len(rest) > 0; {
		record, after, _ := bytes.Cut(rest, []byte("\n"))
		if !visit(at, record) {
			return
		}
		at += int64(len(record)) + 1
		rest = after
	}
}

// blockBefore reads the records that end at a place, or before it when a torn
// one is there. Only the first block of a file can be empty.
func blockBefore(file *os.File, end int64) (block, error) {
	return readBlock(file, end, everything)
}

func everything(uint64, int64) bool { return true }

func readBlock(file *os.File, end int64, keep func(uint64, int64) bool) (block, error) {
	for size := int64(blockSize); ; size *= 2 {
		start := max(0, end-size)
		content, err := readAt(file, start, end)
		if err != nil {
			return block{}, err
		}
		if start > 0 {
			// The first record began before this block.
			_, rest, _ := bytes.Cut(content, []byte("\n"))
			start, content = end-int64(len(rest)), rest
		}
		last := bytes.LastIndexByte(content, '\n') + 1
		if last == 0 && start > 0 {
			continue // one long record
		}
		b := block{start: start, content: content[:last]}
		b.parse(keep)
		return b, nil
	}
}

// blockAfter reads the records that start at a place, which must be the start
// of one. The block is empty at the end of the file.
func blockAfter(file *os.File, start, size int64, keep func(uint64, int64) bool) (block, error) {
	for length := int64(blockSize); ; length *= 2 {
		end := min(size, start+length)
		content, err := readAt(file, start, end)
		if err != nil {
			return block{}, err
		}
		last := bytes.LastIndexByte(content, '\n') + 1
		if last == 0 && end < size {
			continue
		}
		b := block{start: start, content: content[:last]}
		b.parse(keep)
		return b, nil
	}
}

func readAt(file *os.File, start, end int64) ([]byte, error) {
	content := make([]byte, end-start)
	length, err := file.ReadAt(content, start)
	if err == io.EOF {
		err = nil // somebody made the file shorter
	}
	return content[:length], err
}

// search returns the place of the first record that is not below. The records
// below come first in a file.
func search(file *os.File, size int64, below func(seq uint64, date int64) bool) (int64, error) {
	// All the records that start before low are below.
	low, high := int64(0), size
	for high-low > blockSize {
		middle := (low + high) / 2
		content, err := readAt(file, middle, min(size, middle+blockSize/2))
		if err != nil {
			return 0, err
		}
		_, rest, _ := bytes.Cut(content, []byte("\n"))
		record, _, whole := bytes.Cut(rest, []byte("\n"))
		seq, date, _, ok := parseHead(record)
		if !whole || !ok || !below(seq, date) {
			high = middle
			continue
		}
		low = middle + int64(len(content)-len(rest))
	}
	for low < size {
		b, err := blockAfter(file, low, size, nothing)
		if err != nil || len(b.content) == 0 {
			return low, err
		}
		found := int64(-1)
		b.each(func(at int64, record []byte) bool {
			if seq, date, _, ok := parseHead(record); ok && !below(seq, date) {
				found = at
			}
			return found < 0
		})
		if found >= 0 {
			return found, nil
		}
		low = b.end()
	}
	return low, nil
}

func nothing(uint64, int64) bool { return false }
