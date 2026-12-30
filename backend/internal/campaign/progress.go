package campaign

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Progress counts the stored results of an approved campaign's deliveries. Accepted
// means that the provider took the message, not that a person received it.
type Progress struct {
	State    string    `json:"state"` // queued, sending, completed or completed_with_failures
	SMS      Tally     `json:"sms"`
	Email    Tally     `json:"email"`
	Outcomes []Outcome `json:"outcomes"` // why deliveries were not accepted
}

type Tally struct {
	Total    int `json:"total"`
	Pending  int `json:"pending"`
	Accepted int `json:"accepted"`
	Skipped  int `json:"skipped"`
	Failed   int `json:"failed"`
	Unknown  int `json:"unknown"`
	// Paused says that nothing is sent right now because the provider asked for a break
	// or does not answer. It is false once nothing is pending.
	Paused bool `json:"paused"`
}

type Outcome struct {
	Status string `json:"status"`
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func loadProgress(ctx context.Context, db querier, id string) (*Progress, error) {
	rows, err := db.Query(ctx, `
		SELECT channel, status, coalesce(reason, ''), count(*), bool_or(attempts > 0),
			coalesce(status = 'pending' AND (SELECT paused_until > now() FROM channel_pacing c WHERE c.channel = d.channel), false)
		FROM deliveries d WHERE campaign_id = $1::uuid
		GROUP BY 1, 2, 3 ORDER BY 2, 3, 1`, id)
	if err != nil {
		return nil, err
	}
	p := &Progress{Outcomes: []Outcome{}}
	started := false
	var channel string
	var o Outcome
	var attempted, paused bool
	_, err = pgx.ForEachRow(rows, []any{&channel, &o.Status, &o.Reason, &o.Count, &attempted, &paused}, func() error {
		started = started || attempted || o.Status != "pending"
		tally := &p.SMS
		if channel == "email" {
			tally = &p.Email
		}
		tally.Total += o.Count
		switch o.Status {
		case "pending":
			tally.Pending += o.Count
			tally.Paused = paused
			return nil // a pending row's reason is not a result
		case "accepted":
			tally.Accepted += o.Count
			return nil
		case "skipped":
			tally.Skipped += o.Count
		case "failed":
			tally.Failed += o.Count
		case "unknown":
			tally.Unknown += o.Count
		}
		if last := len(p.Outcomes) - 1; last >= 0 && p.Outcomes[last].Status == o.Status && p.Outcomes[last].Reason == o.Reason {
			p.Outcomes[last].Count += o.Count
		} else {
			p.Outcomes = append(p.Outcomes, o)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	switch {
	case p.SMS.Pending+p.Email.Pending > 0 && started:
		p.State = "sending"
	case p.SMS.Pending+p.Email.Pending > 0:
		p.State = "queued"
	case p.SMS.Failed+p.Email.Failed+p.SMS.Unknown+p.Email.Unknown > 0:
		p.State = "completed_with_failures"
	default:
		p.State = "completed" // skipping somebody who opted out is not a failure
	}
	return p, nil
}

func (p *Progress) done() bool { return p.SMS.Pending+p.Email.Pending == 0 }
