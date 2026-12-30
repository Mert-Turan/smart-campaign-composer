package smoke

import (
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"smartcampaign/internal/delivery"
	"smartcampaign/internal/provider"
)

type start struct {
	key string
	at  time.Time
}

// traffic notes what the worker really does on the network: when it writes a send request
// to its connection, which status it gets and how often it only looks up.
type traffic struct {
	mu       sync.Mutex
	starts   []start
	statuses map[int]int // 0 means no response
	lookups  int
}

func (n *traffic) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodPost {
		n.mu.Lock()
		n.lookups++
		n.mu.Unlock()
		return http.DefaultTransport.RoundTrip(r)
	}
	res, err := http.DefaultTransport.RoundTrip(r.Clone(httptrace.WithClientTrace(r.Context(), &httptrace.ClientTrace{WroteHeaders: func() {
		n.mu.Lock()
		defer n.mu.Unlock()
		n.starts = append(n.starts, start{r.Header.Get("Idempotency-Key"), time.Now()})
	}})))
	n.mu.Lock()
	defer n.mu.Unlock()
	if err != nil {
		n.statuses[0]++
	} else {
		n.statuses[res.StatusCode]++
	}
	return res, err
}

// peak is the largest number of events in any half-open second [t, t+1s).
func peak(at []time.Time) (most int) {
	slices.SortFunc(at, time.Time.Compare)
	for i, first := 0, 0; i < len(at); i++ {
		for at[i].Sub(at[first]) >= time.Second {
			first++
		}
		most = max(most, i-first+1)
	}
	return most
}

func TestPeak(t *testing.T) {
	at := func(ms ...int) (all []time.Time) {
		for _, m := range ms {
			all = append(all, time.UnixMilli(int64(m)))
		}
		return all
	}
	for _, tc := range []struct {
		at   []time.Time
		want int
	}{{nil, 0}, {at(0, 1000), 1}, {at(0, 999), 2}, {at(900, 1100, 0, 1899, 1900), 3}} {
		if got := peak(tc.at); got != tc.want {
			t.Errorf("got %d, want %d", got, tc.want)
		}
	}
}

// crowd adds people who get an SMS and an email each.
func (s *shop) crowd(people int) {
	s.exec(`INSERT INTO customers SELECT 1000 + n, 'Deniz', 'Istanbul', true, true, now() - interval '1 day', 1, NULL FROM generate_series(1, $1::integer) n`, people)
}

// measurement keeps the three moments of an attempt apart: the slot from PostgreSQL,
// the start of the HTTP request and its arrival at the provider.
type measurement struct {
	*shop
	traffic traffic
}

func (s *shop) measure() *measurement {
	// Later attempts overwrite attempted_at, so this test database logs every slot.
	s.exec(`CREATE TABLE slots (channel text, at timestamptz)`)
	s.exec(`CREATE FUNCTION log_slot() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN INSERT INTO slots VALUES (NEW.channel, NEW.attempted_at); RETURN NULL; END $$`)
	s.exec(`CREATE TRIGGER log_slot AFTER UPDATE OF attempted_at ON deliveries FOR EACH ROW WHEN (NEW.attempts > OLD.attempts) EXECUTE FUNCTION log_slot()`)
	return &measurement{s, traffic{statuses: map[int]int{}}}
}

func (m *measurement) worker(url string) delivery.Worker {
	return delivery.Worker{DB: m.pool, ProviderURL: url, Transport: &m.traffic, Poll: 50 * time.Millisecond}
}

func (m *measurement) times(sql string, args ...any) []time.Time {
	m.Helper()
	rows, _ := m.pool.Query(m.ctx, sql, args...)
	at, err := pgx.CollectRows(rows, pgx.RowTo[time.Time])
	if err != nil {
		m.Fatal(err)
	}
	return at
}

// expected is the traffic a scenario must cause. Without it a passing rate proves nothing.
type expected struct {
	deliveries int
	answers    map[int]int // status the provider sent, by number of requests
	received   map[int]int // status the workers got, if something in between changed it
	lookups    int
	stalled    bool // the numbers depend on timing: check only what must hold anyway
}

// verify logs what happened and fails unless every message was accepted exactly once,
// the traffic was the expected one and no second had more than 100 attempts.
func (m *measurement) verify(name string, want expected) {
	m.Helper()
	// A request that timed out may still be on its way to the provider.
	m.traffic.mu.Lock()
	defer m.traffic.mu.Unlock()
	n := &m.traffic
	for end := time.Now().Add(3 * time.Second); m.count("provider.requests WHERE outcome IS NOT NULL") < len(n.starts) && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}

	// The key says which channel a request belongs to, whatever became of its body.
	channels := map[string]string{}
	rows, _ := m.pool.Query(m.ctx, "SELECT id::text, channel FROM deliveries")
	var id, channel string
	if _, err := pgx.ForEachRow(rows, []any{&id, &channel}, func() error { channels[id] = channel; return nil }); err != nil {
		m.Fatal(err)
	}
	starts, sent := map[string][]time.Time{}, map[string]int{}
	for _, s := range n.starts {
		starts[channels[s.key]] = append(starts[channels[s.key]], s.at)
		sent[s.key]++
	}
	for _, channel := range []string{"sms", "email"} {
		slots := m.times("SELECT at FROM slots WHERE channel = $1 ORDER BY at", channel)
		arrivals := m.times("SELECT received_at FROM provider.requests r JOIN deliveries d ON d.id::text = r.idempotency_key WHERE d.channel = $1", channel)
		if len(slots) == 0 || len(starts[channel]) == 0 {
			m.Errorf("%s: no %s traffic", name, channel)
			continue
		}
		a, b, c := peak(slots), peak(starts[channel]), peak(arrivals)
		m.Logf("RATE %-40s %-5s peak slots %3d, HTTP starts %3d, arrivals %3d | %.0f/s", name, channel, a, b, c,
			float64(len(slots))/slots[len(slots)-1].Sub(slots[0]).Seconds())
		if max(a, b, c) > 100 {
			m.Errorf("%s: more than 100 %s in a second", name, channel)
		}
	}

	arrived := m.count("provider.requests")
	answers := map[int]int{}
	rows, _ = m.pool.Query(m.ctx, "SELECT coalesce(status, 0), count(*) FROM provider.requests GROUP BY 1")
	var status, requests int
	if _, err := pgx.ForEachRow(rows, []any{&status, &requests}, func() error { answers[status] = requests; return nil }); err != nil {
		m.Fatal(err)
	}
	results := map[string]int{}
	for _, status := range []string{"accepted", "failed", "skipped", "unknown", "pending"} {
		results[status] = m.count("deliveries WHERE status = $1", status)
	}
	acceptances := m.count("provider.acceptances")
	duplicates := acceptances - m.count("(SELECT DISTINCT d.campaign_id, d.customer_id, d.channel FROM provider.acceptances a JOIN deliveries d ON d.id::text = a.idempotency_key) people")
	mismatches := m.count(`provider.acceptances a LEFT JOIN deliveries d ON d.id::text = a.idempotency_key
		WHERE (a.channel, a.recipient, a.subject, a.body) IS DISTINCT FROM (d.channel, 'synthetic-' || d.customer_id, d.subject, d.body)`)
	unknownKeys := m.count("provider.requests WHERE idempotency_key IS NULL OR idempotency_key NOT IN (SELECT id::text FROM deliveries)")
	resent := len(n.starts) - len(sent)
	m.Logf("COUNT %s | %d deliveries: %v | POSTs sent %d, arrived %d, resent %d | lookups %d | provider answered %v, workers got %v | acceptances %d, duplicates %d, payload mismatches %d",
		name, len(channels), results, len(n.starts), arrived, resent, n.lookups, answers, n.statuses, acceptances, duplicates, mismatches)

	if len(channels) != want.deliveries || results["accepted"] != want.deliveries || acceptances != want.deliveries {
		m.Errorf("%s: want %d accepted deliveries and acceptances", name, want.deliveries)
	}
	if duplicates != 0 || mismatches != 0 || unknownKeys != 0 {
		m.Errorf("%s: %d duplicates, %d payload mismatches, %d requests with a wrong key", name, duplicates, mismatches, unknownKeys)
	}
	// A worker gives a slot back if it could not use it within 100 ms.
	unused := m.count("slots") - len(n.starts)
	if unused > 0 {
		m.Logf("COUNT %s: %d slots given back", name, unused)
	}
	if arrived != len(n.starts) || unused < 0 || m.count("(SELECT FROM deliveries GROUP BY () HAVING sum(attempts) = $1) same", len(n.starts)) != 1 {
		m.Errorf("%s: %d requests sent and %d arrived differ, or attempts and slots do", name, len(n.starts), arrived)
	}
	if want.stalled {
		// Only the first request of each message may create something, repeats answer 200.
		if answers[http.StatusCreated] != want.deliveries || answers[http.StatusCreated]+answers[http.StatusOK] != arrived {
			m.Errorf("%s: unexpected answers", name)
		}
		return
	}
	if want.received == nil {
		want.received = want.answers
	}
	// Before a repeat, a lookup can come too early and is then made again.
	if !maps.Equal(answers, want.answers) || !maps.Equal(n.statuses, want.received) || n.lookups < want.lookups || resent == 0 && n.lookups != want.lookups {
		m.Errorf("%s: want answers %v, received %v and %d lookups", name, want.answers, want.received, want.lookups)
	}
}

// stalling holds every request that arrives in the first 400 ms of each 1.5 seconds and
// lets them continue together.
func stalling(w http.ResponseWriter, r *http.Request, accept func(http.ResponseWriter)) {
	if phase := time.Now().UnixMilli() % 1500; phase < 400 {
		time.Sleep(time.Duration(400-phase) * time.Millisecond)
	}
	accept(w)
}

// slowly delays the response after the provider has accepted the message. The provider
// runs once, and the worker gets its real status, headers and body.
func slowly(w http.ResponseWriter, _ *http.Request, accept func(http.ResponseWriter)) {
	answer := httptest.NewRecorder()
	accept(answer)
	time.Sleep(100 * time.Millisecond)
	maps.Copy(w.Header(), answer.Header())
	w.WriteHeader(answer.Code)
	_, _ = w.Write(answer.Body.Bytes())
}

// scenario is a provider with one kind of trouble. All of them accept every message in the end.
type scenario struct {
	name string
	// provider starts it for the given number of deliveries and says what must happen.
	provider func(s *shop, deliveries int) (url string, want expected)
}

type hook = func(http.ResponseWriter, *http.Request, func(http.ResponseWriter))

func everythingWorks(h hook) func(*shop, int) (string, expected) {
	return func(s *shop, n int) (string, expected) {
		return s.provide(h), expected{deliveries: n, answers: map[int]int{201: n}}
	}
}

var (
	steady       = scenario{"steady", everythingWorks(nil)}
	slowNetwork  = scenario{"stalling", everythingWorks(stalling)}
	slowResponse = scenario{"100 ms after acceptance", everythingWorks(slowly)}
	// The provider's own simulation waits after it noted the arrival.
	slowProvider = scenario{"100 ms before processing", func(s *shop, n int) (string, expected) {
		url, _ := s.simulate(provider.Rule{On: "send", DelayMS: 100})
		return url, expected{deliveries: n, answers: map[int]int{201: n}}
	}}
	// Every fifth message is accepted, but the worker gets a 500. A lookup finds it, so
	// nothing is sent again.
	lostResult = scenario{"accepted, but every 5th answer is 500", func(s *shop, n int) (string, expected) {
		var count atomic.Int64
		url := s.provide(func(w http.ResponseWriter, _ *http.Request, accept func(http.ResponseWriter)) {
			if count.Add(1)%5 == 0 {
				accept(httptest.NewRecorder())
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			accept(w)
		})
		return url, expected{deliveries: n, answers: map[int]int{201: n}, received: map[int]int{201: n - n/5, 500: n / 5}, lookups: n / 5}
	}}
	// Every fifth message is refused with a 500 the first time and nothing is accepted.
	// Only a second POST can deliver it. The provider itself refuses, so it notes these
	// arrivals like all others. Never three in a row, so the channel does not pause and
	// the retries mix with the first attempts.
	refusedOnce = scenario{"every 5th message refused once with 500", func(s *shop, n int) (string, expected) {
		refuse := &provider.Simulation{}
		if err := refuse.Set(provider.Rule{On: "send", Status: 500}); err != nil {
			s.Fatal(err)
		}
		works, fails := provider.Handler(s.pool, nil), provider.Handler(s.pool, refuse)
		var count atomic.Int64
		var seen sync.Map
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				if _, again := seen.LoadOrStore(r.Header.Get("Idempotency-Key"), true); !again && count.Add(1)%5 == 0 {
					fails.ServeHTTP(w, r)
					return
				}
			}
			works.ServeHTTP(w, r)
		}))
		s.Cleanup(server.Close)
		return server.URL, expected{deliveries: n, answers: map[int]int{201: n, 500: n / 5}, lookups: n / 5}
	}}
)

// run delivers two campaigns to the same people with several workers.
func (sc scenario) run(t *testing.T, workers, people int, tune func(*shop, *delivery.Worker)) *measurement {
	s := newShop(t)
	s.crowd(people)
	s.mustApprove(s.draft())
	s.mustApprove(s.draft())
	m := s.measure()
	url, want := sc.provider(s, 2*(2*people+4))
	w := m.worker(url)
	if tune != nil {
		tune(s, &w)
	}
	for range workers - 1 {
		s.start(w)
	}
	s.deliver(w)
	m.verify(fmt.Sprintf("%d workers, %s", workers, sc.name), want)
	return m
}

// mixed counts the retries that had a first request of the same channel within half a
// second, so that both used up the same limit.
func (m *measurement) mixed() (n int) {
	m.Helper()
	return m.count(`(SELECT DISTINCT r.id FROM (SELECT *, row_number() OVER (PARTITION BY idempotency_key ORDER BY received_at) AS n FROM provider.requests) r
		JOIN (SELECT DISTINCT ON (idempotency_key) * FROM provider.requests ORDER BY idempotency_key, received_at) f
			ON f.channel = r.channel AND f.received_at BETWEEN r.received_at - interval '0.5 seconds' AND r.received_at + interval '0.5 seconds'
		WHERE r.n > 1) retries`)
}

// later makes the messages of the second campaign due one after another between from and
// to. Retries queue behind everything that was already due, so with one backlog they
// would only be sent when all first requests are done.
func (s *shop) later(from, to time.Duration) {
	s.Helper()
	s.exec(`UPDATE deliveries d SET available_at = now() + $1::interval + ($2::interval - $1::interval) * random()
		WHERE campaign_id = (SELECT id FROM campaigns ORDER BY approved_at DESC LIMIT 1)`, from, to)
}

// TestWorkersShareTheLimit covers small versions of the measured scenarios. They show
// these workloads on this machine. `make measure` covers more.
func TestWorkersShareTheLimit(t *testing.T) {
	for _, sc := range []scenario{steady, slowNetwork, slowProvider, slowResponse, lostResult} {
		t.Run(sc.name, func(t *testing.T) { sc.run(t, 3, 70, nil) })
	}
	t.Run(refusedOnce.name, func(t *testing.T) {
		// Shorter waits than in production.
		m := refusedOnce.run(t, 3, 70, func(s *shop, w *delivery.Worker) {
			w.Settle, w.Backoff = 300*time.Millisecond, 200*time.Millisecond
			s.later(300*time.Millisecond, 2*time.Second)
		})
		if n := m.mixed(); n < 20 {
			t.Errorf("only %d retries were sent among first requests", n)
		}
	})
}

func TestOpenRequestsAreLimitedAcrossWorkers(t *testing.T) {
	s := newShop(t)
	s.crowd(40)
	s.exec("UPDATE customers SET email_consent = false")
	s.mustApprove(s.draft())
	var open, most atomic.Int32
	url := s.provide(func(w http.ResponseWriter, r *http.Request, accept func(http.ResponseWriter)) {
		n := open.Add(1)
		for old := most.Load(); n > old && !most.CompareAndSwap(old, n); old = most.Load() {
		}
		time.Sleep(300 * time.Millisecond)
		open.Add(-1)
		accept(w)
	})
	s.start(s.worker(url))
	s.start(s.worker(url))
	s.deliver(s.worker(url))
	if most.Load() != 10 {
		t.Errorf("%d requests were open at once, want 10", most.Load())
	}
}

// TestASlowSlotIsGivenBack stops every worker between its slot and its request.
func TestASlowSlotIsGivenBack(t *testing.T) {
	s := newShop(t)
	s.mustApprove(s.draft())
	s.exec(`CREATE FUNCTION slow() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_sleep(0.15); RETURN NEW; END $$`)
	s.exec(`CREATE TRIGGER slow BEFORE UPDATE OF next_at ON channel_pacing FOR EACH ROW EXECUTE FUNCTION slow()`)
	stop := s.start(s.worker(s.provide(nil)))
	time.Sleep(time.Second)
	stop()
	if s.count("provider.requests") != 0 || s.count("deliveries WHERE status = 'pending' AND attempts = 0 AND NOT uncertain") != 4 {
		t.Fatalf("%d requests with an old slot, %s", s.count("provider.requests"), s.results())
	}
	s.exec("DROP TRIGGER slow ON channel_pacing")
	s.deliver(s.worker(s.provide(nil)))
	if s.results() != allAccepted || s.count("deliveries WHERE attempts = 1") != 4 {
		t.Errorf("got %s", s.results())
	}
}

// TestMeasureRates takes minutes and runs only with `make measure`. All timings are the
// defaults. The numbers in DECISIONS.md D5 come from here.
func TestMeasureRates(t *testing.T) {
	if os.Getenv("MEASURE") == "" {
		t.Skip("run make measure")
	}
	for _, sc := range []scenario{steady, slowProvider, slowResponse, lostResult} {
		for _, workers := range []int{1, 3, 5, 6} {
			t.Run(fmt.Sprintf("%s/%d", sc.name, workers), func(t *testing.T) { sc.run(t, workers, 200, nil) })
		}
	}
	for _, workers := range []int{1, 3, 5, 6} {
		t.Run(fmt.Sprintf("%s/%d", refusedOnce.name, workers), func(t *testing.T) {
			// The worker's own settings: a retry comes at least 10 seconds after the refusal.
			// The second campaign falls due then, faster than the limit allows.
			m := refusedOnce.run(t, workers, 200, func(s *shop, _ *delivery.Worker) { s.later(9*time.Second, 12*time.Second) })
			n := m.mixed()
			t.Logf("COUNT %d workers: %d retries sent among first requests", workers, n)
			if n < 60 {
				t.Error("too few retries met first requests")
			}
		})
	}
	for _, stall := range []time.Duration{400 * time.Millisecond, 21 * time.Second, 60 * time.Second} {
		for _, workers := range []int{1, 3, 5, 6} {
			name := fmt.Sprintf("%s stall", stall)
			t.Run(fmt.Sprintf("%s/%d", name, workers), func(t *testing.T) {
				if stall < time.Second {
					measureHeld(t, workers, name+" every 1.5s", stall, 1500*time.Millisecond)
					return
				}
				t.Parallel()
				measureHeld(t, workers, name, stall, 0)
			})
		}
	}
}

// measureHeld puts a network in front of the provider that holds the bytes of every
// connection and releases them together, also those whose sender has given up. The stall
// comes back every period, or happens once after a second.
func measureHeld(t *testing.T, workers int, name string, stall, period time.Duration) {
	s := newShop(t)
	s.crowd(200)
	s.mustApprove(s.draft())
	m := s.measure()
	begin := time.Now()
	held := func() time.Duration {
		since := time.Since(begin) - time.Second
		if period > 0 && since > 0 {
			since %= period
		}
		if since < 0 || since >= stall {
			return 0
		}
		return stall - since
	}
	target := httptest.NewServer(provider.Handler(s.pool, nil))
	t.Cleanup(target.Close)
	front, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { front.Close() })
	go func() {
		for {
			in, err := front.Accept()
			if err != nil {
				return
			}
			go func() {
				out, err := net.Dial("tcp", target.Listener.Addr().String())
				if err != nil {
					in.Close()
					return
				}
				go func() { _, _ = io.Copy(in, out); in.Close() }()
				buffer := make([]byte, 64<<10)
				for {
					n, err := in.Read(buffer)
					time.Sleep(held())
					if n > 0 {
						_, _ = out.Write(buffer[:n])
					}
					if err != nil {
						// The provider reads what was sent before the sender hung up.
						time.Sleep(200 * time.Millisecond)
						out.Close()
						return
					}
				}
			}()
		}
	}()
	url := "http://" + front.Addr().String()
	for range workers - 1 {
		s.start(m.worker(url))
	}
	s.deliver(m.worker(url))
	m.verify(fmt.Sprintf("%d workers, %s", workers, name), expected{deliveries: 404, stalled: true})
}
