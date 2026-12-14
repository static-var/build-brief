package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"build-brief/internal/app"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "hook" {
		// Return a blocking status when writing a hook denial hits a closed pipe.
		signal.Ignore(syscall.SIGPIPE)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	os.Exit(app.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
