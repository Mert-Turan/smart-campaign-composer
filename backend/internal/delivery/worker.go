package delivery

import (
	"cmp"
	"context"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	maxRetries = 10 // unclear answers per delivery
	maxBackoff = time.Minute
	// minLookups must have failed before a delivery is given up, however old it is. The
	// time while no worker was running is no evidence.
	minLookups = 10
)

// Worker sends approved deliveries. The zero durations mean the defaults.
type Worker struct {
	DB          *pgxpool.Pool
	ProviderURL string
	Transport   http.RoundTripper // nil for the default. Tests watch requests here.

	Lease   time.Duration // 30 seconds
	Poll    time.Duration // 500 milliseconds, while there is nothing to do
	Backoff time.Duration // 2 seconds, doubled per unclear answer or failed lookup
	Pause   time.Duration // 1 second for the whole channel, doubled while the trouble lasts
	// Settle is how long after a request "not found" does not yet allow another one: 10
	// seconds. The request may still be on its way.
	Settle time.Duration
	// ReconcileFor is how long lookups continue when the provider does not know the
	// message and it must not be sent again: 2 minutes.
	ReconcileFor time.Duration
	// GiveUpAfter ends sending and unanswered lookups: 24 hours.
	GiveUpAfter time.Duration
}

type runner struct {
	Worker
	queue
	client
	pace map[string]*sync.Mutex // one waiter per channel. The limit itself is in PostgreSQL.
}

// Run works until ctx ends. It then stops claiming, lets open requests finish and
// returns the rest to the queue.
func (w Worker) Run(ctx context.Context) {
	w.Lease = cmp.Or(w.Lease, 30*time.Second)
	w.Poll = cmp.Or(w.Poll, 500*time.Millisecond)
	w.Backoff = cmp.Or(w.Backoff, 2*time.Second)
	w.Pause = cmp.Or(w.Pause, time.Second)
	w.Settle = cmp.Or(w.Settle, 10*time.Second)
	w.ReconcileFor = cmp.Or(w.ReconcileFor, 2*time.Minute)
	w.GiveUpAfter = cmp.Or(w.GiveUpAfter, 24*time.Hour)
	prepareMetrics()
	r := &runner{w, queue{w.DB}, newClient(w.ProviderURL, w.Transport), map[string]*sync.Mutex{"sms": {}, "email": {}}}
	var wg sync.WaitGroup
	for channel := range r.pace {
		wg.Go(func() { r.run(ctx, channel) })
	}
	wg.Wait()
}

func (r *runner) run(ctx context.Context, channel string) {
	free := make(chan struct{}, maxOpen)
	for range maxOpen {
		free <- struct{}{}
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		select {
		case <-ctx.Done():
			return
		case <-free:
		}
		n := 1
		for len(free) > 0 { // only this loop takes slots
			<-free
			n++
		}
		jobs, err := r.claim(ctx, channel, n, r.Lease, r.GiveUpAfter)
		if err != nil && ctx.Err() == nil {
			slog.Error("claiming deliveries failed", "error", err)
		}
		for _, j := range jobs {
			wg.Go(func() {
				defer func() { free <- struct{}{} }()
				if err := r.process(ctx, j); err != nil {
					// The lease expires and the next claim continues from what is stored.
					slog.Error("delivery was not completed", "delivery", j.ID, "error", err)
				}
			})
		}
		for range n - len(jobs) {
			free <- struct{}{}
		}
		if len(jobs) == 0 {
			sleep(ctx, r.Poll)
		}
	}
}

func (r *runner) process(ctx context.Context, j Job) error {
	if j.Reclaimed {
		reclaimed.WithLabelValues(j.Channel).Inc()
		slog.Warn("continuing the delivery of a worker that stopped", "delivery", j.ID)
	}
	expired := j.Waiting >= r.GiveUpAfter
	if j.Uncertain {
		// Ask before anything else: the customer may already have the message.
		a, found, err := r.lookup(ctx, j.ID)
		switch {
		case found:
			lookups.WithLabelValues(j.Channel, "found").Inc()
			return r.accepted(ctx, j, a)
		case ctx.Err() != nil:
			return r.release(ctx, j, 0)
		case err != nil:
			lookups.WithLabelValues(j.Channel, "failed").Inc()
			j.Lookups++
			slog.Warn("lookup failed", "delivery", j.ID, "lookup", j.Lookups, "error", err)
			if j.Age >= r.GiveUpAfter && j.Lookups >= minLookups {
				return r.finish(ctx, j, "unknown", "provider_unreachable", acceptance{})
			}
			return r.release(ctx, j, r.backoff(j.Lookups))
		}
		lookups.WithLabelValues(j.Channel, "not_found").Inc()
		switch {
		case j.Age < r.Settle:
			return r.release(ctx, j, r.Settle-j.Age)
		case expired:
			return r.unresolved(ctx, j, "expired")
		case j.Retries >= maxRetries:
			return r.unresolved(ctx, j, "retries_exhausted")
		}
	} else if expired {
		return r.finish(ctx, j, "failed", "expired", acceptance{})
	}

	p, wait, reason, err := r.start(ctx, j)
	switch {
	case err != nil && ctx.Err() == nil:
		return err
	case err != nil || wait > 0:
		return r.release(ctx, j, min(wait, maxBackoff))
	case reason != "" && j.Uncertain:
		// Never resend, but an earlier request may still be on its way.
		return r.unresolved(ctx, j, reason)
	case reason != "":
		return r.finish(ctx, j, "skipped", reason, acceptance{})
	}

	// The request has its own timeout and survives a shutdown.
	started := time.Now()
	a := r.send(context.WithoutCancel(ctx), j, p)
	countAnswer(j, a, time.Since(started))
	return r.record(ctx, j, p, a)
}

func (r *runner) accepted(ctx context.Context, j Job, a acceptance) error {
	err := r.finish(ctx, j, "accepted", "", a)
	if err == nil {
		deliverySeconds.WithLabelValues(j.Channel).Observe((j.Waiting + time.Since(j.claimed)).Seconds())
	}
	return err
}

// record stores what an attempt proved, for the delivery and for its channel.
func (r *runner) record(ctx context.Context, j Job, p permit, a answer) error {
	if a.verdict == unsent {
		slog.Warn("a slot was not used", "delivery", j.ID, "error", a.err)
		return r.release(ctx, j, 0) // j still counts only the earlier attempts
	}
	j.Attempts++
	j.Lookups = 0
	if a.err != nil {
		slog.Warn("delivery attempt failed", "delivery", j.ID, "attempt", j.Attempts, "error", a.err)
	}

	if a.verdict == ambiguous || a.verdict == unavailable {
		// Errors of the channel cost the delivery nothing. An unclear answer does,
		// because this message may be what the provider cannot handle.
		delay, began, err := r.pause(ctx, j.Channel, a.silent || a.verdict == unavailable, a.retryAfter, r.Pause)
		if err != nil {
			return err
		}
		if a.retryAfter == maxCooldown {
			slog.Error("the provider asked for an implausibly long pause", "channel", j.Channel, "honored", maxCooldown)
		}
		if began {
			cause := "backoff"
			if a.retryAfter > 0 {
				cause = "retry_after"
			}
			pauses.WithLabelValues(j.Channel, cause).Inc()
			slog.Warn("the channel is paused", "channel", j.Channel, "for", delay.Round(time.Millisecond), "cause", cause)
		}
		if a.verdict == ambiguous {
			j.Uncertain = true
			j.Retries++
			delay = r.backoff(j.Retries)
		}
		return r.release(ctx, j, min(delay, maxBackoff))
	}

	if p.testing {
		if err := r.healthy(ctx, j.Channel); err != nil {
			slog.Error("the channel stays limited", "channel", j.Channel, "error", err)
		}
	}
	switch {
	case a.verdict == accepted:
		return r.accepted(ctx, j, a.acceptance)
	case a.verdict == conflict:
		// Something else was accepted under this key. Sending again cannot help, and
		// nobody can say what the customer got.
		slog.Error("the provider has another message under this key", "delivery", j.ID)
		return r.finish(ctx, j, "unknown", "idempotency_conflict", acceptance{})
	case j.Uncertain:
		// This attempt was turned down, but that proves nothing about an earlier one.
		// Only lookups are left.
		j.Retries = maxRetries
		return r.release(ctx, j, r.backoff(1))
	default:
		return r.finish(ctx, j, "failed", "provider_rejected", acceptance{})
	}
}

// unresolved keeps asking for a while and then admits that the result is unknown. The
// provider has just answered that it does not know the message.
func (r *runner) unresolved(ctx context.Context, j Job, reason string) error {
	if ctx.Err() != nil || j.Age < r.ReconcileFor {
		return r.release(ctx, j, r.backoff(j.Retries+1))
	}
	return r.finish(ctx, j, "unknown", reason, acceptance{})
}

// backoff doubles with n, up to a minute, and spreads the retries over half of it.
func (r *runner) backoff(n int) time.Duration {
	d := min(r.Backoff<<min(max(n-1, 0), 10), maxBackoff)
	return d/2 + rand.N(d/2+1)
}

// start waits a moment for a slot. It returns a wait if the channel needs longer, and
// the job goes back to the queue before its lease ends.
func (r *runner) start(ctx context.Context, j Job) (p permit, wait time.Duration, reason string, err error) {
	deadline := time.Now().Add(r.Lease / 6)
	r.pace[j.Channel].Lock()
	defer r.pace[j.Channel].Unlock()
	for {
		if p, wait, reason, err = r.begin(ctx, j); err != nil || wait == 0 || time.Until(deadline) < wait {
			return p, wait, reason, err
		}
		sleep(ctx, wait)
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}
