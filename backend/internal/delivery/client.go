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
	"strconv"
	"strings"
	"time"
)

// requestTimeout stays well below the lease.
const requestTimeout = 5 * time.Second

// freshFor limits the time between taking a slot and starting the request, so a worker
// that was stopped in between does not send late.
const freshFor = 100 * time.Millisecond

// verdict is what a send request proved.
type verdict int

const (
	ambiguous   verdict = iota // it may or may not have been accepted
	accepted                   // the provider has the message
	unavailable                // certainly not accepted, and no message would be right now
	rejected                   // certainly not accepted, and this message never will be
	conflict                   // the provider has another message under this key
	unsent                     // no request was made
)

type answer struct {
	verdict    verdict
	acceptance acceptance
	silent     bool          // no HTTP response, or one that says the provider is down
	retryAfter time.Duration // zero without a usable value
	result     string        // for the metrics, one of results
	err        error
}

type acceptance struct {
	ID         string    `json:"id"`
	AcceptedAt time.Time `json:"accepted_at"`
}

type client struct {
	url  string
	http *http.Client
}

func newClient(url string, transport http.RoundTripper) client {
	return client{url, &http.Client{
		Timeout:       requestTimeout,
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (c client) send(ctx context.Context, j Job, p permit) answer {
	body, err := json.Marshal(map[string]string{
		"channel": j.Channel, "recipient": fmt.Sprintf("synthetic-%d", j.CustomerID), "subject": j.Subject, "body": j.Body,
	})
	if err != nil {
		return answer{verdict: rejected, result: "rejected", err: err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url+"/messages", bytes.NewReader(body))
	if err != nil {
		return answer{verdict: unavailable, silent: true, result: "no_connection", err: err} // a wrong address, not a wrong message
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", j.ID)
	// net/http repeats a request with this header by itself when a connection breaks.
	// That attempt would skip the consent check and the rate limit. It needs GetBody.
	req.GetBody = nil
	if late := time.Since(p.at); late > freshFor {
		return answer{verdict: unsent, err: fmt.Errorf("the slot was %s old", late.Round(time.Millisecond))}
	}
	res, err := c.http.Do(req)
	if err != nil {
		var dial *net.OpError
		if errors.As(err, &dial) && dial.Op == "dial" {
			return answer{verdict: unavailable, silent: true, result: "no_connection", err: err} // no connection, so nothing was sent
		}
		return answer{verdict: ambiguous, silent: true, result: "no_response", err: err}
	}
	defer res.Body.Close()
	return classify(res)
}

// classify holds the whole policy for HTTP answers. DECISIONS.md D6 explains it.
func classify(res *http.Response) answer {
	a := answer{err: errors.New(res.Status), result: "unclear"}
	switch code := res.StatusCode; {
	case code == http.StatusOK || code == http.StatusCreated:
		if a.acceptance, a.err = readAcceptance(res); a.err == nil {
			a.verdict, a.result = accepted, "accepted"
		}
	case code == http.StatusTooManyRequests:
		a.verdict, a.result, a.retryAfter = unavailable, "rate_limited", retryAfter(res.Header, time.Now())
	case code == http.StatusConflict:
		a.verdict, a.result = conflict, "conflict"
	case code == http.StatusBadRequest || code == http.StatusRequestEntityTooLarge ||
		code == http.StatusUnsupportedMediaType || code == http.StatusUnprocessableEntity:
		a.verdict, a.result = rejected, "rejected"
	case code >= 500:
		// It may have been accepted before the error. Gateways send Retry-After with 502 and
		// 504 too, and waiting is never wrong.
		a.silent, a.result, a.retryAfter = code == http.StatusServiceUnavailable, "server_error", retryAfter(res.Header, time.Now())
	case code == http.StatusRequestTimeout || code < 300:
		// Unclear as well.
	default:
		// 401, 403, 404, redirects and the like: our address or credentials are wrong.
		a.verdict, a.result = unavailable, "refused_access"
	}
	return a
}

// retryAfter reads both forms of the header. A date counts from the provider's own
// clock if it sent one. Anything unusable or already over returns zero.
func retryAfter(h http.Header, now time.Time) time.Duration {
	value := strings.TrimSpace(h.Get("Retry-After"))
	if value != "" && strings.Trim(value, "0123456789") == "" {
		seconds, err := strconv.ParseInt(value, 10, 64)
		if err != nil || seconds > int64(maxCooldown/time.Second) {
			return maxCooldown
		}
		return time.Duration(seconds) * time.Second
	}
	at, err := http.ParseTime(value)
	if err != nil {
		return 0
	}
	if date, err := http.ParseTime(h.Get("Date")); err == nil {
		now = date
	}
	return min(max(at.Sub(now), 0), maxCooldown)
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
