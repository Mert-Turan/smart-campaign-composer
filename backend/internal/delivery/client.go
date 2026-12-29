package delivery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

// requestTimeout stays well below the lease.
const requestTimeout = 5 * time.Second

// verdict is what a send request proved.
type verdict int

const (
	ambiguous verdict = iota // it may or may not have been accepted
	accepted
	refused  // certainly not accepted, and worth another try
	rejected // certainly not accepted, and it never will be
)

type acceptance struct {
	ID         string    `json:"id"`
	AcceptedAt time.Time `json:"accepted_at"`
}

type client struct {
	url  string
	http *http.Client
}

func newClient(url string) client {
	return client{url, &http.Client{
		Timeout:       requestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (c client) send(ctx context.Context, j Job) (acceptance, verdict, error) {
	body, err := json.Marshal(map[string]string{
		"channel": j.Channel, "recipient": fmt.Sprintf("synthetic-%d", j.CustomerID), "subject": j.Subject, "body": j.Body,
	})
	if err != nil {
		return acceptance{}, rejected, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url+"/messages", bytes.NewReader(body))
	if err != nil {
		return acceptance{}, rejected, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", j.ID)
	// net/http repeats a request with this header by itself when a connection breaks.
	// That attempt would skip the consent check and the rate limit. It needs GetBody.
	req.GetBody = nil
	res, err := c.http.Do(req)
	if err != nil {
		var dial *net.OpError
		if errors.As(err, &dial) && dial.Op == "dial" {
			return acceptance{}, refused, err // no connection, so nothing was sent
		}
		return acceptance{}, ambiguous, err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusOK || res.StatusCode == http.StatusCreated:
		if a, err := readAcceptance(res); err == nil {
			return a, accepted, nil
		} else {
			return a, ambiguous, err
		}
	case res.StatusCode == http.StatusTooManyRequests:
		return acceptance{}, refused, errors.New(res.Status)
	case res.StatusCode >= 400 && res.StatusCode < 500 && res.StatusCode != http.StatusRequestTimeout:
		return acceptance{}, rejected, errors.New(res.Status)
	default:
		return acceptance{}, ambiguous, errors.New(res.Status)
	}
}

// lookup asks for an earlier acceptance and never sends anything.
func (c client) lookup(ctx context.Context, key string) (a acceptance, found bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url+"/messages/"+key, nil)
	if err != nil {
		return a, false, err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return a, false, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
		a, err = readAcceptance(res)
		return a, err == nil, err
	case http.StatusNotFound:
		// A wrong address also answers 404. Only the provider's own answer counts.
		var answer struct{ Error string }
		if json.NewDecoder(io.LimitReader(res.Body, 4<<10)).Decode(&answer) == nil && answer.Error == "not_found" {
			return a, false, nil
		}
	}
	return a, false, errors.New(res.Status)
}

func readAcceptance(res *http.Response) (a acceptance, err error) {
	if err = json.NewDecoder(io.LimitReader(res.Body, 4<<10)).Decode(&a); err == nil && (a.ID == "" || a.AcceptedAt.IsZero()) {
		err = errors.New("incomplete acceptance")
	}
	return a, err
}
