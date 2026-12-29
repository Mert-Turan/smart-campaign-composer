// Package provider is the mock SMS and email company. It accepts messages for
// synthetic recipients, remembers them and never contacts anybody. Its state is in
// PostgreSQL, so an idempotency key keeps working after a restart.
package provider

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaign/internal/service"
	"smartcampaign/internal/strictjson"
)

type message struct {
	Channel   string `json:"channel"`
	Recipient string `json:"recipient"`
	Subject   string `json:"subject"`
	Body      string `json:"body"`
}

func (m message) valid() bool {
	email := m.Channel == "email" && m.Subject != "" && utf8.RuneCountInString(m.Subject) <= 80
	sms := m.Channel == "sms" && m.Subject == "" && utf8.RuneCountInString(m.Body) <= 160
	return (sms || email) && m.Body != "" && strings.HasPrefix(m.Recipient, "synthetic-")
}

// acceptance never repeats the message, so a lookup reveals no content.
type acceptance struct {
	ID         string    `json:"id"`
	AcceptedAt time.Time `json:"accepted_at"`
}

type handler struct{ db *pgxpool.Pool }

// Handler serves POST /messages, which needs an Idempotency-Key header, and the
// read-only GET /messages/{key}.
func Handler(db *pgxpool.Pool) http.Handler {
	h := handler{db}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /messages", h.accept)
	mux.HandleFunc("GET /messages/{key}", h.lookup)
	return mux
}

func fail(w http.ResponseWriter, status int, code string) {
	service.WriteJSON(w, status, map[string]string{"error": code})
}

func (h handler) accept(w http.ResponseWriter, r *http.Request) {
	received := time.Now()
	key := r.Header.Get("Idempotency-Key")
	var m message
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err == nil {
		err = strictjson.Decode(body, &m)
	}
	if err != nil || key == "" || len(key) > 100 || !m.valid() {
		fail(w, http.StatusUnprocessableEntity, "invalid_message")
		return
	}
	accepted, outcome, err := h.store(r.Context(), key, m, received)
	switch {
	case err != nil:
		slog.Error("storing an acceptance failed", "error", err)
		fail(w, http.StatusServiceUnavailable, "unavailable")
	case outcome == "conflict":
		fail(w, http.StatusConflict, "idempotency_key_reused")
	case outcome == "repeated":
		service.WriteJSON(w, http.StatusOK, accepted)
	default:
		service.WriteJSON(w, http.StatusCreated, accepted)
	}
}

// store commits before the response is written. The primary key decides between
// concurrent requests: the loser waits for the winner and then reads its row.
func (h handler) store(ctx context.Context, key string, m message, received time.Time) (a acceptance, outcome string, err error) {
	err = pgx.BeginFunc(ctx, h.db, func(tx pgx.Tx) error {
		outcome = "accepted"
		err := tx.QueryRow(ctx, `
			INSERT INTO provider.acceptances (idempotency_key, channel, recipient, subject, body)
			VALUES ($1, $2, $3, nullif($4, ''), $5) ON CONFLICT (idempotency_key) DO NOTHING
			RETURNING id::text, accepted_at`, key, m.Channel, m.Recipient, m.Subject, m.Body).Scan(&a.ID, &a.AcceptedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			var same bool
			err = tx.QueryRow(ctx, `
				SELECT id::text, accepted_at, (channel, recipient, coalesce(subject, ''), body) = ($2, $3, $4, $5)
				FROM provider.acceptances WHERE idempotency_key = $1`,
				key, m.Channel, m.Recipient, m.Subject, m.Body).Scan(&a.ID, &a.AcceptedAt, &same)
			outcome = "repeated"
			if !same {
				outcome = "conflict"
			}
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO provider.requests (idempotency_key, channel, received_at, outcome) VALUES ($1, $2, $3, $4)",
			key, m.Channel, received, outcome)
		return err
	})
	return a, outcome, err
}

func (h handler) lookup(w http.ResponseWriter, r *http.Request) {
	var a acceptance
	err := h.db.QueryRow(r.Context(), "SELECT id::text, accepted_at FROM provider.acceptances WHERE idempotency_key = $1",
		r.PathValue("key")).Scan(&a.ID, &a.AcceptedAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		fail(w, http.StatusNotFound, "not_found")
	case err != nil:
		slog.Error("looking up an acceptance failed", "error", err)
		fail(w, http.StatusServiceUnavailable, "unavailable")
	default:
		service.WriteJSON(w, http.StatusOK, a)
	}
}
