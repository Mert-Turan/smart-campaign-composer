// Package campaign reviews, approves and follows stored campaigns.
package campaign

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaign/internal/content"
	"smartcampaign/internal/percent"
	"smartcampaign/internal/segment"
)

type Service struct {
	DB  *pgxpool.Pool
	Now func() time.Time
	// Closing ends open progress streams, so they do not delay a shutdown.
	Closing <-chan struct{}
}

// Review is everything a marketer approves, read from the database. It holds
// counts and copy, never a customer.
type Review struct {
	CampaignID      string            `json:"campaign_id"`
	State           string            `json:"state"`
	Brief           string            `json:"brief"`
	Preview         *segment.Preview  `json:"preview"`
	AudienceVersion int               `json:"audience_version"`
	Content         *content.Revision `json:"content"` // the latest, null before the first draft
	ApprovedAt      *time.Time        `json:"approved_at"`
	Progress        *Progress         `json:"progress"` // null before approval
}

// Error is safe to return to the marketer.
type Error struct {
	Code     string           `json:"code"`
	Message  string           `json:"message"`
	Revision int              `json:"revision,omitempty"` // the latest or the approved one
	Changes  *segment.Changes `json:"changes,omitempty"`
}

func (e *Error) Error() string { return e.Code }

var (
	errRequest  = &Error{Code: "invalid_request", Message: "The request is malformed."}
	errNotFound = &Error{Code: "campaign_not_found", Message: "This campaign does not exist."}
	errStorage  = &Error{Code: "campaign_unavailable", Message: "The campaign could not be loaded or changed."}
	errNoDraft  = &Error{Code: "content_missing", Message: "This campaign has no saved messages yet."}
	errInvalid  = &Error{Code: "invalid_content", Message: "The saved messages no longer pass validation. Edit and save them again."}
	errEmpty    = &Error{Code: "audience_empty", Message: "Nobody in this audience can be messaged."}
	errReviewed = &Error{Code: "audience_changed", Message: "The audience was refreshed since you reviewed it."}
)

type stored struct {
	brief            string
	rule             segment.Rule
	preferences      []string
	evaluatedAt      time.Time
	matched          int
	audienceVersion  int
	approvedRevision *int
	approvedAt       *time.Time
}

// load reads the campaign row. With lock it also stops revision writers, audience
// refreshes and other approvals until the transaction ends.
func load(ctx context.Context, tx pgx.Tx, id string, lock bool) (stored, error) {
	sql := `SELECT brief, city, window_days, discount_basis_points, content_preferences, evaluated_at,
			matched_customers, audience_version, approved_revision, approved_at
		FROM campaigns WHERE id = $1::uuid`
	if lock {
		sql += " FOR UPDATE"
	}
	var c stored
	var points int
	err := tx.QueryRow(ctx, sql, id).Scan(&c.brief, &c.rule.City, &c.rule.WindowDays, &points, &c.preferences, &c.evaluatedAt,
		&c.matched, &c.audienceVersion, &c.approvedRevision, &c.approvedAt)
	c.rule.Percent = percent.BasisPoints(points)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, errNotFound
	}
	return c, err
}

// Review reads the campaign from one database snapshot.
func (s *Service) Review(ctx context.Context, id string) (*Review, error) {
	var review *Review
	err := pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		c, err := load(ctx, tx, id, false)
		if err != nil {
			return err
		}
		counts := segment.Counts{MatchedCustomers: c.matched}
		if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE sms), count(*) FILTER (WHERE email)
			FROM campaign_recipients WHERE campaign_id = $1::uuid`, id).Scan(&counts.EligibleSMS, &counts.EligibleEmail); err != nil {
			return err
		}
		counts.PlannedDeliveries = counts.EligibleSMS + counts.EligibleEmail
		review = &Review{
			CampaignID: id, Brief: c.brief, AudienceVersion: c.audienceVersion, ApprovedAt: c.approvedAt, State: "draft",
			Preview: segment.Describe(c.rule, c.preferences, c.evaluatedAt.UTC(), counts),
		}
		if review.Preview.Status == "eligible" {
			review.Preview.CampaignID = id
		}
		// After approval nothing is newer than the approved revision.
		if review.Content, err = content.Latest(ctx, tx, id); err != nil || c.approvedAt == nil {
			return err
		}
		if review.Progress, err = loadProgress(ctx, tx, id); err == nil {
			review.State = review.Progress.State
		}
		return err
	})
	return review, err
}

// RefreshAudience evaluates the stored rule again, without a model call, after
// approval found that the reviewed audience changed. The result needs a new review.
func (s *Service) RefreshAudience(ctx context.Context, id string, version int) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		c, err := load(ctx, tx, id, true)
		switch {
		case err != nil:
			return err
		case c.approvedAt != nil:
			return approved(c)
		case c.audienceVersion != version:
			return nil // already refreshed. The response shows the newer audience.
		}
		return segment.Refresh(ctx, tx, id, c.rule, s.Now())
	})
}

func approved(c stored) *Error {
	return &Error{Code: "campaign_approved", Message: "This campaign is already approved and can no longer change.", Revision: *c.approvedRevision}
}

// Approve freezes one reviewed revision and audience and creates every delivery, or
// does nothing. The campaign's row lock orders it with every other change to the
// campaign, and it reads their results only after it has the lock. Repeating an
// approval that succeeded succeeds again without creating anything.
func (s *Service) Approve(ctx context.Context, id string, revision, version int) error {
	created, err := s.approve(ctx, id, revision, version)
	var known *Error
	switch {
	case errors.As(err, &known):
		approvals.WithLabelValues(known.Code).Inc()
	case err != nil:
		approvals.WithLabelValues(errStorage.Code).Inc()
	case created == 0:
		approvals.WithLabelValues("repeated").Inc()
	default:
		approvals.WithLabelValues("approved").Inc()
		slog.Info("campaign approved", "campaign", id, "revision", revision, "deliveries", created)
	}
	return err
}

// approve returns how many deliveries it created: none for a repeated approval.
func (s *Service) approve(ctx context.Context, id string, revision, version int) (created int, err error) {
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		c, err := load(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if c.approvedAt != nil {
			if *c.approvedRevision == revision && c.audienceVersion == version {
				return nil
			}
			return approved(c)
		}
		latest, err := content.Latest(ctx, tx, id)
		switch {
		case err != nil:
			return err
		case latest == nil:
			return errNoDraft
		case latest.Revision != revision:
			return &Error{Code: "content_changed", Message: "Newer messages were saved since you reviewed them.", Revision: latest.Revision}
		case c.audienceVersion != version:
			return errReviewed
		}
		if problems := latest.Content.Check(c.rule.Percent); len(problems) > 0 {
			slog.Error("stored content refused at approval", "campaign", id, "problems", problems)
			return errInvalid
		}
		recipients, changes, err := segment.Recheck(ctx, tx, id, s.Now())
		if err != nil {
			return err
		}
		if len(recipients) == 0 {
			return errEmpty
		}
		if changes != (segment.Changes{}) {
			return &Error{Code: "audience_changed", Message: "Some customers changed since you reviewed the audience.", Changes: &changes}
		}
		if created, err = enqueue(ctx, tx, id, latest.Content, recipients); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE campaigns SET approved_revision = $2, approved_at = now() WHERE id = $1::uuid", id, revision)
		return err
	})
	return created, err
}

// enqueue stores the final text of every message. Nothing renders it again later.
func enqueue(ctx context.Context, tx pgx.Tx, id string, c content.Content, recipients []segment.Recipient) (int, error) {
	var customers []int64
	var channels, variants, bodies []string
	var subjects []*string
	add := func(customer int64, channel string, subject *string, m content.Message) {
		customers, channels, subjects = append(customers, customer), append(channels, channel), append(subjects, subject)
		variants, bodies = append(variants, m.Variant), append(bodies, m.Body)
	}
	for _, r := range recipients {
		if r.SMS {
			add(r.ID, "sms", nil, c.SMS(r.FirstName))
		}
		if r.Email {
			add(r.ID, "email", &c.EmailSubject, c.Email(r.FirstName))
		}
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO deliveries (campaign_id, customer_id, channel, variant, subject, body)
		SELECT $1::uuid, * FROM unnest($2::bigint[], $3::text[], $4::text[], $5::text[], $6::text[])`,
		id, customers, channels, variants, subjects, bodies)
	if err == nil && tag.RowsAffected() != int64(len(customers)) {
		err = fmt.Errorf("created %d of %d deliveries", tag.RowsAffected(), len(customers))
	}
	return len(customers), err
}
