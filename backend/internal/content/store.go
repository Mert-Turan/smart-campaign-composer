package content

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"smartcampaign/internal/percent"
)

// DB is satisfied by a pool and by a transaction.
type DB interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

type campaign struct {
	Input
	revision int // latest, 0 before the first draft
	approved bool
}

func loadCampaign(ctx context.Context, db DB, id string) (c campaign, found bool, err error) {
	rows, err := db.Query(ctx, `
		SELECT language, discount_basis_points, content_preferences, approved_at IS NOT NULL,
			(SELECT coalesce(max(revision), 0) FROM content_revisions WHERE campaign_id = campaigns.id)
		FROM campaigns WHERE id = $1::uuid`, id)
	if err != nil {
		return c, false, err
	}
	c, err = pgx.CollectExactlyOneRow(rows, func(row pgx.CollectableRow) (c campaign, err error) {
		var points int
		err = row.Scan(&c.Language, &points, &c.Preferences, &c.approved, &c.revision)
		c.Percent = percent.BasisPoints(points)
		return c, err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return c, false, nil
	}
	return c, err == nil, err
}

func loadRecipients(ctx context.Context, db DB, id string) ([]recipient, error) {
	rows, err := db.Query(ctx, "SELECT first_name, sms, email FROM campaign_recipients WHERE campaign_id = $1::uuid", id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[recipient])
}

// appendRevision stores content as base+1. It returns false when base is no longer
// the latest revision, so neither an edit nor a draft can overwrite work it did not see,
// and when the campaign is approved. Approval takes the same row lock: a write that
// waited for it finds approved_at set, and approval sees every write it waited for.
func appendRevision(ctx context.Context, db DB, id string, base int, source string, c Content) (bool, error) {
	rows, err := db.Query(ctx, `
		WITH draft AS (SELECT id FROM campaigns WHERE id = $1::uuid AND approved_at IS NULL FOR UPDATE)
		INSERT INTO content_revisions (campaign_id, revision, source, greeting, neutral_greeting, sms_body, email_subject, email_body)
		SELECT draft.id, $2::integer + 1, $3, $4, $5, $6, $7, $8 FROM draft
		WHERE (SELECT coalesce(max(revision), 0) FROM content_revisions WHERE campaign_id = $1::uuid) = $2::integer
		ON CONFLICT DO NOTHING
		RETURNING revision`,
		id, base, source, c.Greeting, c.NeutralGreeting, c.SMSBody, c.EmailSubject, c.EmailBody)
	if err != nil {
		return false, err
	}
	stored, err := pgx.CollectRows(rows, pgx.RowTo[int])
	return len(stored) == 1, err
}

// Latest returns the newest revision with its assignments, or nil before the first draft.
func Latest(ctx context.Context, db DB, id string) (*Revision, error) {
	number, c, err := latestRevision(ctx, db, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	recipients, err := loadRecipients(ctx, db, id)
	return &Revision{number, c, c.assign(recipients)}, err
}

func latestRevision(ctx context.Context, db DB, id string) (int, Content, error) {
	rows, err := db.Query(ctx, `
		SELECT revision, greeting, neutral_greeting, sms_body, email_subject, email_body
		FROM content_revisions WHERE campaign_id = $1::uuid ORDER BY revision DESC LIMIT 1`, id)
	if err != nil {
		return 0, Content{}, err
	}
	var revision int
	c, err := pgx.CollectExactlyOneRow(rows, func(row pgx.CollectableRow) (c Content, err error) {
		err = row.Scan(&revision, &c.Greeting, &c.NeutralGreeting, &c.SMSBody, &c.EmailSubject, &c.EmailBody)
		return c, err
	})
	return revision, c, err
}
