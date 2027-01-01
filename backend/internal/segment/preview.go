package segment

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"smartcampaign/internal/model"
	"smartcampaign/internal/percent"
	"smartcampaign/internal/service"
	"smartcampaign/internal/strictjson"
)

// Model makes the first LLM call. Its output is untrusted JSON.
type Model interface {
	ExtractSegment(ctx context.Context, brief string) ([]byte, error)
}

// Querier is satisfied by a pool and by a transaction.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

type Previewer struct {
	Model Model
	DB    Querier
	Now   func() time.Time
}

type Preview struct {
	// CampaignID exists only for an eligible audience. Content generation needs it.
	CampaignID string    `json:"campaign_id,omitempty"`
	Status     string    `json:"status"` // eligible, no_matches or no_consent
	Targeting  Targeting `json:"targeting"`
	Offer      Offer     `json:"offer"`
	Audience   Counts    `json:"audience"`
	// ContentPreferences quotes tone and length wishes for the drafting call.
	ContentPreferences []string `json:"content_preferences"`
}

type Targeting struct {
	City        string    `json:"city"`
	WindowDays  int       `json:"window_days"`
	WindowStart time.Time `json:"window_start"`
	EvaluatedAt time.Time `json:"evaluated_at"`
	Conditions  []string  `json:"conditions"`
}

type Offer struct {
	Type    string              `json:"type"`
	Percent percent.BasisPoints `json:"percent"`
}

type Counts struct {
	MatchedCustomers  int `json:"matched_customers"`
	EligibleSMS       int `json:"eligible_sms"`
	EligibleEmail     int `json:"eligible_email"`
	PlannedDeliveries int `json:"planned_deliveries"`
}

var (
	previews = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "smartcampaign_audience_previews_total",
		Help: "Analyzed briefs by status or error code. Only eligible ones are stored as campaigns.",
	}, []string{"result"})
	querySeconds = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "smartcampaign_audience_query_seconds",
		Help:    "Duration of the audience query of a preview.",
		Buckets: []float64{.001, .0025, .005, .01, .025, .05, .1, .5, 2.5},
	})
)

// Preview returns *Error for every failure.
func (p Previewer) Preview(ctx context.Context, text string) (*Preview, error) {
	preview, err := p.preview(ctx, text)
	var known *Error
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		previews.WithLabelValues("cancelled").Inc()
	case errors.As(err, &known):
		previews.WithLabelValues(known.Code).Inc()
	case err == nil:
		previews.WithLabelValues(preview.Status).Inc()
		slog.Info("audience previewed", "campaign", preview.CampaignID, "status", preview.Status,
			"matched", preview.Audience.MatchedCustomers, "planned", preview.Audience.PlannedDeliveries)
	}
	return preview, err
}

func (p Previewer) preview(ctx context.Context, text string) (*Preview, error) {
	if !utf8.ValidString(text) || strings.TrimSpace(text) == "" || utf8.RuneCountInString(text) > maxBriefLength {
		return nil, &Error{Code: codeInvalidRequest, Message: fmt.Sprintf("Provide a brief of 1 to %d characters.", maxBriefLength)}
	}
	started := time.Now()
	raw, err := p.Model.ExtractSegment(ctx, text)
	model.Observe("targeting", started)
	if err != nil {
		slog.Error("segment model call failed", "error", err)
		code := model.Code(err)
		return nil, &Error{Code: code, Message: model.Messages[code]}
	}
	result, err := interpret(text, raw)
	if err != nil {
		var known *Error
		if errors.As(err, &known) {
			return nil, known
		}
		slog.Error("segment model output refused", "error", err)
		return nil, &Error{Code: codeModelOutput, Message: "The language model returned a result that does not match the brief. Try again."}
	}

	rule := result.Rule
	at := p.Now().UTC().Truncate(time.Microsecond) // PostgreSQL precision
	started = time.Now()
	recipients, err := Resolve(ctx, p.DB, rule, at)
	querySeconds.Observe(time.Since(started).Seconds())
	if err != nil {
		slog.Error("audience query failed", "error", err)
		return nil, &Error{Code: codeDatabaseDown, Message: "The audience could not be calculated. Try again."}
	}

	preview := Describe(rule, result.Preferences, at, Count(recipients))
	if preview.Status == "eligible" {
		if preview.CampaignID, err = save(ctx, p.DB, text, result, at, recipients); err != nil {
			slog.Error("saving the campaign failed", "error", err)
			return nil, &Error{Code: codeDatabaseDown, Message: "The audience could not be calculated. Try again."}
		}
	}
	return preview, nil
}

// Count sums up an audience. A person counts once per channel they consented to.
func Count(recipients []Recipient) Counts {
	counts := Counts{MatchedCustomers: len(recipients)}
	for _, r := range recipients {
		if r.SMS {
			counts.EligibleSMS++
		}
		if r.Email {
			counts.EligibleEmail++
		}
	}
	counts.PlannedDeliveries = counts.EligibleSMS + counts.EligibleEmail
	return counts
}

// Describe explains a validated rule and its audience to the marketer.
func Describe(rule Rule, preferences []string, at time.Time, counts Counts) *Preview {
	status := "eligible"
	switch {
	case counts.MatchedCustomers == 0:
		status = "no_matches"
	case counts.PlannedDeliveries == 0:
		status = "no_consent"
	}
	return &Preview{
		Status:   status,
		Audience: counts,
		Targeting: Targeting{
			City: rule.City, WindowDays: rule.WindowDays, WindowStart: rule.windowStart(at), EvaluatedAt: at,
			Conditions: []string{
				"City is " + rule.City + ".",
				fmt.Sprintf("The latest cart addition is within the last %s (%d hours), including both ends.", dayCount(rule.WindowDays), rule.WindowDays*24),
				"There is no purchase at or after that cart addition. Earlier purchases are allowed.",
				"The cart still contains items. Customers with an unknown cart state are excluded.",
				"Each channel includes only customers who consented to it.",
			},
		},
		Offer:              Offer{Type: "percentage_discount", Percent: rule.Percent},
		ContentPreferences: append([]string{}, preferences...), // never null in JSON
	}
}

func dayCount(n int) string {
	if n == 1 {
		return "1 day"
	}
	return fmt.Sprintf("%d days", n)
}

var httpStatus = map[string]int{
	codeInvalidRequest: http.StatusBadRequest,
	codeAmbiguous:      http.StatusUnprocessableEntity,
	codeUnsupported:    http.StatusUnprocessableEntity,
	codeDiscount:       http.StatusUnprocessableEntity,
	codeModelOutput:    http.StatusBadGateway,
	codeDatabaseDown:   http.StatusServiceUnavailable,

	model.Unavailable:   http.StatusBadGateway,
	model.Misconfigured: http.StatusBadGateway,
	model.Declined:      http.StatusBadGateway,
	model.Busy:          http.StatusServiceUnavailable,
}

// ServeHTTP handles the audience preview endpoint. It returns counts, never customer records.
func (p Previewer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, &Error{Code: "method_not_allowed", Message: "Use POST."})
		return
	}
	var request struct {
		Brief string `json:"brief"`
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if err == nil {
		err = strictjson.Decode(body, &request)
	}
	if err != nil {
		status := http.StatusBadRequest
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		writeError(w, status, &Error{Code: codeInvalidRequest, Message: `Send a JSON object of at most 16 KB with only a "brief" string.`})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second) // mostly for a live model. nginx waits 60.
	defer cancel()
	preview, err := p.Preview(ctx, request.Brief)
	if err != nil {
		var known *Error
		if !errors.As(err, &known) {
			known = &Error{Code: "internal_error", Message: "Something went wrong."}
		}
		status, ok := httpStatus[known.Code]
		if !ok {
			status = http.StatusInternalServerError
		}
		writeError(w, status, known)
		return
	}
	service.WriteJSON(w, http.StatusOK, preview)
}

func writeError(w http.ResponseWriter, status int, err *Error) {
	service.WriteJSON(w, status, map[string]*Error{"error": err})
}
