package ready

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"time"
)

// Port succeeds when something accepts a connection on a port of this machine.
// Dev servers choose freely between the two loopback addresses.
func Port(port int) Check {
	return Func(func(ctx context.Context) error {
		for _, host := range []string{"127.0.0.1", "::1"} {
			conn, err := new(net.Dialer).DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
			if err == nil {
				conn.Close()
				return nil
			}
		}
		return fmt.Errorf("port %d does not answer", port)
	})
}

// silence is how long a connection must stay open to count. Docker closes it
// within a few milliseconds when nothing listens behind.
const silence = 300 * time.Millisecond

// Published succeeds when something inside a container answers on a port that
// Docker publishes. Docker itself accepts every connection, and closes it at
// once when nothing listens in the container. So the connection must stay open
// for a moment, or bring the first words of the server.
func Published(port int) Check {
	return Func(func(ctx context.Context) error {
		conn, err := new(net.Dialer).DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			return fmt.Errorf("port %d does not answer", port)
		}
		defer conn.Close()
		if err := conn.SetReadDeadline(time.Now().Add(silence)); err != nil {
			return err
		}
		read, err := conn.Read(make([]byte, 1))
		if read > 0 || errors.Is(err, os.ErrDeadlineExceeded) {
			return nil
		}
		return fmt.Errorf("port %d does not answer yet inside the container", port)
	})
}
