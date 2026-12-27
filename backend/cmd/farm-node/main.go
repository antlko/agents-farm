// Command farm-node is the Agent Farm worker. All logic lives in
// internal/node (contract C owns this directory and that package).
package main

import (
	"os"

	"agent-farm/internal/node/cli"
)

// version is set at build time: -ldflags "-X main.version=v1.2.3".
var version = "dev"

func main() {
	os.Exit(cli.Execute(version, os.Args[1:], os.Stdout, os.Stderr))
}
