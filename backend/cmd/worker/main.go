// Command worker sends approved deliveries to the provider.
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"smartcampaign/internal/database"
	"smartcampaign/internal/delivery"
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
	providerURL := os.Getenv("PROVIDER_URL")
	if providerURL == "" {
		return errors.New("PROVIDER_URL is required")
	}
	pool, err := database.Open(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()

	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait() // before the pool closes
	defer cancel()
	wg.Go(func() { delivery.Worker{DB: pool, ProviderURL: providerURL}.Run(ctx) })

	mux := service.NewMux()
	mux.HandleFunc("GET /readyz", service.Readiness(pool.Ping))
	mux.Handle("GET /metrics", promhttp.Handler())
	return service.Serve(ctx, ":8080", mux)
}
