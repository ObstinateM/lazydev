package ready

import (
	"context"
	"fmt"
	"net"
	"strconv"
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
