package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
	"github.com/Wei-Shaw/sub2api/cli/internal/commands"
)

func main() {
	storePath, err := auth.DefaultStorePath()
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	app := &commands.App{
		Auth:   auth.NewAuthenticator(auth.NewStore(storePath)),
		Stdout: os.Stdout,
		Stderr: os.Stderr,
	}
	os.Exit(app.Execute(ctx, os.Args[1:]))
}
