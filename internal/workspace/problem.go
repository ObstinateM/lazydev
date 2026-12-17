package workspace

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ErrNotFound is returned when no workspace file matches.
var ErrNotFound = errors.New("workspace not found")

// Pos is a place in a workspace file. Lines and columns start at 1.
type Pos struct {
	File   string
	Line   int
	Column int
}

func (p Pos) String() string { return fmt.Sprintf("%s:%d:%d", p.File, p.Line, p.Column) }

// compare orders two places of the same file.
func (p Pos) compare(other Pos) int {
	return cmp.Or(cmp.Compare(p.Line, other.Line), cmp.Compare(p.Column, other.Column))
}

// Problem is one mistake in a workspace file.
type Problem struct {
	Pos     Pos
	Message string
	// Suggestion is the name that was probably meant, or "".
	Suggestion string
	// Route has the places that include the file, the nearest first. It is empty
	// for the file that was asked for.
	Route []Pos
}

func (p Problem) String() string {
	text := p.Pos.String() + ": " + p.Message
	if p.Suggestion != "" {
		text += fmt.Sprintf(". Did you mean %q?", p.Suggestion)
	}
	return text
}

// Problems is the error returned for a file that was found but refused. It
// holds every mistake, file by file and in the order of each one.
type Problems []Problem

// Error has one line for each problem. The route to a file comes once, after the
// last problem of that file.
func (p Problems) Error() string {
	var lines []string
	for i, problem := range p {
		lines = append(lines, problem.String())
		if i+1 < len(p) && p[i+1].Pos.File == problem.Pos.File {
			continue
		}
		for _, include := range problem.Route {
			lines = append(lines, "  included by "+include.String())
		}
	}
	return strings.Join(lines, "\n")
}

// sort is for the problems of one file and of its local file, which comes last.
func (p Problems) sort(file string) {
	rank := func(problem Problem) int {
		if problem.Pos.File == file {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(p, func(a, b Problem) int { return cmp.Or(rank(a)-rank(b), a.Pos.compare(b.Pos)) })
}

// notFoundError keeps its own message and still matches ErrNotFound.
type notFoundError string

func (e notFoundError) Error() string        { return string(e) }
func (e notFoundError) Is(target error) bool { return target == ErrNotFound }
