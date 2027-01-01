// Command migrate applies pending migrations and seed data, then exits. SEED_CUSTOMERS=off
// leaves only the six fixtures, for tests with exact counts.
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
	if os.Getenv("SEED_CUSTOMERS") == "off" {
		return nil
	}
	inserted, err := database.SeedCustomers(ctx, pool, time.Now())
	if err != nil {
		return fmt.Errorf("customers: %w", err)
	}
	if inserted > 0 {
		slog.Info("synthetic customers added", "count", inserted)
	}
	return nil
}
