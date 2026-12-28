// Command migrate applies pending migrations and seed data, then exits.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"smartcampaign/internal/database"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := run(ctx); err != nil {
		slog.Error("migrate failed", "error", err)
		os.Exit(1)
	}
	slog.Info("migrations and seed data are up to date")
}

func run(ctx context.Context) error {
	pool, err := database.Open(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := database.Migrate(ctx, pool); err != nil {
		return fmt.Errorf("migrations: %w", err)
	}
	if err := database.Seed(ctx, pool, time.Now()); err != nil {
		return fmt.Errorf("seed: %w", err)
	}
	return nil
}
