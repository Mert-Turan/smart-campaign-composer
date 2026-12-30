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

type handler struct {
	db         *pgxpool.Pool
	simulation *Simulation
}

// Handler serves POST /messages, which needs an Idempotency-Key header, and the
// read-only GET /messages/{key}. The simulation is nil for a provider that works.
func Handler(db *pgxpool.Pool, simulation *Simulation) http.Handler {
	h := handler{db, simulation}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /messages", h.accept)
	mux.HandleFunc("GET /messages/{key}", h.lookup)
	return mux
}

func fail(w http.ResponseWriter, status int, code string) {
	service.WriteJSON(w, status, map[string]string{"error": code})
}

// accept stores the arrival first and in its own statement, so requests that are refused
// or break later are counted too. Like a real provider it goes on processing a request
// whose sender has given up.
func (h handler) accept(w http.ResponseWriter, r *http.Request) {
	received := time.Now()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Minute)
	defer cancel()
	key := r.Header.Get("Idempotency-Key")
	var m message
	body, invalid := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if invalid == nil {
		invalid = strictjson.Decode(body, &m)
	}
	id, err := h.arrived(ctx, key, m.Channel, received)
	if err != nil {
		slog.Error("storing an arrival failed", "error", err)
		fail(w, http.StatusServiceUnavailable, "unavailable")
		return
	}

	rule := h.simulation.next("send", m.Channel)
	rule.wait()
	if rule.Status != 0 || rule.Drop == "before" {
		h.processed(ctx, id, "simulated", rule.Status)
		rule.refuse(w)
		return
	}
	if invalid != nil || key == "" || len(key) > 100 || !m.valid() {
		h.processed(ctx, id, "invalid", http.StatusUnprocessableEntity)
		fail(w, http.StatusUnprocessableEntity, "invalid_message")
		return
	}
	accepted, outcome, err := h.store(ctx, key, m)
	if err != nil {
		slog.Error("storing an acceptance failed", "error", err)
		h.processed(ctx, id, "unavailable", http.StatusServiceUnavailable)
		fail(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	if rule.Drop == "after" {
		h.processed(ctx, id, outcome, 0)
		hangUp(w)
		return
	}
	status := map[string]int{"accepted": http.StatusCreated, "repeated": http.StatusOK, "conflict": http.StatusConflict}[outcome]
	h.processed(ctx, id, outcome, status)
	if outcome == "conflict" {
		fail(w, status, "idempotency_key_reused")
		return
	}
	service.WriteJSON(w, status, accepted)
}

func (h handler) arrived(ctx context.Context, key, channel string, at time.Time) (id int64, err error) {
	if channel != "sms" && channel != "email" {
		channel = ""
	}
	err = h.db.QueryRow(ctx, `INSERT INTO provider.requests (idempotency_key, channel, received_at)
		VALUES (nullif(left($1, 100), ''), nullif($2, ''), $3) RETURNING id`, key, channel, at).Scan(&id)
	return id, err
}

func (h handler) processed(ctx context.Context, id int64, outcome string, status int) {
	if _, err := h.db.Exec(ctx, "UPDATE provider.requests SET outcome = $2, status = nullif($3::integer, 0) WHERE id = $1", id, outcome, status); err != nil {
		slog.Error("storing an outcome failed", "error", err)
	}
}

// store commits before the response is written. The primary key decides between
// concurrent requests: the loser waits for the winner and then reads its row.
func (h handler) store(ctx context.Context, key string, m message) (a acceptance, outcome string, err error) {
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
		return err
	})
	return a, outcome, err
}

func (h handler) lookup(w http.ResponseWriter, r *http.Request) {
	rule := h.simulation.next("lookup", "")
	rule.wait()
	if rule.refuse(w) {
		return
	}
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
