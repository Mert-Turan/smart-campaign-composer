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

// minGap spaces the attempts of one channel to about 90 a second. The limit is 100.
const minGap = 11_112 * time.Microsecond

// Job is one claimed delivery.
type Job struct {
	ID         string // also the idempotency key
	CustomerID int64
	Channel    string
	Subject    string
	Body       string
	Token      string // proves the claim
	Attempts   int
	Uncertain  bool          // an earlier attempt may have been accepted
	Age        time.Duration // since the latest attempt
}

type queue struct{ db *pgxpool.Pool }

// claim leases due jobs. Workers skip each other's rows. An expired lease makes a job
// due again, so work of a crashed worker is found without a separate cleanup.
func (q queue) claim(ctx context.Context, channel string, limit int, lease time.Duration) ([]Job, error) {
	rows, err := q.db.Query(ctx, `
		WITH due AS MATERIALIZED (
			SELECT id FROM deliveries
			WHERE channel = $1 AND status = 'pending' AND available_at <= now()
			ORDER BY available_at LIMIT $2
			FOR UPDATE SKIP LOCKED
		)
		UPDATE deliveries d SET lease_token = gen_random_uuid(), available_at = clock_timestamp() + $3
		FROM due WHERE d.id = due.id
		RETURNING d.id::text, customer_id, channel, coalesce(subject, ''), body, lease_token::text, attempts, uncertain,
			coalesce(clock_timestamp() - attempted_at, interval '0')`, channel, limit, lease)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Job])
}

// permit takes the channel's next slot, or says how long to wait for it. The row lock
// makes slots unique across workers. The next slot counts from now and never from a
// missed one, so a pause cannot build up a burst.
func (q queue) permit(ctx context.Context, channel string) (granted time.Time, wait time.Duration, err error) {
	err = pgx.BeginFunc(ctx, q.db, func(tx pgx.Tx) error {
		var next time.Time
		if err := tx.QueryRow(ctx, "SELECT next_at FROM channel_pacing WHERE channel = $1 FOR UPDATE", channel).Scan(&next); err != nil {
			return err
		}
		// A new statement, so the clock is read after the lock was acquired.
		if err := tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&granted); err != nil {
			return err
		}
		if wait = next.Sub(granted); wait > 0 {
			return nil
		}
		_, err := tx.Exec(ctx, "UPDATE channel_pacing SET next_at = $2 WHERE channel = $1", channel, granted.Add(minGap))
		return err
	})
	return granted, max(wait, 0), err
}

var (
	errLost  = errors.New("the lease is no longer valid")
	errStale = errors.New("the permit is too old")
)

// begin is the last step before a request. One statement checks the lease, the permit's
// age, current consent and cart, and records that a request may now leave. It returns
// a reason if the message must not be sent.
func (q queue) begin(ctx context.Context, j Job, granted time.Time) (reason string, err error) {
	var fresh bool
	err = q.db.QueryRow(ctx, `
		WITH job AS (
			SELECT d.id, clock_timestamp() < $3::timestamptz + interval '100 milliseconds' AS fresh, coalesce(
				`+segment.DisqualifiedSQL+`,
				CASE WHEN NOT (CASE d.channel WHEN 'sms' THEN c.sms_consent ELSE c.email_consent END) THEN 'consent_withdrawn' END, '') AS reason
			FROM deliveries d
			JOIN campaigns p ON p.id = d.campaign_id
			LEFT JOIN customers c ON c.id = d.customer_id
			WHERE d.id = $1::uuid
		)
		UPDATE deliveries d SET
			attempts = attempts + (job.fresh AND job.reason = '')::integer,
			uncertain = uncertain OR (job.fresh AND job.reason = ''),
			attempted_at = CASE WHEN job.fresh AND job.reason = '' THEN clock_timestamp() ELSE attempted_at END
		FROM job
		WHERE d.id = job.id AND d.lease_token = $2::uuid AND d.status = 'pending' AND d.available_at > clock_timestamp() + $4
		RETURNING job.reason, job.fresh`, j.ID, j.Token, granted, 2*requestTimeout).Scan(&reason, &fresh)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "", errLost
	case err == nil && reason == "" && !fresh:
		return "", errStale
	}
	return reason, err
}

// finish records the final result. Without the current token it changes nothing.
func (q queue) finish(ctx context.Context, j Job, status, reason string, a acceptance) error {
	return q.update(ctx, `
		UPDATE deliveries SET status = $3, reason = nullif($4, ''), provider_id = nullif($5, ''),
			accepted_at = CASE WHEN $3 = 'accepted' THEN $6::timestamptz END,
			uncertain = $3 = 'unknown', finished_at = clock_timestamp(), lease_token = NULL
		WHERE id = $1::uuid AND lease_token = $2::uuid AND status = 'pending'`, j.ID, j.Token, status, reason, a.ID, a.AcceptedAt)
}

// release gives the job back for a later claim.
func (q queue) release(ctx context.Context, j Job, delay time.Duration, uncertain bool) error {
	return q.update(ctx, `
		UPDATE deliveries SET lease_token = NULL, available_at = clock_timestamp() + $3, uncertain = $4
		WHERE id = $1::uuid AND lease_token = $2::uuid AND status = 'pending'`, j.ID, j.Token, delay, uncertain)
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
