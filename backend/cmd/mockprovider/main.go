// Command mockprovider stands in for the external SMS and email provider.
// It never contacts real recipients.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"smartcampaign/internal/database"
	"smartcampaign/internal/provider"
	"smartcampaign/internal/service"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("mock provider stopped", "error", err)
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
	var simulation *provider.Simulation
	if os.Getenv("PROVIDER_SIMULATION") == "on" {
		slog.Warn("failure simulation is on, rules are accepted at POST /simulation")
		simulation = &provider.Simulation{}
		mux.Handle("POST /simulation", simulation)
	}
	handler := provider.Handler(pool, simulation)
	mux.Handle("/messages", handler)
	mux.Handle("/messages/", handler)
	return service.Serve(ctx, ":8080", mux)
}
