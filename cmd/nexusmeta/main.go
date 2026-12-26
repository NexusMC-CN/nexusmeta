package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"nexusmc.local/nexusmeta/internal/command"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	app := &command.App{}
	if err := app.Run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
