// Command mockprovider stands in for the external SMS and email provider.
// It never contacts real recipients.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"smartcampaign/internal/service"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := service.Serve(ctx, ":8080", service.NewMux()); err != nil {
		slog.Error("mock provider stopped", "error", err)
		os.Exit(1)
	}
}
