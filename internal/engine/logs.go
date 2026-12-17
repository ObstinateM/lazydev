package engine

import (
	"cmp"
	"context"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/find"
	"github.com/ObstinateM/lazydev/internal/output"
)

// Logs returns what services printed, whether they run or not.
func (e *Engine) Logs(id string, query api.LogQuery) (api.LogPage, error) {
	q, names, err := e.logQuery(id, query)
	if err != nil {
		return api.LogPage{}, err
	}
	page, err := e.output.Read(q)
	return publicPage(page, names), err
}

// FollowLogs sends pages until the context ends, or sends a last one once end
// is closed. See output.Store.Follow.
func (e *Engine) FollowLogs(
	ctx context.Context, end <-chan struct{}, id string, query api.LogQuery, send func(api.LogPage) error,
) error {
	q, names, err := e.logQuery(id, query)
	if err != nil {
		return err
	}
	return e.output.Follow(ctx, end, q, func(page output.Page) error { return send(publicPage(page, names)) })
}

// SearchLogs sends where a text is, then again when that changes, until the
// context or the daemon ends. See output.Store.FollowSearch.
func (e *Engine) SearchLogs(
	ctx context.Context, end <-chan struct{}, id string, search api.LogSearch, send func(api.LogMatches) error,
) error {
	q, _, err := e.logQuery(id, api.LogQuery{Services: search.Services})
	if err != nil {
		return err
	}
	return e.output.FollowSearch(ctx, end, output.Search{
		Services: q.Services, Text: search.Text, Started: api.LogStarted, Near: search.Near, Limit: api.LogMatchesNear,
	}, func(found output.Matches) error {
		lines := make([]api.LogMatch, len(found.Lines))
		for i, line := range found.Lines {
			lines[i] = api.LogMatch(line)
		}
		return send(api.LogMatches{Total: found.Total, Before: found.Before, Lines: lines})
	})
}

// logQuery also returns the name of each service, by id.
func (e *Engine) logQuery(id string, query api.LogQuery) (output.Query, map[string]string, error) {
	target, err := e.selection(id, query.Services, true)
	if err != nil {
		return output.Query{}, nil, err
	}
	q := output.Query{
		After: query.After, Before: query.Before, Since: query.Since,
		Limit: cmp.Or(query.Limit, api.DefaultLogLimit), First: query.First,
		Keep: filter(query),
	}
	names := map[string]string{}
	for _, service := range target.services {
		q.Services = append(q.Services, service.ID)
		names[service.ID] = service.Name
	}
	return q, names, nil
}

// filter keeps the lines that a query asks for, or is nil for all of them.
func filter(query api.LogQuery) func(output.Line) bool {
	if query.Grep == "" && query.Stream == "" {
		return nil
	}
	var text *find.Text
	if query.Grep != "" {
		text = find.New(query.Grep)
	}
	return func(line output.Line) bool {
		mark := line.Kind == output.Start || line.Kind == output.End
		if query.Stream != "" && line.Kind == output.Output {
			return false
		}
		if text == nil {
			return true
		}
		shown := line.Text
		if line.Kind == output.Start && shown == "" {
			shown = api.LogStarted
		}
		return (!mark || query.Stream == "") && text.Count([]byte(shown)) > 0
	}
}

func publicPage(page output.Page, names map[string]string) api.LogPage {
	translate := func(lines []output.Line) []api.LogLine {
		all := make([]api.LogLine, len(lines))
		for i, line := range lines {
			all[i] = publicLine(line)
			all[i].Service = names[line.Service]
		}
		return all
	}
	return api.LogPage{
		Lines: translate(page.Lines), Cursor: page.Cursor, More: page.More, Lost: page.Lost,
		Unfinished: translate(page.Unfinished),
	}
}

func publicLine(line output.Line) api.LogLine {
	public := api.LogLine{
		Seq: line.Seq, Time: line.Time, Run: line.Run, Source: cmp.Or(line.Source, api.LogSourceService),
		Type: api.LogOutput, Text: line.Text, Cut: line.Cut, Unfinished: line.Seq == 0,
	}
	switch line.Kind {
	case output.Output:
		public.Stream = "stdout"
	case output.Errors:
		public.Stream = "stderr"
	case output.Start:
		public.Type = api.LogStart
	case output.End:
		public.Type = api.LogEnd
	}
	return public
}
