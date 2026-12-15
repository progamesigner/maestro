// Command baton leads a Maestro ensemble of coding agents in herdr.
package main

import (
	"context"
	"os"
	"os/signal"

	"github.com/progamesigner/maestro/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	context.AfterFunc(ctx, stop) // a second Ctrl-C ends baton at once
	exe, err := os.Executable()
	if err != nil {
		exe = "baton"
	}
	os.Exit(cli.Run(ctx, cli.System(os.Getenv, os.Stdout, os.Stderr, exe), os.Args[1:]))
}
