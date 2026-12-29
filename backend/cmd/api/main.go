// Command api serves the backend HTTP API.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"smartcampaign/internal/campaign"
	"smartcampaign/internal/content"
	"smartcampaign/internal/database"
	"smartcampaign/internal/llm"
	"smartcampaign/internal/segment"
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
	delay := 30 * time.Millisecond
	if s := os.Getenv("MOCK_STREAM_DELAY"); s != "" {
		var err error
		if delay, err = time.ParseDuration(s); err != nil {
			return fmt.Errorf("MOCK_STREAM_DELAY: %w", err)
		}
	}
	pool, err := database.Open(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()

	mux := service.NewMux()
	mux.HandleFunc("GET /readyz", service.Readiness(pool.Ping))
	model := llm.Mock{Delay: delay}
	mux.Handle("/audience/preview", segment.Previewer{Model: model, DB: pool, Now: time.Now})
	contents := &content.Service{Model: model, DB: pool}
	mux.HandleFunc("POST /campaigns/{id}/content", contents.Generate)
	mux.HandleFunc("POST /campaigns/{id}/revisions", contents.Save)
	campaigns := &campaign.Service{DB: pool, Now: time.Now, Closing: ctx.Done()}
	campaigns.Register(mux)
	return service.Serve(ctx, ":8080", mux)
}
