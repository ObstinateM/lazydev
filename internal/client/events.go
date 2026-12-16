package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"

	"github.com/ObstinateM/lazydev/internal/api"
)

// Events is a stream of changes.
type Events struct {
	body  io.ReadCloser
	lines *json.Decoder
}

// Events follows the state of every open workspace, starting with the current
// one. The stream lives until Close, the end of the context or the end of the
// daemon.
func (c *Client) Events(ctx context.Context) (*Events, error) {
	response, err := c.send(ctx, http.MethodGet, "/v1/events", nil)
	if err != nil {
		return nil, err
	}
	return &Events{body: response.Body, lines: json.NewDecoder(response.Body)}, nil
}

// Next waits for the next event. It returns io.EOF when the daemon ended the
// stream properly.
func (e *Events) Next() (api.Event, error) {
	var event api.Event
	err := e.lines.Decode(&event)
	return event, err
}

// Close ends the stream, and a Next that waits.
func (e *Events) Close() error { return e.body.Close() }
