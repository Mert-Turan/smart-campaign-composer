package campaign

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var approvals = promauto.NewCounterVec(prometheus.CounterOpts{
	Name: "smartcampaign_approvals_total",
	Help: "Approval requests: approved, repeated (already approved the same way) or the reason of a refusal.",
}, []string{"result"})

func stateDesc(name, help string, labels ...string) *prometheus.Desc {
	return prometheus.NewDesc("smartcampaign_"+name, help, labels, nil)
}

var (
	campaignsDesc   = stateDesc("campaigns", "Stored campaigns: draft or approved.", "state")
	deliveriesDesc  = stateDesc("deliveries", "Logical deliveries by stored status, one per person and channel however often it was tried.", "channel", "status")
	attemptsDesc    = stateDesc("delivery_attempts", "Attempts over all deliveries, repeats included. Each is recorded just before its request, so a worker killed in between leaves one that was never sent.", "channel")
	repeatsDesc     = stateDesc("delivery_repeated_attempts", "Attempts beyond the first one of each delivery. Part of the attempts.", "channel")
	unresolvedDesc  = stateDesc("deliveries_unresolved", "Pending deliveries that may already have been accepted and need a lookup.", "channel")
	oldestDueDesc   = stateDesc("queue_oldest_due_seconds", "How long the oldest due delivery has been waiting for a worker or a slot. 0 when nothing is due.", "channel")
	pauseRemainDesc = stateDesc("channel_pause_remaining_seconds", "Remaining pause of a channel. 0 when it is open.", "channel")
)

// Collector reads the stored state on every scrape. It survives restarts and is the same
// on every API process, so these values must not be added up over replicas.
type Collector struct{ DB *pgxpool.Pool }

func (Collector) Describe(descs chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{campaignsDesc, deliveriesDesc, attemptsDesc, repeatsDesc, unresolvedDesc, oldestDueDesc, pauseRemainDesc} {
		descs <- d
	}
}

// Collect reports nothing it could not read: old or zero values would look like facts.
func (c Collector) Collect(metrics chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Every combination has a row, so a count of zero is shown.
	rows, err := c.DB.Query(ctx, `
		SELECT 'deliveries', channel, status, count(d.id)::float8, coalesce(sum(attempts), 0)::float8,
			coalesce(sum(greatest(attempts - 1, 0)), 0)::float8, count(*) FILTER (WHERE status = 'pending' AND uncertain)::float8,
			coalesce(extract(epoch FROM now() - min(available_at) FILTER (WHERE status = 'pending' AND available_at <= now())), 0)::float8
		FROM unnest(ARRAY['sms', 'email']) channel
		CROSS JOIN unnest(ARRAY['pending', 'accepted', 'skipped', 'failed', 'unknown']) status
		LEFT JOIN deliveries d USING (channel, status)
		GROUP BY channel, status
		UNION ALL
		SELECT 'channel', channel, '', greatest(extract(epoch FROM paused_until - now()), 0)::float8, 0, 0, 0, 0 FROM channel_pacing
		UNION ALL
		SELECT 'campaigns', '', s, count(c.id)::float8, 0, 0, 0, 0
		FROM unnest(ARRAY['draft', 'approved']) s
		LEFT JOIN campaigns c ON (c.approved_at IS NOT NULL) = (s = 'approved')
		GROUP BY s`)
	type totals struct{ attempts, repeats, unresolved, oldest float64 }
	channels := map[string]*totals{"sms": {}, "email": {}}
	var found []prometheus.Metric
	gauge := func(d *prometheus.Desc, value float64, labels ...string) {
		found = append(found, prometheus.MustNewConstMetric(d, prometheus.GaugeValue, value, labels...))
	}
	if err == nil {
		var kind, channel, status string
		var n, attempts, repeats, unresolved, oldest float64
		_, err = pgx.ForEachRow(rows, []any{&kind, &channel, &status, &n, &attempts, &repeats, &unresolved, &oldest}, func() error {
			switch kind {
			case "campaigns":
				gauge(campaignsDesc, n, status)
			case "channel":
				gauge(pauseRemainDesc, n, channel)
			case "deliveries":
				gauge(deliveriesDesc, n, channel, status)
				t := channels[channel]
				t.attempts += attempts
				t.repeats += repeats
				t.unresolved += unresolved
				t.oldest = max(t.oldest, oldest)
			}
			return nil
		})
	}
	if err != nil {
		slog.Error("reading the state for metrics failed", "error", err)
		return
	}
	for channel, t := range channels {
		gauge(attemptsDesc, t.attempts, channel)
		gauge(repeatsDesc, t.repeats, channel)
		gauge(unresolvedDesc, t.unresolved, channel)
		gauge(oldestDueDesc, t.oldest, channel)
	}
	for _, m := range found {
		metrics <- m
	}
}
