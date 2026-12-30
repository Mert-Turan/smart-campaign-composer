package campaign

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"smartcampaign/internal/service"
	"smartcampaign/internal/strictjson"
)

const (
	pollInterval = 500 * time.Millisecond
	// heartbeat is an event the page can see. Without one for a while it knows that its
	// counts may be old, also if the connection only looks open.
	heartbeat = 5 * time.Second
)

var httpStatus = map[string]int{
	"invalid_request":      http.StatusBadRequest,
	"campaign_not_found":   http.StatusNotFound,
	"content_missing":      http.StatusConflict,
	"content_changed":      http.StatusConflict,
	"invalid_content":      http.StatusConflict,
	"audience_changed":     http.StatusConflict,
	"audience_empty":       http.StatusConflict,
	"campaign_approved":    http.StatusConflict,
	"campaign_unavailable": http.StatusServiceUnavailable,
}

// Register adds the endpoints to a mux.
func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /campaigns/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.respond(w, r, nil)
	})
	mux.HandleFunc("POST /campaigns/{id}/audience", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			AudienceVersion int `json:"audience_version"`
		}
		if decode(w, r, &request) {
			s.respond(w, r, func(ctx context.Context, id string) error {
				return s.RefreshAudience(ctx, id, request.AudienceVersion)
			})
		}
	})
	mux.HandleFunc("POST /campaigns/{id}/approval", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Revision        int `json:"revision"`
			AudienceVersion int `json:"audience_version"`
		}
		if decode(w, r, &request) {
			s.respond(w, r, func(ctx context.Context, id string) error {
				return s.Approve(ctx, id, request.Revision, request.AudienceVersion)
			})
		}
	})
	mux.HandleFunc("GET /campaigns/{id}/events", s.events)
}

// decode refuses unknown fields, so a client that sends an offer or recipients gets an
// error instead of the impression that they were used.
func decode(w http.ResponseWriter, r *http.Request, request any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<10))
	if err == nil {
		err = strictjson.Decode(body, request)
	}
	if err != nil {
		writeError(w, errRequest)
	}
	return err == nil
}

// respond runs an optional change and returns the campaign as it is stored now.
func (s *Service) respond(w http.ResponseWriter, r *http.Request, change func(context.Context, string) error) {
	id := r.PathValue("id")
	if !service.IsUUID(id) {
		writeError(w, errNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	var err error
	if change != nil {
		err = change(ctx, id)
	}
	var review *Review
	if err == nil {
		review, err = s.Review(ctx, id)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	service.WriteJSON(w, http.StatusOK, review)
}

func writeError(w http.ResponseWriter, err error) {
	var known *Error
	if !errors.As(err, &known) {
		slog.Error("campaign request failed", "error", err)
		known = errStorage
	}
	service.WriteJSON(w, httpStatus[known.Code], map[string]*Error{"error": known})
}

// events streams Progress whenever the stored results change and ends after the last
// one. Each event is complete, so a client that reconnects has missed nothing.
func (s *Service) events(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !service.IsUUID(id) {
		writeError(w, errNotFound)
		return
	}
	review, err := s.Review(r.Context(), id)
	if err == nil && review.Progress == nil {
		err = &Error{Code: "campaign_not_found", Message: "This campaign is not approved yet."}
	}
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	control := http.NewResponseController(w)
	send := func(text string) bool {
		_ = control.SetWriteDeadline(time.Now().Add(10 * time.Second))
		_, err := io.WriteString(w, text)
		return err == nil && control.Flush() == nil
	}
	defer control.SetWriteDeadline(time.Time{})

	progress := review.Progress
	var last []byte
	sent := time.Now()
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		body, _ := json.Marshal(progress)
		if !bytes.Equal(body, last) {
			if !send(fmt.Sprintf("event: progress\ndata: %s\n\n", body)) || progress.done() {
				return
			}
			last, sent = body, time.Now()
		} else if time.Since(sent) >= heartbeat {
			if !send("event: ping\ndata: {}\n\n") {
				return
			}
			sent = time.Now()
		}
		select {
		case <-r.Context().Done():
			return
		case <-s.Closing:
			return
		case <-ticker.C:
		}
		if progress, err = loadProgress(r.Context(), s.DB, id); err != nil {
			return // the client reconnects and gets the reason as a status code
		}
	}
}
