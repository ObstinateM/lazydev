// Command lazydev runs local microservices and wires their configuration.
package main

import (
	"os"

	"github.com/ObstinateM/lazydev/internal/cli"
)

var version = "dev"

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr, version))
}
