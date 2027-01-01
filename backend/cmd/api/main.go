// Command api serves the backend HTTP API.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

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

	// The key alone decides. A failing live call is reported and never falls back.
	var model interface {
		segment.Model
		content.Model
	} = llm.Mock{Delay: delay}
	mode := "mock"
	if key := os.Getenv("ANTHROPIC_API_KEY"); key != "" {
		model = llm.NewClaude(key, os.Getenv("ANTHROPIC_MODEL"), os.Getenv("ANTHROPIC_BASE_URL"))
		mode = "claude"
	}
	slog.Info("language model", "mode", mode)

	mux := service.NewMux()
	mux.HandleFunc("GET /readyz", service.Readiness(pool.Ping))
	prometheus.MustRegister(campaign.Collector{DB: pool})
	mux.Handle("GET /metrics", promhttp.Handler())
	mux.HandleFunc("GET /mode", func(w http.ResponseWriter, _ *http.Request) {
		service.WriteJSON(w, http.StatusOK, map[string]string{"model": mode})
	})
	mux.Handle("/audience/preview", segment.Previewer{Model: model, DB: pool, Now: time.Now})
	contents := &content.Service{Model: model, DB: pool}
	mux.HandleFunc("POST /campaigns/{id}/content", contents.Generate)
	mux.HandleFunc("POST /campaigns/{id}/revisions", contents.Save)
	campaigns := &campaign.Service{DB: pool, Now: time.Now, Closing: ctx.Done()}
	campaigns.Register(mux)
	return service.Serve(ctx, ":8080", mux)
}
