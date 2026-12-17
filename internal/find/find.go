// Package find looks for a text in a line of the logs. The daemon counts the
// matches with it, and the terminal UI shows the same ones.
package find

import (
	"bytes"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Text is what to look for. As in LazyGit it is not a pattern, and only a text
// with a capital letter has to match the case.
//
// It is not safe for concurrent use, because it keeps its buffers.
type Text struct {
	wanted []byte
	fold   bool
	// plain is the line without its colours, and in small letters when the case
	// does not matter. places has where each byte of it comes from.
	plain  []byte
	places []int
}

// New returns a text to look for, which must not be empty.
func New(text string) *Text {
	return &Text{wanted: []byte(text), fold: !strings.ContainsFunc(text, unicode.IsUpper)}
}

// Count returns how many times the text is in a line. Colours do not count,
// and a match can go across them.
func (t *Text) Count(line []byte) int {
	if !t.fold && bytes.IndexByte(line, escape) < 0 {
		return bytes.Count(line, t.wanted)
	}
	t.read(line, false)
	return bytes.Count(t.plain, t.wanted)
}

// Match is the part of a line from Start up to End, in bytes. It may have
// colour sequences inside.
type Match struct{ Start, End int }

// All returns the matches of a line, as many as Count says.
func (t *Text) All(line string) []Match {
	t.read([]byte(line), true)
	var all []Match
	for at := 0; ; {
		next := bytes.Index(t.plain[at:], t.wanted)
		if next < 0 {
			return all
		}
		start, end := at+next, at+next+len(t.wanted)
		all = append(all, Match{t.places[start], t.places[end-1] + 1})
		// The last character may have several bytes.
		for last := &all[len(all)-1].End; *last < len(line) && !utf8.RuneStart(line[*last]); {
			*last++
		}
		at = end
	}
}

const escape = '\x1b'

// read fills the buffers with a line.
func (t *Text) read(line []byte, places bool) {
	t.plain, t.places = t.plain[:0], t.places[:0]
	for i := 0; i < len(line); {
		b, size := line[i], 1
		switch {
		case b == escape:
			// Only colour sequences are in the logs, see api.LogLine.
			end := bytes.IndexByte(line[i:], 'm')
			if end < 0 {
				return
			}
			i += end + 1
			continue
		case b < utf8.RuneSelf:
			if t.fold && b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			t.plain = append(t.plain, b)
		default:
			var r rune
			if r, size = utf8.DecodeRune(line[i:]); t.fold {
				r = unicode.ToLower(r)
			}
			t.plain = utf8.AppendRune(t.plain, r)
		}
		for places && len(t.places) < len(t.plain) {
			t.places = append(t.places, i)
		}
		i += size
	}
}
