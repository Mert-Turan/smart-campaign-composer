package delivery

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	date := func(d time.Duration) string { return now.Add(d).Format(http.TimeFormat) }
	for _, tc := range []struct {
		value, date string
		want        time.Duration
	}{
		{"60", "", time.Minute},
		{" 5 ", "", 5 * time.Second},
		{date(90 * time.Second), "", 90 * time.Second},
		{date(90 * time.Second), date(30 * time.Second), time.Minute}, // the provider's clock is ahead of ours
		{"Monday, 28-Dec-26 09:00:10 GMT", "", 10 * time.Second},      // the obsolete form of RFC 9110
		{date(-time.Minute), "", 0},                                   // already over
		{"0", "", 0},
		{"", "", 0},
		{"-5", "", 0},
		{"1.5", "", 0},
		{"soon", "", 0},
		{"86400", "", maxCooldown},
		{"99999999999999999999999", "", maxCooldown},
		{date(1000 * time.Hour), "", maxCooldown},
	} {
		h := http.Header{}
		h.Set("Retry-After", tc.value)
		if tc.date != "" {
			h.Set("Date", tc.date)
		}
		if got := retryAfter(h, now); got != tc.want {
			t.Errorf("Retry-After %q, Date %q: got %s, want %s", tc.value, tc.date, got, tc.want)
		}
	}
}

func TestClassify(t *testing.T) {
	const good = `{"id":"p1","accepted_at":"2026-12-28T09:00:00Z"}`
	for _, tc := range []struct {
		status int
		body   string
		want   verdict
		silent bool
	}{
		{200, good, accepted, false},
		{201, good, accepted, false},
		{200, `{}`, ambiguous, false},
		{201, `<html>`, ambiguous, false},
		{202, good, ambiguous, false},
		{302, "", unavailable, false},
		{400, "", rejected, false},
		{401, "", unavailable, false},
		{403, "", unavailable, false},
		{404, `{"error":"not_found"}`, unavailable, false},
		{408, "", ambiguous, false},
		{409, "", conflict, false},
		{413, "", rejected, false},
		{422, "", rejected, false},
		{429, "", unavailable, false},
		{500, "", ambiguous, false},
		{502, "", ambiguous, false},
		{503, "", ambiguous, true},
	} {
		a := classify(&http.Response{StatusCode: tc.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(tc.body))})
		if a.verdict != tc.want || a.silent != tc.silent || (a.err == nil) != (tc.want == accepted) {
			t.Errorf("%d %s: got %+v, want verdict %d", tc.status, tc.body, a, tc.want)
		}
	}
}

func TestAnOldSlotIsNotUsed(t *testing.T) {
	c := newClient("http://127.0.0.1:1", nil) // a request would fail as unavailable
	if a := c.send(t.Context(), Job{Channel: "sms"}, permit{at: time.Now().Add(-2 * freshFor)}); a.verdict != unsent {
		t.Errorf("got %+v", a)
	}
}
