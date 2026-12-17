package workspace

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/ObstinateM/lazydev/internal/expand"
)

// ReadTemplate reads the template of a file of this service. Mistakes in it give
// a Problems error, whose places are in the template.
func (s *Service) ReadTemplate(path string) (expand.Text, error) {
	content, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return expand.Text{}, fmt.Errorf("the template %s does not exist", path)
	case err != nil:
		return expand.Text{}, fmt.Errorf("cannot read the template: %w", err)
	}
	source := string(content)
	var problems Problems
	mistake := func(offset int, message string) {
		before := source[:offset]
		start := strings.LastIndexByte(before, '\n') + 1
		problems = append(problems, Problem{Message: message, Pos: Pos{
			File: path, Line: strings.Count(before, "\n") + 1, Column: utf8.RuneCountInString(before[start:]) + 1,
		}})
	}
	check := func(from int, text expand.Text) {
		for _, r := range text.References() {
			if problem := s.scope.check(r); problem != "" {
				mistake(from+r.Offset, fmt.Sprintf("%s. For this exact text, write $%s", problem, r))
				problems[len(problems)-1].Suggestion = s.scope.meant(r)
			}
		}
	}
	// Each turn goes on after a mistake, so that a person sees all of them.
	var text expand.Text
	for from := 0; ; {
		var wrong *expand.Error
		text, err = expand.Parse(source[from:])
		if !errors.As(err, &wrong) {
			check(from, text)
			break
		}
		before, _ := expand.Parse(source[from : from+wrong.Offset])
		check(from, before)
		mistake(from+wrong.Offset, wrong.Message)
		from += wrong.Offset + len(expand.Open)
	}
	if len(problems) > 0 {
		return expand.Text{}, problems
	}
	return text, nil
}
