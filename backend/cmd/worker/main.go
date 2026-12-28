// Command worker will dispatch deliveries. For now it only proves it can reach PostgreSQL.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"smartcampaign/internal/database"
	"smartcampaign/internal/service"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("worker stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	pool, err := database.Open(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()

	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	slog.Info("worker connected to database, delivery processing not implemented")

	mux := service.NewMux()
	mux.HandleFunc("GET /readyz", service.Readiness(pool.Ping))
	return service.Serve(ctx, ":8080", mux)
}
