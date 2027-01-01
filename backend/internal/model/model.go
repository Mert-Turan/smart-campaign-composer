// Package model holds what both model calls share: the kinds of failure a marketer should
// tell apart, and the measurements.
package model

import (
	"errors"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Codes for a call without a usable answer. They reach the browser.
const (
	Unavailable   = "model_unavailable"   // no answer, a broken one or a timeout: try again
	Busy          = "model_busy"          // rate limited or overloaded: wait, then try again
	Misconfigured = "model_misconfigured" // the key, billing or model name: trying again cannot help
	Declined      = "model_declined"      // the model refused this text
)

// Messages are safe to return to the marketer.
var Messages = map[string]string{
	Unavailable:   "The language model did not finish its answer. Try again.",
	Busy:          "The language model is busy. Wait a minute, then try again.",
	Misconfigured: "The language model cannot be used with the current server settings.",
	Declined:      "The language model declined this request. Rephrase the brief.",
}

// Error is a failed call of a known kind. Its text is for the log only.
type Error struct {
	Code string
	Err  error
}

func (e *Error) Error() string { return e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

// Code says which kind of failure err is.
func Code(err error) string {
	var known *Error
	if errors.As(err, &known) {
		return known.Code
	}
	return Unavailable
}

var seconds = promauto.NewHistogramVec(prometheus.HistogramOpts{
	Name:    "smartcampaign_model_call_seconds",
	Help:    "Duration of model calls, also failed ones. The mock counts too.",
	Buckets: []float64{.01, .05, .25, 1, 2.5, 5, 10, 20, 30, 45},
}, []string{"call"})

// Observe measures a call that ends now. The call is "targeting" or "content".
func Observe(call string, started time.Time) {
	seconds.WithLabelValues(call).Observe(time.Since(started).Seconds())
}
