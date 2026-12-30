package smoke

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"smartcampaign/internal/delivery"
	"smartcampaign/internal/provider"
)

// provide starts a provider on the shop's database. The hook sees every send request
// first and can lose the response.
func (s *shop) provide(hook func(w http.ResponseWriter, r *http.Request, accept func(http.ResponseWriter))) string {
	real := provider.Handler(s.pool, nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hook != nil && r.Method == http.MethodPost {
			hook(w, r, func(w http.ResponseWriter) { real.ServeHTTP(w, r) })
			return
		}
		real.ServeHTTP(w, r)
	}))
	s.Cleanup(server.Close)
	return server.URL
}

func (s *shop) worker(url string) delivery.Worker {
	return delivery.Worker{DB: s.pool, ProviderURL: url, Poll: 10 * time.Millisecond, Backoff: time.Millisecond}
}

// start runs a worker. The returned function stops it and waits.
func (s *shop) start(w delivery.Worker) func() {
	ctx, cancel := context.WithCancel(s.ctx)
	done := make(chan struct{})
	go func() { defer close(done); w.Run(ctx) }()
	stop := func() { cancel(); <-done }
	s.Cleanup(stop)
	return stop
}

func (s *shop) waitFor(what, sql string, args ...any) {
	s.Helper()
	for s.count(sql, args...) == 0 {
		if s.ctx.Err() != nil {
			s.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// deliver runs one worker until nothing is pending.
func (s *shop) deliver(w delivery.Worker) {
	s.Helper()
	stop := s.start(w)
	defer stop()
	for s.count("deliveries WHERE status = 'pending'") > 0 {
		if s.ctx.Err() != nil {
			s.Fatal("deliveries are still pending")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// wait keeps a failed test from blocking its server forever.
func (s *shop) wait(c <-chan struct{}) {
	select {
	case <-c:
	case <-time.After(10 * time.Second):
	}
}

// results lists deliveries as "customer channel status reason".
func (s *shop) results() string {
	s.Helper()
	rows, err := s.pool.Query(s.ctx, "SELECT concat_ws(' ', customer_id, channel, status, reason) FROM deliveries ORDER BY customer_id, channel DESC")
	if err != nil {
		s.Fatal(err)
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		s.Fatal(err)
	}
	return strings.Join(lines, ", ")
}

const allAccepted = "1 sms accepted, 1 email accepted, 3 email accepted, 6 sms accepted"

func TestApprovedPayloadsAreDeliveredOnce(t *testing.T) {
	s := newShop(t)
	s.exec("UPDATE customers SET first_name = NULL WHERE id = 3")
	s.exec("UPDATE customers SET first_name = repeat('ğ', 150) WHERE id = 6")
	id := s.draft()
	url := s.provide(nil)
	stop := s.start(s.worker(url)) // running before anybody approves
	time.Sleep(100 * time.Millisecond)
	if s.count("provider.requests") != 0 {
		t.Fatal("the provider was called before approval")
	}
	s.exec("UPDATE channel_pacing SET next_at = now() + interval '1 hour'")
	s.mustApprove(id)
	s.exec("UPDATE customers SET first_name = 'Changed'") // must not reach the approved text
	s.exec("UPDATE channel_pacing SET next_at = now()")
	s.waitFor("the last delivery", "campaigns WHERE NOT EXISTS (SELECT FROM deliveries WHERE status = 'pending')")
	stop()

	rows, err := s.pool.Query(s.ctx, "SELECT concat_ws('|', recipient, channel, subject, body) FROM provider.acceptances ORDER BY recipient, channel DESC")
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"synthetic-1|sms|Merhaba Ayşe, Sepetin hazır, %30 indirim de.",
		"synthetic-1|email|Sepetin hazır|Merhaba Ayşe,\n\nBekliyoruz.\n\n%30 indirimle tamamla.",
		"synthetic-3|email|Sepetin hazır|Merhaba,\n\nBekliyoruz.\n\n%30 indirimle tamamla.",
		"synthetic-6|sms|Merhaba, Sepetin hazır, %30 indirim de.",
	}
	if fmt.Sprintf("%q", got) != fmt.Sprintf("%q", want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if s.results() != allAccepted || s.count("provider.requests") != 4 || s.count("deliveries WHERE variant = 'neutral_too_long'") != 1 {
		t.Errorf("got %s after %d requests", s.results(), s.count("provider.requests"))
	}
}

func TestEveryAttemptChecksTheCustomer(t *testing.T) {
	for name, tc := range map[string]struct{ change, want string }{
		"Fatih withdraws SMS":        {"UPDATE customers SET sms_consent = false WHERE id = 6", "1 sms accepted, 1 email accepted, 3 email accepted, 6 sms skipped consent_withdrawn"},
		"only the withdrawn channel": {"UPDATE customers SET email_consent = false WHERE id = 1", "1 sms accepted, 1 email skipped consent_withdrawn, 3 email accepted, 6 sms accepted"},
		"deleted":                    {"DELETE FROM customers WHERE id = 1", "1 sms skipped customer_deleted, 1 email skipped customer_deleted, 3 email accepted, 6 sms accepted"},
		"empty cart":                 {"UPDATE customers SET cart_item_count = 0 WHERE id = 3", "1 sms accepted, 1 email accepted, 3 email skipped cart_unavailable, 6 sms accepted"},
		"unknown cart":               {"UPDATE customers SET cart_item_count = NULL WHERE id = 3", "1 sms accepted, 1 email accepted, 3 email skipped cart_unavailable, 6 sms accepted"},
		"no cart time":               {"UPDATE customers SET last_cart_addition_at = NULL WHERE id = 3", "1 sms accepted, 1 email accepted, 3 email skipped cart_unavailable, 6 sms accepted"},
		"purchase":                   {"UPDATE customers SET last_purchase_at = now() WHERE id = 3", "1 sms accepted, 1 email accepted, 3 email skipped purchased, 6 sms accepted"},
		"purchase, then a new cart":  {"UPDATE customers SET last_purchase_at = now(), last_cart_addition_at = now() + interval '1 second' WHERE id = 3", "1 sms accepted, 1 email accepted, 3 email skipped purchased, 6 sms accepted"},
		"newly eligible":             {"UPDATE customers SET last_purchase_at = NULL, sms_consent = true, email_consent = true", allAccepted},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newShop(t)
			s.mustApprove(s.draft())
			s.exec(tc.change)
			s.deliver(s.worker(s.provide(nil)))
			accepted := strings.Count(tc.want, "accepted")
			if got := s.results(); got != tc.want || s.count("provider.acceptances") != accepted || s.count("provider.requests") != accepted {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

// hangUp closes the connection without a response.
func hangUp(w http.ResponseWriter) {
	conn, _, _ := http.NewResponseController(w).Hijack()
	conn.Close()
}

func TestLostResponsesAreLookedUp(t *testing.T) {
	t.Run("accepted, even if consent is withdrawn afterwards", func(t *testing.T) {
		s := newShop(t)
		s.mustApprove(s.draft())
		s.deliver(s.worker(s.provide(func(w http.ResponseWriter, r *http.Request, accept func(http.ResponseWriter)) {
			accept(httptest.NewRecorder())
			s.exec("UPDATE customers SET sms_consent = false, email_consent = false WHERE id::text = (SELECT customer_id::text FROM deliveries WHERE id::text = $1)", r.Header.Get("Idempotency-Key"))
			hangUp(w)
		})))
		// Customer 1 has two channels, so one of the two messages may be skipped.
		if s.count("provider.requests") != s.count("provider.acceptances") || s.count("deliveries WHERE status = 'accepted'") != s.count("provider.acceptances") ||
			s.count("deliveries WHERE status IN ('failed', 'unknown')") != 0 {
			t.Errorf("got %s after %d requests", s.results(), s.count("provider.requests"))
		}
	})

	t.Run("not accepted, so the same request is sent again", func(t *testing.T) {
		s := newShop(t)
		s.mustApprove(s.draft())
		var seen sync.Map
		s.deliver(s.worker(s.provide(func(w http.ResponseWriter, r *http.Request, accept func(http.ResponseWriter)) {
			if _, again := seen.LoadOrStore(r.Header.Get("Idempotency-Key"), true); again {
				accept(w)
			} else {
				hangUp(w)
			}
		})))
		if s.results() != allAccepted || s.count("provider.requests") != 4 || s.count("deliveries WHERE attempts = 2") != 4 {
			t.Errorf("got %s", s.results())
		}
	})

	t.Run("no answer and no consent stays unknown", func(t *testing.T) {
		s := newShop(t)
		s.mustApprove(s.draft())
		var sent atomic.Int32
		w := s.worker(s.provide(func(w http.ResponseWriter, r *http.Request, _ func(http.ResponseWriter)) {
			sent.Add(1)
			s.exec("UPDATE customers SET sms_consent = false, email_consent = false")
			hangUp(w)
		}))
		w.ReconcileFor = 50 * time.Millisecond
		s.deliver(w)
		if n := s.count("deliveries WHERE status = 'unknown' AND reason = 'consent_withdrawn' AND attempts = 1"); n == 0 || n != int(sent.Load()) || n+s.count("deliveries WHERE status = 'skipped'") != 4 {
			t.Errorf("got %s after %d requests", s.results(), sent.Load())
		}
	})
}

func TestARecoveredJobIsNotAcceptedTwice(t *testing.T) {
	s := newShop(t)
	s.exec("UPDATE customers SET cart_item_count = 0 WHERE id <> 6") // one SMS, for Fatih
	s.mustApprove(s.draft())
	arrived, answer := make(chan struct{}), make(chan struct{})
	url := s.provide(func(w http.ResponseWriter, r *http.Request, accept func(http.ResponseWriter)) {
		accept(httptest.NewRecorder())
		close(arrived) // a second request would panic here
		s.wait(answer)
		w.WriteHeader(http.StatusBadRequest) // a stale result that must not be recorded
	})
	stopFirst := s.start(s.worker(url))
	<-arrived // accepted, but the first worker does not know
	var providerID string
	s.exec("UPDATE customers SET sms_consent = false")
	s.exec("UPDATE deliveries SET available_at = now()") // its lease ends
	s.waitFor("recovery", "deliveries WHERE status = 'accepted'")
	if err := s.pool.QueryRow(s.ctx, "SELECT provider_id FROM deliveries").Scan(&providerID); err != nil {
		t.Fatal(err)
	}
	close(answer)
	stopFirst()
	if s.results() != "6 sms accepted" || s.count("deliveries WHERE provider_id = $1", providerID) != 1 ||
		s.count("provider.acceptances") != 1 || s.count("provider.requests") != 1 {
		t.Errorf("got %s after %d requests", s.results(), s.count("provider.requests"))
	}
}

func TestACrashBeforeTheRequest(t *testing.T) {
	// What a worker leaves behind when it dies between the final check and the request.
	const crash = "UPDATE deliveries SET lease_token = gen_random_uuid(), available_at = now(), attempts = 1, uncertain = true, attempted_at = now() - interval '1 hour'"
	s := newShop(t)
	s.mustApprove(s.draft())
	s.exec(crash)
	s.exec("UPDATE customers SET sms_consent = false WHERE id = 6")
	s.deliver(s.worker(s.provide(nil)))
	// Nobody can prove that Fatih's message never left, so it is not called skipped.
	if got, want := s.results(), "1 sms accepted, 1 email accepted, 3 email accepted, 6 sms unknown consent_withdrawn"; got != want || s.count("provider.requests") != 3 {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestRetriesAreBounded(t *testing.T) {
	s := newShop(t)
	s.mustApprove(s.draft())
	down := httptest.NewServer(nil)
	down.Close()
	s.deliver(s.worker(down.URL)) // no connection, so certainly not accepted
	if s.count("deliveries WHERE status = 'failed' AND reason = 'retries_exhausted' AND attempts = 5") != 4 {
		t.Errorf("got %s", s.results())
	}

	s = newShop(t)
	s.mustApprove(s.draft())
	var sent atomic.Int32
	s.deliver(s.worker(s.provide(func(w http.ResponseWriter, _ *http.Request, _ func(http.ResponseWriter)) {
		sent.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	})))
	if s.count("deliveries WHERE status = 'failed' AND reason = 'provider_rejected'") != 4 || sent.Load() != 4 {
		t.Errorf("got %s after %d requests", s.results(), sent.Load())
	}
}

func TestShutdownFinishesOpenRequests(t *testing.T) {
	s := newShop(t)
	s.mustApprove(s.draft())
	s.exec("UPDATE channel_pacing SET next_at = now() + interval '1 hour' WHERE channel = 'sms'")
	arrived, answer := make(chan struct{}, 9), make(chan struct{})
	stop := s.start(s.worker(s.provide(func(w http.ResponseWriter, _ *http.Request, accept func(http.ResponseWriter)) {
		arrived <- struct{}{}
		s.wait(answer)
		accept(w)
	})))
	<-arrived
	<-arrived
	s.waitFor("claimed SMS", "deliveries WHERE channel = 'sms' AND lease_token IS NOT NULL")
	time.AfterFunc(100*time.Millisecond, func() { close(answer) }) // after the stop signal
	stop()
	if s.count("deliveries WHERE channel = 'email' AND status = 'accepted'") != 2 ||
		s.count("deliveries WHERE channel = 'sms' AND status = 'pending' AND lease_token IS NULL AND NOT uncertain AND available_at <= now()") != 2 {
		t.Errorf("got %s", s.results())
	}
}

// TestTwoWorkersShareTheLimit measures both channels on both sides of the network. It
// shows this workload on this machine and is no guarantee for arrival times in general.
func TestTwoWorkersShareTheLimit(t *testing.T) {
	const people = 250
	s := newShop(t)
	s.exec(`INSERT INTO customers SELECT 1000 + n, 'Deniz', 'Istanbul', true, true, now() - interval '1 day', 1, NULL FROM generate_series(1, $1::integer) n`, people)
	s.mustApprove(s.draft())
	url := s.provide(nil)
	started := time.Now()
	stop := s.start(s.worker(url))
	s.deliver(s.worker(url))
	stop()
	const total = 2 * (people + 2)
	if s.count("deliveries WHERE status = 'accepted' AND attempts = 1") != total || s.count("provider.requests") != total || s.count("provider.acceptances") != total {
		t.Fatalf("%d accepted, %d requests", s.count("deliveries WHERE status = 'accepted'"), s.count("provider.requests"))
	}
	for name, sql := range map[string]string{
		"dispatch": "SELECT attempted_at FROM deliveries WHERE channel = $1 ORDER BY 1",
		"arrival":  "SELECT received_at FROM provider.requests WHERE channel = $1 ORDER BY 1",
	} {
		for _, channel := range []string{"sms", "email"} {
			rows, _ := s.pool.Query(s.ctx, sql, channel)
			at, err := pgx.CollectRows(rows, pgx.RowTo[time.Time])
			if err != nil {
				t.Fatal(err)
			}
			peak := 0
			for i, first := 0, 0; i < len(at); i++ {
				for at[i].Sub(at[first]) >= time.Second {
					first++
				}
				peak = max(peak, i-first+1)
			}
			t.Logf("%s %s: at most %d in any second, %d in %s", channel, name, peak, len(at), at[len(at)-1].Sub(at[0]).Round(time.Millisecond))
			if peak > 100 {
				t.Errorf("%s %s: %d in one second", channel, name, peak)
			}
		}
	}
	t.Logf("%d deliveries in %s", total, time.Since(started).Round(time.Millisecond))
}

func TestProviderIdempotency(t *testing.T) {
	s := newShop(t)
	send := func(url, key, body string) (int, string) {
		req, _ := http.NewRequest("POST", url+"/messages", strings.NewReader(`{"channel":"sms","recipient":"synthetic-1","subject":"","body":"`+body+`"}`))
		req.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Error(err)
			return 0, ""
		}
		defer res.Body.Close()
		_, _ = w.Body.ReadFrom(res.Body)
		return res.StatusCode, w.Body.String()
	}
	url := s.provide(nil)
	var created atomic.Int32
	var ids sync.Map
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			status, body := send(url, "k1", "a")
			if status == 201 {
				created.Add(1)
			} else if status != 200 {
				t.Errorf("got %d %s", status, body)
			}
			ids.Store(body, true)
		})
	}
	wg.Wait()
	answers := 0
	ids.Range(func(any, any) bool { answers++; return true })
	if created.Load() != 1 || answers != 1 || s.count("provider.acceptances") != 1 || s.count("provider.requests") != 20 {
		t.Errorf("%d created, %d different answers", created.Load(), answers)
	}
	status, first := send(url, "k1", "a")
	restarted := s.provide(nil) // a new process on the same data
	if again, body := send(restarted, "k1", "a"); status != 200 || again != 200 || body != first {
		t.Errorf("after a restart: got %d %s, want %s", again, body, first)
	}
	status, body := send(restarted, "k1", "b")
	s.expect("another message", 409, "idempotency_key_reused", status, body)
	status, body = call(t, "GET", restarted+"/messages/k1", "")
	s.expect("lookup", 200, strings.TrimSpace(first), status, body)
	status, body = call(t, "GET", restarted+"/messages/k2", "")
	s.expect("lookup of an unknown key", 404, "not_found", status, body)
	for name, tc := range map[string][2]string{"no key": {"", "a"}, "empty": {"k3", ""}, "too long": {"k3", strings.Repeat("ş", 161)}} {
		status, body = send(url, tc[0], tc[1])
		s.expect(name, 422, "invalid_message", status, body)
	}
	if s.count("provider.acceptances") != 1 {
		t.Error("a refused message was accepted")
	}
}
