package segment

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"smartcampaign/internal/brief"
)

// saveSQL is one statement, so a campaign never exists without its audience.
const saveSQL = `
WITH campaign AS (
	INSERT INTO campaigns (brief, language, city, window_days, discount_basis_points, content_preferences, evaluated_at)
	VALUES ($1, $2, $3, $4, $5, $6, $7)
	RETURNING id
), audience AS (
	INSERT INTO campaign_recipients (campaign_id, customer_id, first_name, sms, email)
	SELECT campaign.id, customers.id, customers.first_name, r.sms, r.email
	FROM campaign, unnest($8::bigint[], $9::boolean[], $10::boolean[]) AS r (id, sms, email)
	JOIN customers ON customers.id = r.id
	WHERE r.sms OR r.email
)
SELECT id::text FROM campaign`

// save records the reviewed audience, so later steps need only the campaign ID
// and never trust targeting, counts or an offer sent by the browser.
func save(ctx context.Context, db Querier, text string, found *interpretation, at time.Time, recipients []Recipient) (string, error) {
	var ids []int64
	var sms, email []bool
	for _, r := range recipients {
		ids, sms, email = append(ids, r.ID), append(sms, r.SMS), append(email, r.Email)
	}
	rule := found.Rule
	rows, err := db.Query(ctx, saveSQL, text, brief.Language(text), rule.City, rule.WindowDays, int(rule.Percent),
		append([]string{}, found.Preferences...), at, ids, sms, email)
	if err != nil {
		return "", err
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowTo[string])
}
