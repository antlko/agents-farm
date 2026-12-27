// Command server is the Agent Farm server: API, dashboard and queue.
//
//	server                       serve (default)
//	server healthcheck           exit 0 if the running server answers /healthz
//	server reset-password EMAIL  set a new password for an account
//
// Contract B owns every file in this directory; each subcommand lives in its
// own file so they can be filled in independently.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
)

// version is set at build time: -ldflags "-X main.version=v1.2.3".
var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if len(args) == 0 {
		return serve(ctx)
	}
	switch args[0] {
	case "healthcheck":
		return healthcheck(ctx)
	case "reset-password":
		return resetPassword(ctx, args[1:])
	case "help", "--help", "-h":
		usage(os.Stdout)
		return nil
	case "version", "--version":
		fmt.Println(version)
		return nil
	default:
		return fmt.Errorf("unknown command %q. Use: server | server healthcheck | server reset-password EMAIL | server --help", args[0])
	}
}

const usageText = `Agent Farm server

Usage:
  server                       run the server (API, dashboard, queue)
  server healthcheck           exit 0 if the running server answers /healthz
  server reset-password EMAIL  set a new password for an account
  server version               print the version
  server --help                show this text

The server is configured with environment variables. Required: PUBLIC_URL,
DATABASE_URL, MASTER_KEY. Common optional ones: DATA_DIR, LISTEN_ADDR,
ADMIN_SETUP_TOKEN, LOG_LEVEL, TRUST_FORWARDED_FOR (set to true only behind
your own reverse proxy, so sign-in limits use the real client address).
See docs/OPERATIONS.md.
`

func usage(w io.Writer) { fmt.Fprint(w, usageText) }
