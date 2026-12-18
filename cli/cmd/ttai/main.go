package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
	"github.com/Wei-Shaw/sub2api/cli/internal/commands"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	storePath, storeErr := auth.DefaultStorePath()
	app := &commands.App{
		StoreErr: storeErr,
		Stdout:   os.Stdout,
		Stderr:   os.Stderr,
	}
	if storeErr == nil {
		app.Auth = auth.NewAuthenticator(auth.NewStore(storePath))
	}
	os.Exit(app.Execute(ctx, os.Args[1:]))
}
