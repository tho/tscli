// Package main is the entry point for the tscli binary.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/tho/tscli/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// The first signal cancels ctx. Restoring the default handling then lets a
	// second signal terminate a read that does not watch ctx, such as stdin.
	context.AfterFunc(ctx, stop)

	cli.Run(ctx)
}
