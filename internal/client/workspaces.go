package client

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
)

// Workspaces returns the list of the workspaces in the order to show them:
// those that run, then those opened last, then the other personal ones. The
// daemon looks at the files again first.
func (c *Client) Workspaces(ctx context.Context) ([]api.Workspace, error) {
	return call[[]api.Workspace](ctx, c, http.MethodGet, "/v1/workspaces", nil)
}

// DownAll stops what runs in every workspace. It returns one result for each
// that had something to stop.
func (c *Client) DownAll(ctx context.Context) ([]api.ActionResult, error) {
	return call[[]api.ActionResult](ctx, c, http.MethodPost, "/v1/workspaces/down", nil)
}

// Forget takes a workspace out of the list, and leaves its file alone.
func (c *Client) Forget(ctx context.Context, request api.OpenRequest) (api.Workspace, error) {
	return call[api.Workspace](ctx, c, http.MethodPost, "/v1/workspaces/forget", request)
}

// Await waits until services are ready, see api.AwaitQuery.
func (c *Client) Await(ctx context.Context, id string, wait time.Duration, services ...string) (api.ActionResult, error) {
	query := api.AwaitQuery{Services: services, Wait: wait}.Values().Encode()
	return call[api.ActionResult](ctx, c, http.MethodGet, "/v1/workspaces/"+url.PathEscape(id)+"/ready?"+query, nil)
}

// Volumes lists the volumes that keep the data of databases, in every
// workspace. The Docker engine is the one of the environment of this process.
func (c *Client) Volumes(ctx context.Context) ([]api.Volume, error) {
	return call[[]api.Volume](ctx, c, http.MethodPost, "/v1/volumes", api.VolumesRequest{Env: os.Environ()})
}
