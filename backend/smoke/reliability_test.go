package smoke

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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

// onlyFatih leaves one SMS to deliver.
func (s *shop) onlyFatih() {
	s.exec("UPDATE customers SET cart_item_count = 0 WHERE id <> 6")
	s.mustApprove(s.draft())
}

func (s *shop) expectResult(want string, requests int) {
	s.Helper()
	if got, n := s.results(), s.count("provider.requests"); got != want || n != requests {
		s.Errorf("got %s after %d requests, want %s after %d", got, n, want, requests)
	}
}

func TestRetryAfterPausesOneChannelForAllWorkers(t *testing.T) {
	for name, retryAfter := range map[string]func() string{
		"seconds": func() string { return "2" },
		"date":    func() string { return time.Now().Add(3 * time.Second).UTC().Format(http.TimeFormat) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newShop(t)
			s.crowd(60)
			s.mustApprove(s.draft())
			url, _ := s.simulate(provider.Rule{On: "send", Channel: "sms", Times: 1, Status: 429, RetryAfter: retryAfter()})
			s.start(s.worker(url))
			s.deliver(s.worker(url))
			const refused = "(SELECT received_at AS at FROM provider.requests WHERE status = 429) refused"
			if n := s.count("provider.requests, " + refused + " WHERE channel = 'sms' AND received_at BETWEEN at + interval '150 milliseconds' AND at + interval '1.7 seconds'"); n != 0 {
				t.Errorf("%d SMS requests during the cooldown", n)
			}
			if n := s.count("provider.requests, " + refused + " WHERE channel = 'email' AND received_at BETWEEN at + interval '150 milliseconds' AND at + interval '1.7 seconds'"); n < 40 {
				t.Errorf("only %d emails while SMS was paused", n)
			}
			if s.count("deliveries WHERE status = 'accepted' AND retries_used = 0") != 124 || s.count("deliveries WHERE attempts = 2") != 1 || s.count("provider.requests") != 125 {
				t.Errorf("%d accepted after %d requests", s.count("deliveries WHERE status = 'accepted'"), s.count("provider.requests"))
			}
		})
	}
}

// TestNoSlotAfterACooldownBegan pins the exact guarantee: the pause and every slot take
// the same row lock, so a slot either comes before the pause or waits for its end. Only
// a request that already had its slot can still leave.
func TestNoSlotAfterACooldownBegan(t *testing.T) {
	// One entry per slot, as in measure, and the moment each pause took the lock.
	log := func(s *shop) *measurement {
		m := s.measure()
		s.exec(`CREATE TABLE pauses (channel text, at timestamptz, until timestamptz)`)
		s.exec(`CREATE FUNCTION log_pause() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN INSERT INTO pauses VALUES (NEW.channel, clock_timestamp(), NEW.paused_until); RETURN NULL; END $$`)
		s.exec(`CREATE TRIGGER log_pause AFTER UPDATE ON channel_pacing FOR EACH ROW WHEN (NEW.paused_until > OLD.paused_until) EXECUTE FUNCTION log_pause()`)
		return m
	}
	const during = "slots s JOIN pauses p USING (channel) WHERE s.at > p.at AND s.at < p.until"

	t.Run("workers already waiting for the lock", func(t *testing.T) {
		s := newShop(t)
		s.crowd(60)
		s.mustApprove(s.draft())
		m := log(s)
		tx, err := s.pool.Begin(s.ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(s.ctx) }()
		if _, err := tx.Exec(s.ctx, "SELECT FROM channel_pacing WHERE channel = 'sms' FOR UPDATE"); err != nil {
			t.Fatal(err)
		}
		url := s.provide(nil)
		for range 3 {
			s.start(m.worker(url))
		}
		// Each worker asks for its next SMS slot while the cooldown is being stored.
		s.waitFor("three blocked workers", "(SELECT FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock' GROUP BY () HAVING count(*) = 3) blocked")
		if _, err := tx.Exec(s.ctx, "UPDATE channel_pacing SET paused_until = clock_timestamp() + interval '1 second', trouble = 3 WHERE channel = 'sms'"); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(s.ctx); err != nil {
			t.Fatal(err)
		}
		s.deliver(m.worker(url))
		if s.count("pauses") != 1 || s.count(during) != 0 || s.count("deliveries WHERE status = 'accepted' AND attempts = 1") != 124 {
			t.Errorf("%d pauses, %d slots during them: %s", s.count("pauses"), s.count(during), s.results())
		}
	})

	t.Run("a refusal among open requests", func(t *testing.T) {
		s := newShop(t)
		s.crowd(60)
		s.mustApprove(s.draft())
		m := log(s)
		// The refusal takes 100 ms, so other requests are open when it arrives.
		url, _ := s.simulate(provider.Rule{On: "send", Channel: "sms", Times: 1, Status: 429, RetryAfter: "2", DelayMS: 100},
			provider.Rule{On: "send", DelayMS: 50})
		for range 4 {
			s.start(m.worker(url))
		}
		s.deliver(m.worker(url))
		if s.count("pauses") != 1 || s.count(during) != 0 || s.count("provider.requests") != 125 || s.count("provider.acceptances") != 124 {
			t.Errorf("%d pauses, %d slots during them, %d requests", s.count("pauses"), s.count(during), s.count("provider.requests"))
		}
		if n := s.count("slots s JOIN pauses p USING (channel) WHERE s.at BETWEEN p.at - interval '100 milliseconds' AND p.at"); n == 0 {
			t.Error("no other request was open, so this showed nothing")
		}
	})
}

// TestAnOutageCostsNoRetries runs a minute of trouble at a hundredth of the real time.
func TestAnOutageCostsNoRetries(t *testing.T) {
	const outage = 600 * time.Millisecond
	for name, fail := range map[string]provider.Rule{
		"no connection": {},
		"503":           {On: "send", Status: 503},
		"429":           {On: "send", Status: 429},
		"401":           {On: "send", Status: 401}, // somebody repairs the credentials
		"404":           {On: "send", Status: 404}, // or the address
		"no response":   {On: "send", Drop: "before"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newShop(t)
			s.crowd(40)
			s.mustApprove(s.draft())
			var url string
			var simulation *provider.Simulation
			if fail.On == "" {
				listener, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				url = "http://" + listener.Addr().String()
				listener.Close()
			} else {
				url, simulation = s.simulate(fail)
			}
			worker := s.worker(url)
			worker.Backoff, worker.Pause, worker.Settle = 20*time.Millisecond, 10*time.Millisecond, 100*time.Millisecond
			s.start(worker)
			second := s.start(worker)
			time.Sleep(outage)
			if n := s.count("deliveries WHERE status <> 'pending'"); n != 0 {
				t.Fatalf("%d deliveries ended during the outage: %s", n, s.results())
			}
			// At most the open requests failed together, then one tested the channel per pause.
			if n := s.count("provider.requests WHERE channel = 'sms'"); n > 17 {
				t.Errorf("%d SMS requests during the outage", n)
			}
			if simulation != nil {
				_ = simulation.Set()
			} else {
				listener, err := net.Listen("tcp", strings.TrimPrefix(url, "http://"))
				if err != nil {
					t.Fatal(err)
				}
				server := &http.Server{Handler: provider.Handler(s.pool, nil)}
				go func() { _ = server.Serve(listener) }()
				t.Cleanup(func() { server.Close() })
			}
			second()
			s.deliver(worker)
			if n := s.count("deliveries WHERE status = 'accepted'"); n != 84 || s.count("provider.acceptances") != 84 {
				t.Errorf("%d accepted after the outage: %s", n, s.results())
			}
			if most := s.count("deliveries WHERE retries_used > 0"); (name == "429" || name == "401" || name == "404" || name == "no connection") && most != 0 {
				t.Errorf("the outage used up retries of %d deliveries", most)
			}
		})
	}
}

func TestOneBadMessageDoesNotStopTheOthers(t *testing.T) {
	s := newShop(t)
	s.crowd(20)
	s.mustApprove(s.draft())
	var bad atomic.Value
	w := s.worker(s.provide(func(w http.ResponseWriter, r *http.Request, accept func(http.ResponseWriter)) {
		key := r.Header.Get("Idempotency-Key")
		if bad.CompareAndSwap(nil, key) || bad.Load() == key {
			w.WriteHeader(500)
			return
		}
		accept(w)
	}))
	w.ReconcileFor = 50 * time.Millisecond
	s.deliver(w)
	// A 500 proves nothing, so the end is unknown and not failed.
	if s.count("deliveries WHERE status = 'accepted' AND attempts = 1") != 43 ||
		s.count("deliveries WHERE status = 'unknown' AND reason = 'retries_exhausted' AND attempts = 10 AND retries_used = 10") != 1 {
		t.Errorf("got %s", s.results())
	}
}

func TestDefiniteRefusals(t *testing.T) {
	t.Run("rejected", func(t *testing.T) {
		s := newShop(t)
		s.onlyFatih()
		url, _ := s.simulate(provider.Rule{On: "send", Status: 422})
		s.deliver(s.worker(url))
		s.expectResult("6 sms failed provider_rejected", 1)
	})
	t.Run("rejected after a lost response", func(t *testing.T) {
		s := newShop(t)
		s.onlyFatih()
		url, _ := s.simulate(provider.Rule{On: "send", Times: 1, Drop: "before"}, provider.Rule{On: "send", Status: 422})
		w := s.worker(url)
		w.ReconcileFor = 50 * time.Millisecond
		s.deliver(w)
		s.expectResult("6 sms unknown retries_exhausted", 2) // the first request was never explained
	})
	t.Run("the key belongs to another message", func(t *testing.T) {
		s := newShop(t)
		s.onlyFatih()
		s.exec("INSERT INTO provider.acceptances (idempotency_key, channel, recipient, body) SELECT id::text, 'sms', 'synthetic-6', 'something else' FROM deliveries")
		s.deliver(s.worker(s.provide(nil)))
		s.expectResult("6 sms unknown idempotency_conflict", 1)
	})
	t.Run("too old to send", func(t *testing.T) {
		s := newShop(t)
		s.onlyFatih()
		s.exec("UPDATE deliveries SET created_at = now() - interval '25 hours'")
		s.deliver(s.worker(s.provide(nil)))
		s.expectResult("6 sms failed expired", 0)
	})
}

func TestConsentIsCheckedBeforeARetry(t *testing.T) {
	s := newShop(t)
	s.onlyFatih()
	url, _ := s.simulate(provider.Rule{On: "send", Times: 1, Status: 429, RetryAfter: "1"})
	stop := s.start(s.worker(url))
	s.waitFor("the refusal", "deliveries WHERE attempts = 1 AND lease_token IS NULL")
	s.exec("UPDATE customers SET sms_consent = false WHERE id = 6")
	stop()
	s.deliver(s.worker(url))
	s.expectResult("6 sms skipped consent_withdrawn", 1) // 429 proves that nothing was accepted
}

// left is what a worker leaves behind that sent a request and then stopped for a day.
const left = "UPDATE deliveries SET attempts = 1, uncertain = true, attempted_at = now() - interval '25 hours', created_at = now() - interval '25 hours'"

func TestReconciliationOutlastsAnOutage(t *testing.T) {
	accept := func(s *shop) {
		s.exec("INSERT INTO provider.acceptances (idempotency_key, channel, recipient, body) SELECT id::text, 'sms', 'synthetic-6', body FROM deliveries")
	}
	t.Run("a failed lookup is no result", func(t *testing.T) {
		s := newShop(t)
		s.onlyFatih()
		s.exec(left)
		accept(s)
		s.exec("UPDATE customers SET sms_consent = false") // must not hide the acceptance
		url, _ := s.simulate(provider.Rule{On: "lookup", Times: 2, Status: 503}, provider.Rule{On: "lookup", Times: 2, Drop: "before"},
			provider.Rule{On: "lookup", Times: 2, Status: 429}, provider.Rule{On: "lookup", Times: 2, Status: 404})
		s.deliver(s.worker(url))
		s.expectResult("6 sms accepted", 0)
		if s.count("deliveries WHERE lookups = 8") != 1 {
			t.Error("the failed lookups were not counted")
		}
	})
	t.Run("without any answer it ends as unknown", func(t *testing.T) {
		s := newShop(t)
		s.onlyFatih()
		s.exec(left)
		accept(s)
		url, _ := s.simulate(provider.Rule{On: "lookup", Status: 503})
		s.deliver(s.worker(url))
		s.expectResult("6 sms unknown provider_unreachable", 0)
		if s.count("deliveries WHERE lookups = 10") != 1 {
			t.Error("gave up too early")
		}
	})
	t.Run("a day has to pass, too", func(t *testing.T) {
		s := newShop(t)
		s.onlyFatih()
		s.exec(strings.ReplaceAll(left, "25 hours", "10 minutes"))
		accept(s)
		url, simulation := s.simulate(provider.Rule{On: "lookup", Status: 503})
		s.start(s.worker(url))
		s.waitFor("many lookups", "deliveries WHERE lookups >= 11")
		_ = simulation.Set()
		s.waitFor("the result", "deliveries WHERE status = 'accepted'")
		s.expectResult("6 sms accepted", 0)
	})
	t.Run("not known, no longer wanted", func(t *testing.T) {
		s := newShop(t)
		s.onlyFatih()
		s.exec(left)
		s.deliver(s.worker(s.provide(nil)))
		s.expectResult("6 sms unknown expired", 0)
	})
}

// TestNotFoundMayMeanNotYet loses a response, answers a lookup with "not found" and only
// then accepts the message.
func TestNotFoundMayMeanNotYet(t *testing.T) {
	s := newShop(t)
	s.onlyFatih()
	url, _ := s.simulate(provider.Rule{On: "send", Times: 1, DelayMS: 400, Drop: "after"})
	gone := s.worker(url)
	gone.Transport = &http.Transport{ResponseHeaderTimeout: 50 * time.Millisecond}
	gone.Settle = time.Second
	s.deliver(gone)
	s.expectResult("6 sms accepted", 1)
	if s.count("deliveries WHERE attempts = 1") != 1 {
		t.Error("sent again although the first request was still open")
	}
}

func TestLostResponseAfterAcceptance(t *testing.T) {
	s := newShop(t)
	s.crowd(20)
	s.mustApprove(s.draft())
	url, _ := s.simulate(provider.Rule{On: "send", Times: 14, Drop: "after"}, provider.Rule{On: "lookup", Times: 3, Status: 503})
	s.start(s.worker(url))
	s.deliver(s.worker(url))
	if s.count("deliveries WHERE status = 'accepted' AND attempts = 1") != 44 || s.count("provider.requests") != 44 || s.count("provider.acceptances") != 44 {
		t.Errorf("%d requests: %s", s.count("provider.requests"), s.results())
	}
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

// pass lets time go by for the queue. Everything it waits for is a stored moment, so
// moving them back is the same as waiting, and long cooldowns need no long tests.
func (s *shop) pass(d time.Duration) {
	s.Helper()
	s.exec("UPDATE channel_pacing SET paused_until = paused_until - $1::interval, next_at = next_at - $1::interval", d)
	s.exec("UPDATE deliveries SET available_at = available_at - $1::interval, created_at = created_at - $1::interval, attempted_at = attempted_at - $1::interval", d)
}

// pausedFor is the remaining pause of a channel.
func (s *shop) pausedFor(channel string) (d time.Duration) {
	s.Helper()
	if err := s.pool.QueryRow(s.ctx, "SELECT greatest(paused_until - clock_timestamp(), interval '0') FROM channel_pacing WHERE channel = $1", channel).Scan(&d); err != nil {
		s.Fatal(err)
	}
	return d
}

// TestALongCooldownIsHonored: the first version cut Retry-After to an hour and then sent
// a request the provider had asked not to get yet.
func TestALongCooldownIsHonored(t *testing.T) {
	for name, tc := range map[string]struct {
		value string
		want  time.Duration
	}{
		"seconds":             {"18000", 5 * time.Hour},
		"a date":              {time.Now().Add(5 * time.Hour).UTC().Format(http.TimeFormat), 5 * time.Hour},
		"more than we expect": {"99999999999", 30 * 24 * time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newShop(t)
			s.mustApprove(s.draft()) // 2 SMS and 2 emails
			s.exec("UPDATE channel_pacing SET next_at = now()")
			url, _ := s.simulate(provider.Rule{On: "send", Channel: "sms", Times: 1, Status: 429, RetryAfter: tc.value, DelayMS: 50})
			first, second := s.start(s.worker(url)), s.start(s.worker(url))
			s.waitFor("the emails and the pause", "channel_pacing WHERE paused_until > now() + interval '1 hour' AND 2 = (SELECT count(*) FROM deliveries WHERE channel = 'email' AND status = 'accepted')")
			if left := s.pausedFor("sms"); left > tc.want || left < tc.want-time.Minute {
				t.Errorf("paused for %s, want %s", left, tc.want)
			}
			if s.pausedFor("email") != 0 {
				t.Error("email is paused as well")
			}
			// One SMS was refused. The other one may have had its slot already.
			sent := s.count("provider.requests WHERE channel = 'sms'")
			if tc.want > 24*time.Hour {
				return
			}
			s.pass(tc.want - 5*time.Minute)
			time.Sleep(200 * time.Millisecond) // twenty polls
			if n := s.count("provider.requests WHERE channel = 'sms'"); n != sent {
				t.Errorf("%d SMS requests during the cooldown, want %d", n, sent)
			}
			s.pass(5 * time.Minute)
			s.waitFor("the SMS", "(SELECT count(*) AS n FROM deliveries WHERE status = 'accepted') d WHERE n = 4")
			first()
			second()
			if s.count("provider.acceptances") != 4 || s.count("provider.requests") != 5 {
				t.Errorf("%d requests: %s", s.count("provider.requests"), s.results())
			}
		})
	}
}

// TestDeliveriesExpireDuringACooldown: with pauses of days, nothing may wait for their end
// that could not be sent afterwards anyway.
func TestDeliveriesExpireDuringACooldown(t *testing.T) {
	s := newShop(t)
	s.onlyFatih()
	url, simulation := s.simulate(provider.Rule{On: "send", Times: 1, Status: 429, RetryAfter: "172800"})
	stop := s.start(s.worker(url))
	s.waitFor("the refusal", "deliveries WHERE attempts = 1 AND lease_token IS NULL")
	s.pass(23 * time.Hour)
	time.Sleep(100 * time.Millisecond)
	s.expectResult("6 sms pending", 1)
	s.pass(2 * time.Hour)
	s.waitFor("the end", "deliveries WHERE status <> 'pending'")
	stop()
	s.expectResult("6 sms failed expired", 1) // the 429 proves that nothing was accepted
	if left := s.pausedFor("sms"); left < 22*time.Hour {
		t.Errorf("the pause was shortened to %s", left)
	}

	// An unclear result is still looked up during the pause and not declared failed.
	s = newShop(t)
	s.onlyFatih()
	url, simulation = s.simulate(provider.Rule{On: "send", Times: 1, Drop: "after"}, provider.Rule{On: "lookup", Status: 503})
	s.start(s.worker(url))
	s.waitFor("the lost answer", "deliveries WHERE uncertain AND lookups > 0")
	s.exec("UPDATE channel_pacing SET paused_until = now() + interval '3 days', trouble = 3")
	s.pass(25 * time.Hour)
	_ = simulation.Set()
	s.waitFor("the result", "deliveries WHERE status <> 'pending'")
	s.expectResult("6 sms accepted", 1)
}

// TestALaterAnswerDoesNotShortenACooldown has requests open when the long pause begins.
func TestALaterAnswerDoesNotShortenACooldown(t *testing.T) {
	s := newShop(t)
	s.crowd(20)
	s.mustApprove(s.draft())
	url, _ := s.simulate(provider.Rule{On: "send", Channel: "sms", Times: 1, Status: 429, RetryAfter: "7200", DelayMS: 50},
		provider.Rule{On: "send", Channel: "sms", Status: 429, RetryAfter: "1", DelayMS: 200})
	s.start(s.worker(url))
	s.waitFor("a later refusal", "(SELECT count(*) AS n FROM deliveries WHERE channel = 'sms' AND attempts = 1 AND lease_token IS NULL) d WHERE n >= 3")
	if left := s.pausedFor("sms"); left < 119*time.Minute {
		t.Errorf("only %s are left", left)
	}
}
