package smoke

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"smartcampaign/internal/provider"
)

// simulate starts a provider that follows the rules, on a fixed database.
func (s *shop) simulate(rules ...provider.Rule) (string, *provider.Simulation) {
	s.Helper()
	simulation := &provider.Simulation{}
	if err := simulation.Set(rules...); err != nil {
		s.Fatal(err)
	}
	server := httptest.NewServer(provider.Handler(s.pool, simulation))
	s.Cleanup(server.Close)
	return server.URL, simulation
}

func TestTheProviderRecordsEveryArrival(t *testing.T) {
	s := newShop(t)
	url, simulation := s.simulate()
	send := func(key, channel string) {
		req, _ := http.NewRequest("POST", url+"/messages", strings.NewReader(`{"channel":"`+channel+`","recipient":"synthetic-1","subject":"","body":"a"}`))
		req.Header.Set("Idempotency-Key", key)
		if res, err := http.DefaultClient.Do(req); err == nil {
			res.Body.Close()
		}
	}
	for _, step := range []struct {
		rule         provider.Rule
		key, channel string
		want         string // outcome and status of the newest row
	}{
		{provider.Rule{On: "lookup", Status: 500}, "k1", "sms", "outcome = 'accepted' AND status = 201"},
		{provider.Rule{On: "send", Channel: "email", Status: 500}, "k1", "sms", "outcome = 'repeated' AND status = 200"},
		{provider.Rule{On: "send", Status: 429}, "k2", "sms", "outcome = 'simulated' AND status = 429"},
		{provider.Rule{On: "send", Drop: "before"}, "k2", "sms", "outcome = 'simulated' AND status IS NULL"},
		{provider.Rule{On: "send", Drop: "after"}, "k2", "sms", "outcome = 'accepted' AND status IS NULL"},
		{provider.Rule{On: "lookup"}, "k3", "fax", "outcome = 'invalid' AND status = 422 AND channel IS NULL"},
		{provider.Rule{On: "lookup"}, "", "sms", "outcome = 'invalid' AND idempotency_key IS NULL"},
	} {
		if err := simulation.Set(step.rule); err != nil {
			t.Fatal(err)
		}
		before := s.count("provider.requests")
		send(step.key, step.channel)
		if s.count("provider.requests") != before+1 || s.count("provider.requests WHERE id = (SELECT max(id) FROM provider.requests) AND "+step.want) != 1 {
			t.Errorf("%+v: not recorded as %s", step.rule, step.want)
		}
	}
	if s.count("provider.acceptances") != 2 {
		t.Error("a refused request was accepted")
	}

	control := httptest.NewServer(simulation)
	defer control.Close()
	status, body := call(t, "POST", control.URL, `[{"on":"send","status":200}]`)
	s.expect("a rule that is no failure", 422, "invalid_rules", status, body)
	status, body = call(t, "POST", control.URL, `[{"on":"send","times":2,"status":429,"retry_after":"3"}]`)
	s.expect("a rule", 200, `"retry_after":"3"`, status, body)
	for _, want := range []int{429, 429, 201} {
		req, _ := http.NewRequest("POST", url+"/messages", strings.NewReader(`{"channel":"sms","recipient":"synthetic-1","subject":"","body":"b"}`))
		req.Header.Set("Idempotency-Key", "k9")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want || want == 429 && res.Header.Get("Retry-After") != "3" {
			t.Errorf("got %d %v, want %d", res.StatusCode, res.Header, want)
		}
	}
}
