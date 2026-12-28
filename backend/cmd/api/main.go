// Command api serves the backend HTTP API.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"smartcampaign/internal/database"
	"smartcampaign/internal/service"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("api stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	pool, err := database.Open(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()

	mux := service.NewMux()
	mux.HandleFunc("GET /readyz", service.Readiness(pool.Ping))
	return service.Serve(ctx, ":8080", mux)
}
