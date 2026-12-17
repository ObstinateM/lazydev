package api

import (
	"fmt"
	"net/url"
	"strconv"
)

// LogMatchesNear is how many lines a LogMatches has at most on each side of
// LogSearch.Near.
const LogMatchesNear = 500

// LogSearch looks for a text in all the logs that are kept. It travels in the
// URL of a GET request.
type LogSearch struct {
	// Services are names. Without any, the search is in all the services.
	Services []string
	// Text is not a pattern. Only one with a capital letter has to match the
	// case. Colours do not count.
	Text string
	// Near is a place between two lines, as the Seq of the line after it. The
	// answer tells where the matches are around it.
	Near uint64
}

// LogMatches is the answer to a LogSearch.
type LogMatches struct {
	// Total is how many times the text is in the logs, and Before how many of
	// these are in front of the first of Lines.
	Total  int `json:"total"`
	Before int `json:"before"`
	// Lines are the nearest lines that have the text, the oldest first.
	Lines []LogMatch `json:"lines"`
}

// LogMatch is a line that has the text, Count times.
type LogMatch struct {
	Seq   uint64 `json:"seq"`
	Count int    `json:"count"`
}

// Values is the form of the search in a URL.
func (s LogSearch) Values() url.Values {
	values := url.Values{"text": {s.Text}, "near": {strconv.FormatUint(s.Near, 10)}}
	for _, service := range s.Services {
		values.Add("service", service)
	}
	return values
}

// ParseLogSearch reads what Values wrote.
func ParseLogSearch(values url.Values) (LogSearch, error) {
	s := LogSearch{Services: values["service"], Text: values.Get("text")}
	if s.Text == "" {
		return s, &Error{Code: CodeBadRequest, Message: "a search needs a text"}
	}
	if near := values.Get("near"); near != "" {
		var err error
		if s.Near, err = strconv.ParseUint(near, 10, 64); err != nil {
			return s, &Error{Code: CodeBadRequest, Message: fmt.Sprintf("invalid near %q: %v", near, err)}
		}
	}
	return s, nil
}
