package delivery

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// These count what this process did, so they start at zero with it, and the sum over all
// workers is the total. What is stored about deliveries is in campaign.Collector.
var (
	responses = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "smartcampaign_provider_responses_total",
		Help: "Send requests by what came back. Each request counts once, so the sum is the number of requests.",
	}, []string{"channel", "result"})
	retries = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "smartcampaign_delivery_retries_total",
		Help: "Send requests that repeated an earlier one of the same delivery. Also part of the responses.",
	}, []string{"channel"})
	requestSeconds = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name: "smartcampaign_provider_request_seconds",
		Help: "Duration of send requests.",
	}, []string{"channel"})
	lookups = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "smartcampaign_reconciliation_lookups_total",
		Help: "Questions to the provider whether it has an uncertain delivery. They never send.",
	}, []string{"channel", "result"})
	pauses = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "smartcampaign_channel_pauses_total",
		Help: "Pauses this worker began, because of Retry-After or by its own backoff.",
	}, []string{"channel", "cause"})
	unusedSlots = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "smartcampaign_unused_slots_total",
		Help: "Rate limit slots given back because too much time had passed. Nothing was sent.",
	}, []string{"channel"})
	reclaimed = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "smartcampaign_reclaimed_deliveries_total",
		Help: "Deliveries taken over after the lease of another claim ended without a result.",
	}, []string{"channel"})
	deliverySeconds = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "smartcampaign_delivery_seconds",
		Help:    "Time from approval until the acceptance was recorded, once per accepted delivery.",
		Buckets: []float64{.5, 1, 2.5, 5, 10, 30, 60, 300, 1800, 7200, 43200, 86400},
	}, []string{"channel"})
)

// results are all values of answer.result for requests that were sent.
var results = []string{"accepted", "rate_limited", "server_error", "no_connection", "no_response", "refused_access", "rejected", "conflict", "unclear"}

// prepareMetrics shows every series from the start, so "none" differs from "not measured".
func prepareMetrics() {
	for _, channel := range []string{"sms", "email"} {
		for _, result := range results {
			responses.WithLabelValues(channel, result)
		}
		for _, result := range []string{"found", "not_found", "failed"} {
			lookups.WithLabelValues(channel, result)
		}
		for _, cause := range []string{"retry_after", "backoff"} {
			pauses.WithLabelValues(channel, cause)
		}
		for _, counter := range []*prometheus.CounterVec{retries, unusedSlots, reclaimed} {
			counter.WithLabelValues(channel)
		}
		requestSeconds.WithLabelValues(channel)
		deliverySeconds.WithLabelValues(channel)
	}
}

// countAnswer runs before the attempt is recorded, so j still counts only the earlier ones.
func countAnswer(j Job, a answer, took time.Duration) {
	if a.verdict == unsent {
		unusedSlots.WithLabelValues(j.Channel).Inc()
		return
	}
	responses.WithLabelValues(j.Channel, a.result).Inc()
	requestSeconds.WithLabelValues(j.Channel).Observe(took.Seconds())
	if j.Attempts > 0 {
		retries.WithLabelValues(j.Channel).Inc()
	}
}
