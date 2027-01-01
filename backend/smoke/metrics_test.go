package smoke

import (
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"smartcampaign/internal/campaign"
	"smartcampaign/internal/provider"
)

// scrape reads one page of metrics as a map from series to value.
func scrape(t *testing.T, g prometheus.Gatherer) (string, map[string]int) {
	t.Helper()
	w := httptest.NewRecorder()
	promhttp.HandlerFor(g, promhttp.HandlerOpts{}).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	raw, _ := io.ReadAll(w.Result().Body)
	series := map[string]int{}
	for line := range strings.Lines(string(raw)) {
		if at := strings.LastIndex(line, " "); at > 0 && !strings.HasPrefix(line, "#") {
			value, _ := strconv.ParseFloat(strings.TrimSpace(line[at:]), 64)
			series[line[:at]] = int(value)
		}
	}
	return string(raw), series
}

// TestMetricsMatchTheStoredResults runs one campaign with every kind of trouble and compares
// the metrics with our database and with what the provider recorded.
func TestMetricsMatchTheStoredResults(t *testing.T) {
	s := newShop(t)
	s.crowd(30)
	registry := prometheus.NewRegistry()
	registry.MustRegister(campaign.Collector{DB: s.pool})
	_, before := scrape(t, prometheus.DefaultGatherer)

	id := s.draft()
	s.draft() // stays a draft
	s.mustApprove(id)
	s.mustApprove(id) // creates nothing
	if status, _ := s.approve(id, 2, 1); status != 409 {
		t.Fatalf("got %d", status)
	}
	s.exec("UPDATE customers SET email_consent = false WHERE id = 3")
	// Customer 1's SMS was claimed by a worker that never came back.
	s.exec("UPDATE deliveries SET lease_token = gen_random_uuid(), available_at = now() - interval '1 minute' WHERE customer_id = 1 AND channel = 'sms'")
	if _, state := scrape(t, registry); state[`smartcampaign_deliveries{channel="sms",status="pending"}`] != 32 || state[`smartcampaign_queue_oldest_due_seconds{channel="sms"}`] < 59 {
		t.Errorf("before sending: %v", state)
	}
	url, _ := s.simulate(
		provider.Rule{On: "send", Channel: "sms", Times: 1, Status: 429, RetryAfter: "1"}, // repeated
		provider.Rule{On: "send", Channel: "sms", Times: 1, Status: 422},                  // failed
		provider.Rule{On: "send", Channel: "sms", Times: 1, Drop: "after"},                // found by a lookup
		provider.Rule{On: "send", Channel: "email", Times: 1, Status: 500},                // not found, repeated
		provider.Rule{On: "lookup", Times: 1, Status: 503},
	)
	s.deliver(s.worker(url))

	text, after := scrape(t, prometheus.DefaultGatherer)
	grown := func(series string) int { return after["smartcampaign_"+series] - before["smartcampaign_"+series] }
	sum := func(prefix string) (n int) {
		for series := range after {
			if strings.HasPrefix(series, "smartcampaign_"+prefix) {
				n += grown(strings.TrimPrefix(series, "smartcampaign_"))
			}
		}
		return n
	}
	stateText, state := scrape(t, registry)
	stored := func(series string) int { return state["smartcampaign_"+series] }
	for _, tc := range []struct {
		what      string
		got, want int
	}{
		{"analyzed briefs", grown(`audience_previews_total{result="eligible"}`), 2},
		{"generations", grown(`content_generations_total{result="complete"}`), 2},
		{"approvals", grown(`approvals_total{result="approved"}`), 1},
		{"repeated approvals", grown(`approvals_total{result="repeated"}`), 1},
		{"refused approvals", grown(`approvals_total{result="campaign_approved"}`), 1},

		{"requests, as the provider counted", sum("provider_responses_total"), s.count("provider.requests")},
		{"requests, stored", stored(`delivery_attempts{channel="sms"}`) + stored(`delivery_attempts{channel="email"}`), s.count("provider.requests")},
		{"timed requests", sum("provider_request_seconds_count"), s.count("provider.requests")},
		{"429", grown(`provider_responses_total{channel="sms",result="rate_limited"}`), 1},
		{"422", grown(`provider_responses_total{channel="sms",result="rejected"}`), 1},
		{"lost answers", grown(`provider_responses_total{channel="sms",result="no_response"}`), 1},
		{"500", grown(`provider_responses_total{channel="email",result="server_error"}`), 1},
		{"repeats", sum("delivery_retries_total"), 2},
		{"repeats, stored", stored(`delivery_repeated_attempts{channel="sms"}`) + stored(`delivery_repeated_attempts{channel="email"}`), 2},
		{"pauses asked for", grown(`channel_pauses_total{cause="retry_after",channel="sms"}`), 1},
		{"found by a lookup", sum(`reconciliation_lookups_total{channel="sms",result="found"}`), 1},
		{"failed lookups", grown(`reconciliation_lookups_total{channel="sms",result="failed"}`) + grown(`reconciliation_lookups_total{channel="email",result="failed"}`), 1},
		{"taken over", sum("reclaimed_deliveries_total"), 1},
		{"timed deliveries", sum("delivery_seconds_count"), s.count("deliveries WHERE status = 'accepted'")},

		{"accepted", stored(`deliveries{channel="sms",status="accepted"}`) + stored(`deliveries{channel="email",status="accepted"}`), s.count("provider.acceptances")},
		{"SMS accepted", stored(`deliveries{channel="sms",status="accepted"}`), 31},
		{"SMS failed", stored(`deliveries{channel="sms",status="failed"}`), 1},
		{"email accepted", stored(`deliveries{channel="email",status="accepted"}`), 31},
		{"email skipped", stored(`deliveries{channel="email",status="skipped"}`), 1},
		{"pending", stored(`deliveries{channel="sms",status="pending"}`) + stored(`deliveries{channel="email",status="pending"}`), 0},
		{"drafts", stored(`campaigns{state="draft"}`), 1},
		{"approved campaigns", stored(`campaigns{state="approved"}`), 1},
		{"nothing due", stored(`queue_oldest_due_seconds{channel="sms"}`), 0},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.what, tc.got, tc.want)
		}
	}

	// No label may carry a value that grows with the data or says anything about a person.
	allowed := map[string]bool{"channel": true, "status": true, "result": true, "state": true, "cause": true, "call": true, "direction": true, "le": true}
	for _, label := range regexp.MustCompile(`(\w+)="([^"]*)"`).FindAllStringSubmatch(strings.Join(ours(text+stateText), "\n"), -1) {
		if !allowed[label[1]] || label[1] != "le" && !regexp.MustCompile(`^[a-z_]{3,30}$`).MatchString(label[2]) {
			t.Errorf("label %s", label[0])
		}
	}
	for _, private := range []string{id, "Ayşe", "Fatih", "synthetic-", "indirim"} {
		if strings.Contains(text+stateText, private) {
			t.Errorf("the metrics contain %q", private)
		}
	}

	// A pause is visible while it lasts, and a database that is gone is not a zero.
	s.exec("UPDATE channel_pacing SET paused_until = now() + interval '1 hour' WHERE channel = 'email'")
	if _, state := scrape(t, registry); state[`smartcampaign_channel_pause_remaining_seconds{channel="email"}`] < 3590 {
		t.Error("the pause is not shown")
	}
	s.pool.Close()
	if text, _ := scrape(t, registry); strings.Contains(text, "smartcampaign_deliveries{") {
		t.Error("counts without a database")
	}
}

func ours(text string) (lines []string) {
	for line := range strings.Lines(text) {
		if strings.HasPrefix(line, "smartcampaign_") {
			lines = append(lines, line)
		}
	}
	return lines
}
