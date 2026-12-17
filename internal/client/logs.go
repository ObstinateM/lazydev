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

// Stream gives the answers of the daemon one by one.
type Stream[T any] struct {
	body    io.ReadCloser
	answers *json.Decoder
}

// LogStream is a stream of pages.
type LogStream = Stream[api.LogPage]

// FollowLogs starts with the page that Logs would return, then gives what comes
// after it. The stream lives until Close, the end of the context or the end of
// the daemon.
func (c *Client) FollowLogs(ctx context.Context, id string, query api.LogQuery) (*LogStream, error) {
	return stream[api.LogPage](ctx, c, logsPath(id, "/follow", query))
}

// SearchLogs says where a text is in the logs, then again each time that this
// changes. The stream lives as long as the one of FollowLogs.
func (c *Client) SearchLogs(ctx context.Context, id string, search api.LogSearch) (*Stream[api.LogMatches], error) {
	return stream[api.LogMatches](ctx, c, logsPath(id, "/search", search))
}

func stream[T any](ctx context.Context, c *Client, path string) (*Stream[T], error) {
	response, err := c.send(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	return &Stream[T]{body: response.Body, answers: json.NewDecoder(response.Body)}, nil
}

// Next waits for the next answer. It returns io.EOF when the daemon ended the
// stream properly.
func (s *Stream[T]) Next() (T, error) {
	var answer T
	err := s.answers.Decode(&answer)
	return answer, err
}

// Close ends the stream, and a Next that waits.
func (s *Stream[T]) Close() error { return s.body.Close() }

func logsPath(id, action string, query interface{ Values() url.Values }) string {
	return "/v1/workspaces/" + url.PathEscape(id) + "/logs" + action + "?" + query.Values().Encode()
}
