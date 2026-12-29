package delivery

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	slots       = 4 // requests at once per channel and worker
	maxAttempts = 5
	maxBackoff  = 30 * time.Second
)

// Worker sends approved deliveries. The zero durations mean the defaults.
type Worker struct {
	DB          *pgxpool.Pool
	ProviderURL string

	Lease        time.Duration // 30 seconds
	Poll         time.Duration // 500 milliseconds, while there is nothing to do
	Backoff      time.Duration // 2 seconds, doubled per attempt
	ReconcileFor time.Duration // 2 minutes of lookups before a result stays unknown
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
	w.ReconcileFor = cmp.Or(w.ReconcileFor, 2*time.Minute)
	r := &runner{w, queue{w.DB}, newClient(w.ProviderURL), map[string]*sync.Mutex{"sms": {}, "email": {}}}
	var wg sync.WaitGroup
	for channel := range r.pace {
		wg.Go(func() { r.run(ctx, channel) })
	}
	wg.Wait()
}

func (r *runner) run(ctx context.Context, channel string) {
	free := make(chan struct{}, slots)
	for range slots {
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
		jobs, err := r.claim(ctx, channel, n, r.Lease)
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
	if j.Uncertain {
		// Ask before anything else: the customer may already have the message.
		a, found, err := r.lookup(ctx, j.ID)
		switch {
		case found:
			return r.finish(ctx, j, "accepted", "", a)
		case err != nil:
			return r.unresolved(ctx, j, "provider_unreachable")
		case j.Attempts >= maxAttempts:
			return r.unresolved(ctx, j, "retries_exhausted")
		}
	}

	reason, err := r.start(ctx, j)
	switch {
	case errors.Is(err, errPaused) || ctx.Err() != nil:
		return r.release(ctx, j, 0, j.Uncertain)
	case err != nil:
		return err
	case reason != "" && j.Uncertain:
		// Never resend, but an earlier request may still be on its way.
		return r.unresolved(ctx, j, reason)
	case reason != "":
		return r.finish(ctx, j, "skipped", reason, acceptance{})
	}

	// The request has its own timeout and survives a shutdown.
	a, result, err := r.send(context.WithoutCancel(ctx), j)
	j.Attempts++
	if err != nil {
		slog.Warn("delivery attempt failed", "delivery", j.ID, "attempt", j.Attempts, "error", err)
	}
	switch {
	case result == accepted:
		return r.finish(ctx, j, "accepted", "", a)
	case result == ambiguous:
		return r.release(ctx, j, r.backoff(j), true)
	case j.Uncertain:
		// This attempt was turned down, but that proves nothing about an earlier one.
		return r.release(ctx, j, r.backoff(j), true)
	case result == rejected:
		return r.finish(ctx, j, "failed", "provider_rejected", acceptance{})
	case j.Attempts >= maxAttempts:
		return r.finish(ctx, j, "failed", "retries_exhausted", acceptance{})
	default:
		return r.release(ctx, j, r.backoff(j), false)
	}
}

// unresolved keeps asking for a while and then admits that the result is unknown.
func (r *runner) unresolved(ctx context.Context, j Job, reason string) error {
	if ctx.Err() != nil || j.Age < r.ReconcileFor {
		return r.release(ctx, j, r.backoff(j), true)
	}
	return r.finish(ctx, j, "unknown", reason, acceptance{})
}

func (r *runner) backoff(j Job) time.Duration {
	return min(r.Backoff<<max(j.Attempts-1, 0), maxBackoff)
}

var errPaused = errors.New("no permit in time")

// start waits for a permit and makes the final check. A permit that went stale in
// between is dropped, so a worker that was paused cannot release a burst.
func (r *runner) start(ctx context.Context, j Job) (reason string, err error) {
	r.pace[j.Channel].Lock()
	defer r.pace[j.Channel].Unlock()
	deadline := time.Now().Add(r.Lease / 6)
	for {
		if time.Now().After(deadline) {
			return "", errPaused
		}
		granted, wait, err := r.permit(ctx, j.Channel)
		if err != nil {
			return "", err // no permit, no request
		}
		if wait > 0 {
			sleep(ctx, min(wait, 250*time.Millisecond))
			continue
		}
		if reason, err = r.begin(ctx, j, granted); !errors.Is(err, errStale) {
			return reason, err
		}
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}
