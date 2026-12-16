package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"

	"github.com/ObstinateM/lazydev/internal/api"
)

// Logs returns one page of what services printed.
func (c *Client) Logs(ctx context.Context, id string, query api.LogQuery) (api.LogPage, error) {
	return call[api.LogPage](ctx, c, http.MethodGet, logsPath(id, "", query), nil)
}

// LogStream is a stream of pages.
type LogStream struct {
	body  io.ReadCloser
	pages *json.Decoder
}

// FollowLogs starts with the page that Logs would return, then gives what comes
// after it. The stream lives until Close, the end of the context or the end of
// the daemon.
func (c *Client) FollowLogs(ctx context.Context, id string, query api.LogQuery) (*LogStream, error) {
	response, err := c.send(ctx, http.MethodGet, logsPath(id, "/follow", query), nil)
	if err != nil {
		return nil, err
	}
	return &LogStream{body: response.Body, pages: json.NewDecoder(response.Body)}, nil
}

// Next waits for the next page. It returns io.EOF when the daemon ended the
// stream properly.
func (s *LogStream) Next() (api.LogPage, error) {
	var page api.LogPage
	err := s.pages.Decode(&page)
	return page, err
}

// Close ends the stream, and a Next that waits.
func (s *LogStream) Close() error { return s.body.Close() }

func logsPath(id, action string, query api.LogQuery) string {
	return "/v1/workspaces/" + url.PathEscape(id) + "/logs" + action + "?" + query.Values().Encode()
}
