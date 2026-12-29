package segment

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Recipient is a matched customer with channel eligibility. It never leaves the backend.
type Recipient struct {
	ID         int64
	FirstName  *string
	SMS, Email bool
}

// audienceSQL is fixed. Validated values are bound as parameters. NULL cart
// time and cart count (unknown) fail their comparisons and are excluded. Only the
// latest purchase is stored, so one recorded after $3 also excludes the customer.
const audienceSQL = `
SELECT id, first_name, sms_consent, email_consent
FROM customers
WHERE city = $1
  AND last_cart_addition_at BETWEEN $2 AND $3
  AND cart_item_count > 0
  AND (last_purchase_at IS NULL OR last_purchase_at < last_cart_addition_at)
ORDER BY id`

// Resolve returns the customers matching a rule at one instant.
func Resolve(ctx context.Context, db Querier, rule Rule, at time.Time) ([]Recipient, error) {
	rows, err := db.Query(ctx, audienceSQL, rule.City, rule.windowStart(at), at)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Recipient])
}

func (r Rule) windowStart(at time.Time) time.Time {
	return at.Add(-time.Duration(r.WindowDays) * 24 * time.Hour)
}
