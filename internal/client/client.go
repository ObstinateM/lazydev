// Package client talks to the daemon. Every user interface goes through it.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/home"
)

// Client is safe for use by several goroutines.
type Client struct {
	http *http.Client
	// reached is what the daemon said of itself to Connect.
	reached api.Daemon
}

// New returns a client for the daemon of this home. It does not start it:
// Connect does.
func New(h home.Home) *Client {
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "unix", h.Socket())
	}
	return &Client{http: &http.Client{Transport: &http.Transport{DialContext: dial}}}
}

// Reached is what the daemon said of itself when Connect reached it, such as
// its version. It is empty for a client made by New.
func (c *Client) Reached() api.Daemon { return c.reached }

// Daemon describes the running daemon.
func (c *Client) Daemon(ctx context.Context) (api.Daemon, error) {
	return call[api.Daemon](ctx, c, http.MethodGet, "/v1/daemon", nil)
}

// Open reads a workspace file and returns its state. What does not run is shown
// with the environment of this process.
func (c *Client) Open(ctx context.Context, request api.OpenRequest) (api.Workspace, error) {
	request.Env = os.Environ()
	return call[api.Workspace](ctx, c, http.MethodPost, "/v1/workspaces", request)
}

// Workspace returns the state of the named services, or of all of them.
func (c *Client) Workspace(ctx context.Context, id string, services ...string) (api.Workspace, error) {
	path := "/v1/workspaces/" + url.PathEscape(id)
	if len(services) > 0 {
		path += "?" + url.Values{"service": services}.Encode()
	}
	return call[api.Workspace](ctx, c, http.MethodGet, path, nil)
}

// Up starts the named services, or all of them, with the environment of this
// process.
func (c *Client) Up(ctx context.Context, id string, services ...string) (api.ActionResult, error) {
	return c.UpWith(ctx, id, api.UpRequest{ActionRequest: api.ActionRequest{Services: services}})
}

// UpPreset chooses a preset, then starts the named services, or all those that
// are useful with it.
func (c *Client) UpPreset(ctx context.Context, id, preset string, services ...string) (api.ActionResult, error) {
	return c.UpWith(ctx, id, api.UpRequest{ActionRequest: api.ActionRequest{Services: services}, Preset: preset})
}

// UpWith is Up or UpPreset with the other fields of the request.
func (c *Client) UpWith(ctx context.Context, id string, request api.UpRequest) (api.ActionResult, error) {
	request.Env = os.Environ()
	return c.choose(ctx, id, "up", request)
}

// Down stops the named services, or all of them.
func (c *Client) Down(ctx context.Context, id string, services ...string) (api.ActionResult, error) {
	return c.act(ctx, id, "down", api.ActionRequest{Services: services})
}

// Restart stops then starts the named services, or all of them, with the
// environment of this process.
func (c *Client) Restart(ctx context.Context, id string, services ...string) (api.ActionResult, error) {
	return c.RestartWith(ctx, id, api.ActionRequest{Services: services})
}

// RestartWith is Restart with the other fields of the request.
func (c *Client) RestartWith(ctx context.Context, id string, request api.ActionRequest) (api.ActionResult, error) {
	request.Env = os.Environ()
	return c.act(ctx, id, "restart", request)
}

// Reset destroys the data of one database, and starts it again if it ran.
func (c *Client) Reset(ctx context.Context, id, service string) (api.ActionResult, error) {
	return c.ResetWith(ctx, id, api.ActionRequest{Services: []string{service}})
}

// ResetWith is Reset with the other fields of the request.
func (c *Client) ResetWith(ctx context.Context, id string, request api.ActionRequest) (api.ActionResult, error) {
	request.Env = os.Environ()
	return c.act(ctx, id, "reset", request)
}

// Seed runs the seed of a database by hand, and waits for its end. again allows
// it on data that was already seeded.
func (c *Client) Seed(ctx context.Context, id, service string, again bool) (api.ActionResult, error) {
	return call[api.ActionResult](ctx, c, http.MethodPost, "/v1/workspaces/"+url.PathEscape(id)+"/seed",
		api.SeedRequest{Service: service, Env: os.Environ(), Again: again})
}

// SetMode chooses the mode of services, and brings it to what runs. Without
// services, the mode must be "", and the whole workspace goes back to the modes of
// the file.
func (c *Client) SetMode(ctx context.Context, id string, request api.ModeRequest) (api.ActionResult, error) {
	request.Env = os.Environ()
	return c.choose(ctx, id, "mode", request)
}

// SetConfig chooses the config of services, like SetMode.
func (c *Client) SetConfig(ctx context.Context, id string, request api.ConfigRequest) (api.ActionResult, error) {
	request.Env = os.Environ()
	return c.choose(ctx, id, "config", request)
}

// SetPreset chooses a preset for the whole workspace. With "", it forgets every
// choice, so that the file decides again.
func (c *Client) SetPreset(ctx context.Context, id string, request api.PresetRequest) (api.ActionResult, error) {
	request.Env = os.Environ()
	return c.choose(ctx, id, "preset", request)
}

func (c *Client) choose(ctx context.Context, id, what string, request any) (api.ActionResult, error) {
	return call[api.ActionResult](ctx, c, http.MethodPost, "/v1/workspaces/"+url.PathEscape(id)+"/"+what, request)
}

// Options returns what each mode and each config of a service would change.
func (c *Client) Options(ctx context.Context, id, service string) (api.Options, error) {
	path := "/v1/workspaces/" + url.PathEscape(id) + "/services/" + url.PathEscape(service) + "/options"
	return call[api.Options](ctx, c, http.MethodGet, path, nil)
}

// Config returns what a service receives from its workspace, with a mask for the
// secrets.
func (c *Client) Config(ctx context.Context, id, service string) (api.Config, error) {
	return c.config(ctx, id, service, "")
}

// Reveal is Config with the secrets. Only call it when a person asks to see
// them.
func (c *Client) Reveal(ctx context.Context, id, service string) (api.Config, error) {
	return c.config(ctx, id, service, "?reveal=true")
}

func (c *Client) config(ctx context.Context, id, service, query string) (api.Config, error) {
	path := "/v1/workspaces/" + url.PathEscape(id) + "/services/" + url.PathEscape(service) + "/config" + query
	return call[api.Config](ctx, c, http.MethodGet, path, nil)
}

// Restore gives files the content that they had before LazyDev.
func (c *Client) Restore(ctx context.Context, id string, request api.RestoreRequest) (api.RestoreResult, error) {
	return call[api.RestoreResult](ctx, c, http.MethodPost, "/v1/workspaces/"+url.PathEscape(id)+"/files/restore", request)
}

func (c *Client) act(ctx context.Context, id, action string, request api.ActionRequest) (api.ActionResult, error) {
	return call[api.ActionResult](ctx, c, http.MethodPost, "/v1/workspaces/"+url.PathEscape(id)+"/"+action, request)
}

// send returns the response of a successful request, or the *api.Error that
// the daemon answered.
func (c *Client) send(ctx context.Context, method, path string, body any) (*http.Response, error) {
	content, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, method, "http://lazydev"+path, bytes.NewReader(content))
	if err != nil {
		return nil, err
	}
	response, err := c.http.Do(request)
	if err != nil {
		return nil, fmt.Errorf("cannot reach the daemon: %w", err)
	}
	if response.StatusCode == http.StatusOK {
		return response, nil
	}
	defer response.Body.Close()
	var failure api.ErrorResponse
	if err := json.NewDecoder(response.Body).Decode(&failure); err != nil || failure.Error == nil {
		return nil, fmt.Errorf("the daemon answered %s", response.Status)
	}
	return nil, failure.Error
}

func call[T any](ctx context.Context, c *Client, method, path string, body any) (T, error) {
	var result T
	response, err := c.send(ctx, method, path, body)
	if err != nil {
		return result, err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		return result, fmt.Errorf("unreadable answer of the daemon: %w", err)
	}
	return result, nil
}
