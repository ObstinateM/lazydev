// Command lazydev runs local microservices and wires their configuration.
package main

import (
	"os"

	"github.com/ObstinateM/lazydev/internal/cli"
	build "github.com/ObstinateM/lazydev/internal/version"
)

// The release workflow sets these with -ldflags "-X main.version=v0.2.0 -X
// main.commit=<hash>". Without them, the binary finds what go build and go
// install recorded.
var version, commit string

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr, build.Resolve(version, commit)))
}
