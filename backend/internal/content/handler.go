package content

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"smartcampaign/internal/model"
	"smartcampaign/internal/service"
	"smartcampaign/internal/strictjson"
)

const (
	maxOutput         = 16 << 10 // bytes of model output
	maxRequest        = 64 << 10
	generationTimeout = 45 * time.Second // below nginx's 60 second read timeout
)

// Service handles content generation and edits for stored campaigns.
type Service struct {
	Model   Model
	DB      DB
	Timeout time.Duration // zero means generationTimeout

	mu     sync.Mutex
	active map[string]*run
}

// Revision is validated content. Approval will refer to its number.
type Revision struct {
	Revision    int         `json:"revision"`
	Content     Content     `json:"content"`
	Assignments Assignments `json:"assignments"`
}

// Error is safe to return to the marketer.
type Error struct {
	Code     string    `json:"code"`
	Message  string    `json:"message"`
	Problems []Problem `json:"problems,omitempty"`
	Revision int       `json:"revision,omitempty"` // the latest one, for content_changed
}

func (e *Error) Error() string { return e.Code }

var (
	errRequest    = &Error{Code: "invalid_request", Message: `Send a JSON object with "base_revision" and "content".`}
	errNotFound   = &Error{Code: "campaign_not_found", Message: "This campaign does not exist. Analyze the audience again."}
	errOutput     = &Error{Code: "invalid_model_output", Message: "The drafts did not pass validation."}
	errStorage    = &Error{Code: "content_unavailable", Message: "The content could not be loaded or stored."}
	errSuperseded = &Error{Code: "generation_superseded", Message: "A newer generation replaced this one."}
	errApproved   = &Error{Code: "campaign_approved", Message: "This campaign is approved. Its content can no longer change."}
	errChanged    = &Error{Code: "content_changed", Message: "Newer content was saved in the meantime."}
)

var httpStatus = map[string]int{
	"invalid_request":       http.StatusBadRequest,
	"campaign_not_found":    http.StatusNotFound,
	"content_changed":       http.StatusConflict,
	"campaign_approved":     http.StatusConflict,
	"generation_superseded": http.StatusConflict,
	"invalid_content":       http.StatusUnprocessableEntity,
	"content_unavailable":   http.StatusServiceUnavailable,
}

func writeError(w http.ResponseWriter, err *Error) {
	service.WriteJSON(w, httpStatus[err.Code], map[string]*Error{"error": err})
}

func (s *Service) load(ctx context.Context, id string) (campaign, *Error) {
	if !service.IsUUID(id) {
		return campaign{}, errNotFound
	}
	c, found, err := loadCampaign(ctx, s.DB, id)
	if err != nil {
		slog.Error("loading a campaign failed", "error", err)
		return c, errStorage
	}
	if !found {
		return c, errNotFound
	}
	return c, nil
}

var generations = promauto.NewCounterVec(prometheus.CounterOpts{
	Name: "smartcampaign_content_generations_total",
	Help: "Started generations by end: complete, cancelled or an error code. Only complete ones are stored.",
}, []string{"result"})

// run is one generation in progress.
type run struct {
	cancel context.CancelCauseFunc
	done   chan struct{}
}

// begin allows one generation per campaign. A new one replaces the old, because a
// retry after a lost connection must not wait for a request nobody is reading. This
// covers one API process. Across processes, appendRevision still keeps results apart.
func (s *Service) begin(parent context.Context, id string) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(parent)
	r := &run{cancel, make(chan struct{})}
	s.mu.Lock()
	previous := s.active[id]
	if s.active == nil {
		s.active = map[string]*run{}
	}
	s.active[id] = r
	s.mu.Unlock()
	if previous != nil {
		previous.cancel(errSuperseded)
		select {
		case <-previous.done:
		case <-parent.Done():
		}
	}
	return ctx, func() {
		s.mu.Lock()
		if s.active[id] == r {
			delete(s.active, id)
		}
		s.mu.Unlock()
		cancel(nil)
		close(r.done)
	}
}

// Generate streams a draft as Server-Sent Events:
//
//	delta     {"field","text"}  provisional text to append to a field
//	complete  Revision          the whole draft passed validation and is stored
//	error     Error             nothing was stored
//
// Every stream that reaches its end has exactly one complete or error event. A
// connection that closes without one was interrupted.
func (s *Service) Generate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	c, problem := s.load(r.Context(), id)
	if problem == nil && c.approved {
		problem = errApproved
	}
	if problem != nil {
		writeError(w, problem)
		return
	}
	ctx, end := s.begin(r.Context(), id)
	defer end()
	timeout := cmp.Or(s.Timeout, generationTimeout)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// A client that stops reading must not hold the generation open.
	control := http.NewResponseController(w)
	_ = control.SetWriteDeadline(time.Now().Add(timeout + 5*time.Second))
	defer control.SetWriteDeadline(time.Time{})

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if control.Flush() != nil {
		return
	}
	send := func(event string, data any) error {
		body, err := json.Marshal(data) // one line, so it is one data field
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, body); err != nil {
			return err
		}
		return control.Flush()
	}

	revision, problem := s.generate(ctx, id, func(d delta) error { return send("delta", d) })
	switch {
	case r.Context().Err() != nil: // the marketer cancelled or left
		generations.WithLabelValues("cancelled").Inc()
	case problem != nil:
		generations.WithLabelValues(problem.Code).Inc()
		_ = send("error", problem)
	default:
		generations.WithLabelValues("complete").Inc()
		_ = send("complete", revision)
	}
}

func (s *Service) generate(ctx context.Context, id string, emit func(delta) error) (*Revision, *Error) {
	// Read again: a generation this one replaced may have stored a revision while finishing.
	c, problem := s.load(ctx, id)
	if problem != nil {
		return nil, stopped(ctx, problem)
	}
	draft := partial{sent: map[string]string{}}
	started := time.Now()
	err := s.Model.GenerateContent(ctx, c.Input, func(chunk []byte) error {
		if len(draft.buf)+len(chunk) > maxOutput {
			return errors.New("output is too large")
		}
		for _, d := range draft.add(chunk) {
			if err := emit(d); err != nil {
				return err
			}
		}
		return ctx.Err()
	})
	model.Observe("content", started)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		if !errors.Is(ctx.Err(), context.Canceled) { // cancelling is normal
			slog.Error("content generation failed", "error", err)
		}
		code := model.Code(err)
		return nil, stopped(ctx, &Error{Code: code, Message: model.Messages[code]})
	}
	var written Content
	if err := strictjson.Decode(draft.buf, &written); err != nil {
		slog.Error("content model output refused", "error", err)
		return nil, errOutput
	}
	if problems := written.Check(c.Percent); len(problems) > 0 {
		slog.Error("content model output refused", "problems", problems)
		return nil, errOutput
	}
	revision, problem := s.store(ctx, id, c.revision, "generated", written)
	return revision, stopped(ctx, problem)
}

// stopped prefers the reason a generation was cancelled over its symptoms.
func stopped(ctx context.Context, problem *Error) *Error {
	if problem != nil && errors.Is(context.Cause(ctx), errSuperseded) {
		return errSuperseded
	}
	return problem
}

func (s *Service) store(ctx context.Context, id string, base int, source string, c Content) (*Revision, *Error) {
	recipients, err := loadRecipients(ctx, s.DB, id)
	stored := false
	if err == nil {
		stored, err = appendRevision(ctx, s.DB, id, base, source, c)
	}
	var latest int
	var current Content
	if err == nil && !stored {
		latest, current, err = latestRevision(ctx, s.DB, id)
	}
	if err != nil {
		slog.Error("storing content failed", "error", err)
		return nil, errStorage
	}
	// The same edit sent again after a lost response is not a conflict.
	if !stored && (latest != base+1 || current != c) {
		if found, problem := s.load(ctx, id); problem != nil || found.approved {
			return nil, cmp.Or(problem, errApproved)
		}
		changed := *errChanged
		changed.Revision = latest
		return nil, &changed
	}
	return &Revision{base + 1, c, c.assign(recipients)}, nil
}

// Save validates edited content and stores it as the next revision.
func (s *Service) Save(w http.ResponseWriter, r *http.Request) {
	var request struct {
		BaseRevision int     `json:"base_revision"`
		Content      Content `json:"content"`
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequest))
	if err == nil {
		err = strictjson.Decode(body, &request)
	}
	if err != nil || request.BaseRevision < 1 {
		writeError(w, errRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	id := r.PathValue("id")
	c, problem := s.load(ctx, id)
	if problem != nil {
		writeError(w, problem)
		return
	}
	if problems := request.Content.Check(c.Percent); len(problems) > 0 {
		writeError(w, &Error{Code: "invalid_content", Message: "Fix the marked fields and save again.", Problems: problems})
		return
	}
	revision, problem := s.store(ctx, id, request.BaseRevision, "edited", request.Content)
	if problem != nil {
		writeError(w, problem)
		return
	}
	service.WriteJSON(w, http.StatusOK, revision)
}
