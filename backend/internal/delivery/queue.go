// Package delivery sends approved messages. PostgreSQL holds the queue, the leases
// and the rate limit, so any number of workers can share the work and none of them
// keeps anything in memory that a restart could lose.
package delivery

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaign/internal/segment"
)

const (
	// minGap allows 80 attempts a second per channel. The limit is 100.
	minGap = 12500 * time.Microsecond
	// maxOpen limits the open requests per channel over all workers. A network that holds
	// requests and releases them together can add at most these to one second's 80.
	maxOpen = 10
	// openAfter bad answers in a row, a channel is tested with one request at a time.
	openAfter = 3
	// maxCooldown is the longest Retry-After we believe. It covers a monthly quota. Anything
	// longer is taken for a mistake, which must not silence a channel for years.
	maxCooldown = 30 * 24 * time.Hour
	maxPause    = time.Minute
)

// Job is one claimed delivery.
type Job struct {
	ID         string // also the idempotency key
	CustomerID int64
	Channel    string
	Subject    string
	Body       string
	Token      string        // proves the claim
	Attempts   int           // requests that were sent
	Retries    int           // those that used up the retry budget
	Lookups    int           // failed ones since the latest request
	Uncertain  bool          // an earlier attempt may have been accepted
	Age        time.Duration // since the latest attempt
	Waiting    time.Duration // since the approval
	Reclaimed  bool          // from a worker whose lease ended without a result

	claimed time.Time
}

type queue struct{ db *pgxpool.Pool }

// claim leases due jobs. Workers skip each other's rows. An expired lease makes a job
// due again, so work of a crashed worker is found without a separate cleanup. While the
// channel is paused, only deliveries that need no send are due: uncertain ones, for a
// lookup, and expired ones, which must not wait for the end of a long pause.
func (q queue) claim(ctx context.Context, channel string, limit int, lease, expiry time.Duration) ([]Job, error) {
	// A shutdown during the query could claim jobs that nobody releases until the lease ends.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	rows, err := q.db.Query(ctx, `
		WITH due AS MATERIALIZED (
			SELECT id, lease_token IS NOT NULL AS reclaimed FROM deliveries
			WHERE channel = $1 AND status = 'pending' AND available_at <= now()
				AND (uncertain OR created_at <= now() - $4::interval OR EXISTS (SELECT FROM channel_pacing WHERE channel = $1 AND paused_until <= clock_timestamp()))
			ORDER BY available_at LIMIT $2
			FOR UPDATE SKIP LOCKED
		)
		UPDATE deliveries d SET lease_token = gen_random_uuid(), available_at = clock_timestamp() + $3
		FROM due WHERE d.id = due.id
		RETURNING d.id::text, customer_id, channel, coalesce(subject, ''), body, lease_token::text,
			attempts, retries_used, lookups, uncertain,
			coalesce(clock_timestamp() - attempted_at, interval '0'), clock_timestamp() - created_at, due.reclaimed`, channel, limit, lease, expiry)
	if err != nil {
		return nil, err
	}
	jobs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Job])
	for i := range jobs {
		jobs[i].claimed = time.Now()
	}
	return jobs, err
}

var errLost = errors.New("the lease is no longer valid")

// permit is the right to send one request now.
type permit struct {
	at      time.Time // on this machine's clock, before the slot was taken
	testing bool      // the channel had trouble, and this request shows whether it is over
}

// begin is the only way to a request. One transaction holds the channel's row and takes
// the next slot, makes the final check of lease, consent and cart, and records that a
// request may now leave. There is no permit that could outlive a pause or the check.
// It returns how long to wait instead, or a reason why the message must not be sent.
func (q queue) begin(ctx context.Context, j Job) (p permit, wait time.Duration, reason string, err error) {
	err = pgx.BeginFunc(ctx, q.db, func(tx pgx.Tx) error {
		var next time.Time
		var trouble, open int
		if err := tx.QueryRow(ctx, "SELECT greatest(next_at, paused_until), trouble FROM channel_pacing WHERE channel = $1 FOR UPDATE",
			j.Channel).Scan(&next, &trouble); err != nil {
			return err
		}
		p = permit{time.Now(), trouble > 0}
		// A new statement, so the clock is read after the lock was acquired.
		var now time.Time
		if err := tx.QueryRow(ctx, `SELECT clock_timestamp(), count(*) FROM deliveries
			WHERE channel = $1 AND sending_until > clock_timestamp()`, j.Channel).Scan(&now, &open); err != nil {
			return err
		}
		limit := maxOpen
		if trouble >= openAfter {
			limit = 1
		}
		if wait = next.Sub(now); wait > 0 {
			return nil
		}
		if open >= limit {
			wait = 10 * time.Millisecond
			return nil
		}
		wait = 0
		err := tx.QueryRow(ctx, `
			WITH job AS (
				SELECT d.id, coalesce(
					`+segment.DisqualifiedSQL+`,
					CASE WHEN NOT (CASE d.channel WHEN 'sms' THEN c.sms_consent ELSE c.email_consent END) THEN 'consent_withdrawn' END, '') AS reason
				FROM deliveries d
				JOIN campaigns p ON p.id = d.campaign_id
				LEFT JOIN customers c ON c.id = d.customer_id
				WHERE d.id = $1::uuid
			)
			UPDATE deliveries d SET
				attempts = attempts + (job.reason = '')::integer,
				uncertain = uncertain OR job.reason = '',
				lookups = CASE WHEN job.reason = '' THEN 0 ELSE lookups END,
				attempted_at = CASE WHEN job.reason = '' THEN $4 ELSE attempted_at END,
				sending_until = CASE WHEN job.reason = '' THEN $4 + $3 / 2 + interval '1 second' END
			FROM job
			WHERE d.id = job.id AND d.lease_token = $2::uuid AND d.status = 'pending' AND d.available_at > $4::timestamptz + $3::interval
			RETURNING job.reason`, j.ID, j.Token, 2*requestTimeout, now).Scan(&reason)
		if errors.Is(err, pgx.ErrNoRows) {
			return errLost
		}
		if err != nil || reason != "" {
			return err
		}
		// The next slot counts from now and never from a missed one, so a stop cannot
		// build up a burst.
		_, err = tx.Exec(ctx, "UPDATE channel_pacing SET next_at = $2 WHERE channel = $1", j.Channel, now.Add(minGap))
		return err
	})
	return p, wait, reason, err
}

// pause stops a channel for all workers. It returns for how long, and whether this answer
// began the pause. A bad answer counts once per pause, however many open requests fail together. Without a Retry-After the
// pause doubles. A single server error pauses nothing until openAfter in a row.
func (q queue) pause(ctx context.Context, channel string, atOnce bool, asked, base time.Duration) (d time.Duration, began bool, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	least := 0
	if atOnce {
		least = openAfter
	}
	err = q.db.QueryRow(ctx, `
		WITH old AS (SELECT channel, paused_until > clock_timestamp() AS paused, trouble FROM channel_pacing WHERE channel = $1 FOR UPDATE),
		new AS (SELECT channel, CASE WHEN paused THEN trouble ELSE greatest(trouble + 1, $2) END AS trouble, paused FROM old)
		UPDATE channel_pacing c SET trouble = new.trouble, paused_until = greatest(c.paused_until, clock_timestamp() + CASE
			WHEN $3::interval > interval '0' THEN $3
			WHEN new.paused OR new.trouble < $6 THEN interval '0'
			ELSE least($4::interval * 2 ^ least(new.trouble - $6, 20), $5) * (1 + random() / 4) END)
		FROM new WHERE c.channel = new.channel
		RETURNING greatest(c.paused_until - clock_timestamp(), interval '0'), NOT new.paused AND c.paused_until > clock_timestamp()`,
		channel, least, asked, base, maxPause, openAfter).Scan(&d, &began)
	return d, began, err
}

// healthy opens the channel again after a definite answer.
func (q queue) healthy(ctx context.Context, channel string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, err := q.db.Exec(ctx, "UPDATE channel_pacing SET trouble = 0 WHERE channel = $1 AND paused_until <= clock_timestamp()", channel)
	return err
}

// finish records the final result. Without the current token it changes nothing.
func (q queue) finish(ctx context.Context, j Job, status, reason string, a acceptance) error {
	return q.update(ctx, `
		UPDATE deliveries SET status = $3, reason = nullif($4, ''), provider_id = nullif($5, ''),
			accepted_at = CASE WHEN $3 = 'accepted' THEN $6::timestamptz END,
			uncertain = $3 = 'unknown', finished_at = clock_timestamp(), lease_token = NULL, sending_until = NULL,
			retries_used = $7, lookups = $8
		WHERE id = $1::uuid AND lease_token = $2::uuid AND status = 'pending'`,
		j.ID, j.Token, status, reason, a.ID, a.AcceptedAt, j.Retries, j.Lookups)
}

// release gives the job back, as it is now, for a later claim.
func (q queue) release(ctx context.Context, j Job, delay time.Duration) error {
	return q.update(ctx, `
		UPDATE deliveries SET lease_token = NULL, available_at = clock_timestamp() + $3, sending_until = NULL,
			attempts = $4, uncertain = $5, retries_used = $6, lookups = $7
		WHERE id = $1::uuid AND lease_token = $2::uuid AND status = 'pending'`,
		j.ID, j.Token, delay, j.Attempts, j.Uncertain, j.Retries, j.Lookups)
}

func (q queue) update(ctx context.Context, sql string, args ...any) error {
	// A shutdown must not lose a result that is already known.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	tag, err := q.db.Exec(ctx, sql, args...)
	if err == nil && tag.RowsAffected() == 0 {
		return errLost
	}
	return err
}
