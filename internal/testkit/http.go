package testkit

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/home"
)

// Request sends a request to a daemon without the client package, to see the
// exact answer or to send what that client never would. The caller reads the
// body and closes it.
func Request(t testing.TB, h home.Home, method, path, body string) io.ReadCloser {
	t.Helper()
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "unix", h.Socket())
	}
	transport := &http.Transport{DialContext: dial}
	t.Cleanup(transport.CloseIdleConnections)
	request, err := http.NewRequestWithContext(t.Context(), method, "http://lazydev"+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	response, err := transport.RoundTrip(request)
	if err != nil {
		t.Fatal(err)
	}
	return response.Body
}
