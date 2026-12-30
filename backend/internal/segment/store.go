package segment

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"smartcampaign/internal/brief"
)

// The snapshot is written from the rows Resolve returned and reads no customer
// again, so the stored recipients are exactly the ones that were counted.
const insertRecipients = `
	INSERT INTO campaign_recipients (campaign_id, customer_id, first_name, sms, email)
	SELECT campaign.id, r.id, r.first_name, r.sms, r.email
	FROM campaign, unnest(@ids::bigint[], @names::text[], @sms::boolean[], @email::boolean[]) AS r (id, first_name, sms, email)
	WHERE r.sms OR r.email`

// saveSQL is one statement, so a campaign never exists without its audience.
const saveSQL = `
WITH campaign AS (
	INSERT INTO campaigns (brief, language, city, window_days, discount_basis_points, content_preferences, evaluated_at, matched_customers)
	VALUES (@brief, @language, @city, @days, @discount, @preferences, @at, @matched)
	RETURNING id
), audience AS (` + insertRecipients + `
)
SELECT id::text FROM campaign`

const replaceSQL = `
WITH campaign AS (
	UPDATE campaigns SET evaluated_at = @at, matched_customers = @matched, audience_version = audience_version + 1
	WHERE id = @campaign::uuid
	RETURNING id
)` + insertRecipients

func snapshotArgs(at time.Time, recipients []Recipient) pgx.NamedArgs {
	var ids []int64
	var names []*string
	var sms, email []bool
	for _, r := range recipients {
		ids, names, sms, email = append(ids, r.ID), append(names, r.FirstName), append(sms, r.SMS), append(email, r.Email)
	}
	return pgx.NamedArgs{"at": at, "matched": len(recipients), "ids": ids, "names": names, "sms": sms, "email": email}
}

// save records the reviewed audience, so later steps need only the campaign ID
// and never trust targeting, counts or an offer sent by the browser.
func save(ctx context.Context, db Querier, text string, found *interpretation, at time.Time, recipients []Recipient) (string, error) {
	args := snapshotArgs(at, recipients)
	args["brief"], args["language"] = text, brief.Language(text)
	args["city"], args["days"], args["discount"] = found.Rule.City, found.Rule.WindowDays, int(found.Rule.Percent)
	args["preferences"] = append([]string{}, found.Preferences...)
	rows, err := db.Query(ctx, saveSQL, args)
	if err != nil {
		return "", err
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowTo[string])
}

// Refresh evaluates the stored rule again at a new instant and replaces the snapshot.
// The caller holds the campaign's row lock and has checked that it is not approved.
func Refresh(ctx context.Context, tx pgx.Tx, id string, rule Rule, at time.Time) error {
	at = at.UTC().Truncate(time.Microsecond)
	recipients, err := Resolve(ctx, tx, rule, at)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM campaign_recipients WHERE campaign_id = $1::uuid", id); err != nil {
		return err
	}
	args := snapshotArgs(at, recipients)
	args["campaign"] = id
	_, err = tx.Exec(ctx, replaceSQL, args)
	return err
}

// DisqualifiedSQL says why a reviewed customer (c, NULL when deleted) must not get the
// reminder of campaign p anymore, or NULL. Only the latest purchase is stored, so one
// after the preview counts even if the cart was filled again since. Anything unknown
// disqualifies. Approval and every delivery attempt share this expression.
const DisqualifiedSQL = `CASE
	WHEN c.id IS NULL THEN 'customer_deleted'
	WHEN c.last_purchase_at >= c.last_cart_addition_at OR c.last_purchase_at > p.evaluated_at THEN 'purchased'
	WHEN c.last_cart_addition_at IS NULL OR c.cart_item_count IS NULL OR c.cart_item_count <= 0 THEN 'cart_unavailable'
END`

// Changes counts reviewed people for whom the snapshot no longer holds.
type Changes struct {
	LeftSegment      int `json:"left_segment"`
	ConsentWithdrawn int `json:"consent_withdrawn"`
	NameChanged      int `json:"name_changed"`
}

// CountFor is how long a reviewed audience stands although time moves its window on. In
// a large audience somebody leaves the window every few minutes, so a stricter check
// could ask for one refresh after another. Consent, carts and purchases get no such delay.
const CountFor = 15 * time.Minute

// Recheck returns the reviewed recipients and what changed for them since. Newly
// eligible people and channels are ignored: they were not reviewed, so they get nothing,
// and in a live shop they would otherwise block every approval.
func Recheck(ctx context.Context, tx pgx.Tx, id string, now time.Time) ([]Recipient, Changes, error) {
	rows, err := tx.Query(ctx, `
		SELECT r.customer_id, r.first_name, r.sms, r.email,
			`+DisqualifiedSQL+` IS NOT NULL OR c.city <> p.city
				OR c.last_cart_addition_at < CASE WHEN $2::timestamptz - p.evaluated_at > $3 THEN $2 ELSE p.evaluated_at END
					- make_interval(hours => 24 * p.window_days),
			(r.sms AND NOT c.sms_consent) OR (r.email AND NOT c.email_consent),
			r.first_name IS DISTINCT FROM c.first_name
		FROM campaign_recipients r
		JOIN campaigns p ON p.id = r.campaign_id
		LEFT JOIN customers c ON c.id = r.customer_id
		WHERE r.campaign_id = $1::uuid
		ORDER BY r.customer_id`, id, now, CountFor)
	if err != nil {
		return nil, Changes{}, err
	}
	var changes Changes
	recipients, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (r Recipient, err error) {
		var left, renamed bool
		var withdrawn *bool // NULL for a deleted customer
		if err = row.Scan(&r.ID, &r.FirstName, &r.SMS, &r.Email, &left, &withdrawn, &renamed); err != nil {
			return r, err
		}
		switch {
		case left:
			changes.LeftSegment++
		case withdrawn == nil || *withdrawn:
			changes.ConsentWithdrawn++
		case renamed:
			changes.NameChanged++
		}
		return r, nil
	})
	return recipients, changes, err
}
