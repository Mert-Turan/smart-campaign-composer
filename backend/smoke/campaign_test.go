package smoke

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaign/internal/campaign"
	"smartcampaign/internal/content"
	"smartcampaign/internal/database"
	"smartcampaign/internal/llm"
	"smartcampaign/internal/segment"
)

var databases atomic.Int64

// emptyDatabase creates a database next to the test database. The stack's worker does
// not know it, so a test decides alone who claims its deliveries.
func emptyDatabase(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	_, admin := openDatabase(t) // refuses anything but the test server
	patience := time.Minute
	if os.Getenv("MEASURE") != "" {
		patience = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	t.Cleanup(cancel)
	name := fmt.Sprintf("%s_%d_%d", testDatabase, os.Getpid(), databases.Add(1))
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	config := admin.Config()
	config.ConnConfig.Database = name
	config.MaxConns = 30
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return ctx, pool
}

type shop struct {
	*testing.T
	ctx     context.Context
	pool    *pgxpool.Pool
	url     string
	content *content.Service
}

// newShop is an isolated backend with the six fixtures, seeded now.
func newShop(t *testing.T) *shop {
	t.Helper()
	ctx, pool := emptyDatabase(t)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := database.Seed(ctx, pool, time.Now()); err != nil {
		t.Fatal(err)
	}
	s := &shop{t, ctx, pool, "", &content.Service{Model: says(goodDraft), DB: pool}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /campaigns/{id}/content", s.content.Generate)
	mux.HandleFunc("POST /campaigns/{id}/revisions", s.content.Save)
	(&campaign.Service{DB: pool, Now: time.Now}).Register(mux)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	s.url = server.URL
	return s
}

func (s *shop) exec(sql string, args ...any) {
	s.Helper()
	if _, err := s.pool.Exec(s.ctx, sql, args...); err != nil {
		s.Fatal(err)
	}
}

func (s *shop) count(sql string, args ...any) (n int) {
	s.Helper()
	if err := s.pool.QueryRow(s.ctx, "SELECT count(*) FROM "+sql, args...).Scan(&n); err != nil {
		s.Fatal(err)
	}
	return n
}

func (s *shop) analyze() string {
	s.Helper()
	p, err := segment.Previewer{Model: llm.Mock{}, DB: s.pool, Now: time.Now}.Preview(s.ctx, loadEvaluation(s.T)[0].Brief)
	if err != nil {
		s.Fatal(err)
	}
	return p.CampaignID
}

// draft is a campaign with revision 1.
func (s *shop) draft() string {
	s.Helper()
	id := s.analyze()
	if _, last := generate(s.T, s.ctx, s.url, id).rest(s.T); last.name != "complete" {
		s.Fatalf("got %+v", last)
	}
	return id
}

func call(t *testing.T, method, url, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, bytes.NewReader([]byte(body)))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(raw)
}

func (s *shop) approve(id string, revision, version int) (int, string) {
	s.Helper()
	return call(s.T, "POST", s.url+"/campaigns/"+id+"/approval", fmt.Sprintf(`{"revision":%d,"audience_version":%d}`, revision, version))
}

func (s *shop) mustApprove(id string) {
	s.Helper()
	if status, body := s.approve(id, 1, 1); status != 200 {
		s.Fatalf("approval: got %d %s", status, body)
	}
}

func (s *shop) review(id string) campaign.Review {
	s.Helper()
	status, body := call(s.T, "GET", s.url+"/campaigns/"+id, "")
	if status != 200 {
		s.Fatalf("review: got %d %s", status, body)
	}
	return decode[campaign.Review](s.T, body)
}

func (s *shop) expect(what string, wantStatus int, wantBody string, status int, body string) {
	s.Helper()
	if status != wantStatus || !strings.Contains(body, wantBody) {
		s.Errorf("%s: got %d %s, want %d with %s", what, status, body, wantStatus, wantBody)
	}
}

func TestReviewShowsWhatWillBeApproved(t *testing.T) {
	s := newShop(t)
	s.exec("UPDATE customers SET first_name = '  ' WHERE id = 3")
	id := s.analyze()
	if r := s.review(id); r.State != "draft" || r.Content != nil || r.Progress != nil {
		t.Errorf("before the draft: %+v", r)
	}
	generate(t, s.ctx, s.url, id).rest(t)
	r := s.review(id)
	if r.Content.Revision != 1 || r.Content.Content.SMSBody == "" || r.AudienceVersion != 1 || r.Preview.Offer.Percent != 30_00 ||
		r.Preview.Audience != (segment.Counts{MatchedCustomers: 3, EligibleSMS: 2, EligibleEmail: 2, PlannedDeliveries: 4}) ||
		r.Content.Assignments != (content.Assignments{SMS: content.Tally{Personalized: 2}, Email: content.Tally{Personalized: 1, NeutralMissingName: 1}}) {
		t.Errorf("got %+v %+v", r, r.Content)
	}
	_, body := call(t, "GET", s.url+"/campaigns/"+id, "")
	if strings.Contains(body, "Ayşe") || strings.Contains(body, "Fatih") {
		t.Error("a customer name left the backend")
	}
	for _, unknown := range []string{"00000000-0000-0000-0000-000000000000", "1"} {
		status, body := call(t, "GET", s.url+"/campaigns/"+unknown, "")
		s.expect("unknown campaign", 404, "campaign_not_found", status, body)
	}
}

func TestApprovalRefusals(t *testing.T) {
	s := newShop(t)
	post := func(id, body string) (int, string) {
		return call(t, "POST", s.url+"/campaigns/"+id+"/approval", body)
	}
	id := s.analyze()
	status, body := s.approve(id, 1, 1)
	s.expect("no draft", 409, "content_missing", status, body)
	generate(t, s.ctx, s.url, id).rest(t)
	for _, request := range []string{
		`{"revision":1,"audience_version":1,"offer":50}`, `{"revision":1,"audience_version":1,"recipients":[2]}`, `{"revision":"1"}`, ``,
	} {
		status, body = post(id, request)
		s.expect(request, 400, "invalid_request", status, body)
	}
	edit := decode[content.Content](t, goodDraft)
	edit.EmailSubject = "Yeni konu"
	save(t, s.url, id, 1, edit)
	status, body = s.approve(id, 1, 1)
	s.expect("stale revision", 409, `"code":"content_changed","message":"Newer messages were saved since you reviewed them.","revision":2`, status, body)
	status, body = s.approve(id, 3, 1)
	s.expect("future revision", 409, "content_changed", status, body)
	status, body = s.approve(id, 2, 2)
	s.expect("another audience", 409, "audience_changed", status, body)

	// Content that somehow got past the write path is still refused.
	s.exec("INSERT INTO content_revisions SELECT campaign_id, 3, now(), 'edited', greeting, neutral_greeting, '%90 indirim', email_subject, email_body FROM content_revisions WHERE campaign_id = $1 AND revision = 2", id)
	status, body = s.approve(id, 3, 1)
	s.expect("invalid content", 409, "invalid_content", status, body)

	s.exec("DELETE FROM campaign_recipients WHERE campaign_id = $1", id)
	save(t, s.url, id, 3, edit)
	status, body = s.approve(id, 4, 1)
	s.expect("empty audience", 409, "audience_empty", status, body)

	if n := s.count("deliveries"); n != 0 {
		t.Errorf("%d deliveries were created", n)
	}
}

func TestChangedAudienceNeedsANewReview(t *testing.T) {
	for name, tc := range map[string]struct {
		change, want string
		after        segment.Counts // of the refreshed audience
	}{
		"purchase":              {"UPDATE customers SET last_purchase_at = now() WHERE id = 1", `{"left_segment":1,"consent_withdrawn":0,"name_changed":0}`, segment.Counts{MatchedCustomers: 2, EligibleSMS: 1, EligibleEmail: 1, PlannedDeliveries: 2}},
		"purchase, cart refill": {"UPDATE customers SET last_purchase_at = now(), last_cart_addition_at = now() + interval '1 microsecond' WHERE id = 1", `"left_segment":1`, segment.Counts{MatchedCustomers: 3, EligibleSMS: 2, EligibleEmail: 2, PlannedDeliveries: 4}},
		"empty cart":            {"UPDATE customers SET cart_item_count = 0 WHERE id = 1", `"left_segment":1`, segment.Counts{MatchedCustomers: 2, EligibleSMS: 1, EligibleEmail: 1, PlannedDeliveries: 2}},
		"unknown cart":          {"UPDATE customers SET cart_item_count = NULL WHERE id = 1", `"left_segment":1`, segment.Counts{MatchedCustomers: 2, EligibleSMS: 1, EligibleEmail: 1, PlannedDeliveries: 2}},
		"moved":                 {"UPDATE customers SET city = 'Izmir' WHERE id = 1", `"left_segment":1`, segment.Counts{MatchedCustomers: 2, EligibleSMS: 1, EligibleEmail: 1, PlannedDeliveries: 2}},
		"deleted":               {"DELETE FROM customers WHERE id = 1", `"left_segment":1`, segment.Counts{MatchedCustomers: 2, EligibleSMS: 1, EligibleEmail: 1, PlannedDeliveries: 2}},
		"one channel withdrawn": {"UPDATE customers SET email_consent = false WHERE id = 1", `"consent_withdrawn":1`, segment.Counts{MatchedCustomers: 3, EligibleSMS: 2, EligibleEmail: 1, PlannedDeliveries: 3}},
		"name":                  {"UPDATE customers SET first_name = NULL WHERE id = 1", `"name_changed":1`, segment.Counts{MatchedCustomers: 3, EligibleSMS: 2, EligibleEmail: 2, PlannedDeliveries: 4}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newShop(t)
			id := s.draft()
			s.exec(tc.change)
			status, body := s.approve(id, 1, 1)
			s.expect("approval", 409, tc.want, status, body)
			s.expect("approval", 409, "audience_changed", status, body)

			refresh := func() (int, string) {
				return call(t, "POST", s.url+"/campaigns/"+id+"/audience", `{"audience_version":1}`)
			}
			status, body = refresh()
			r := decode[campaign.Review](t, body)
			if status != 200 || r.AudienceVersion != 2 || r.Preview.Audience != tc.after || r.Content.Revision != 1 {
				t.Errorf("refresh: got %d %+v %+v", status, r, r.Preview)
			}
			if _, body = refresh(); decode[campaign.Review](t, body).AudienceVersion != 2 {
				t.Error("a repeated refresh replaced the audience again")
			}
			status, body = s.approve(id, 1, 1)
			s.expect("approval of the old audience", 409, "audience_changed", status, body)
			if n := s.count("deliveries"); n != 0 {
				t.Fatalf("%d deliveries before the new review", n)
			}
			status, body = s.approve(id, 1, 2)
			s.expect("approval after review", 200, `"state":"queued"`, status, body)
			if n := s.count("deliveries"); n != tc.after.PlannedDeliveries {
				t.Errorf("got %d deliveries, want %d", n, tc.after.PlannedDeliveries)
			}
			status, body = call(t, "POST", s.url+"/campaigns/"+id+"/audience", `{"audience_version":2}`)
			s.expect("refresh after approval", 409, "campaign_approved", status, body)
		})
	}

	t.Run("newly eligible people are neither added nor in the way", func(t *testing.T) {
		s := newShop(t)
		id := s.draft()
		s.exec("UPDATE customers SET last_purchase_at = NULL WHERE id = 2")
		s.exec("UPDATE customers SET sms_consent = true WHERE id = 3")
		s.exec("UPDATE customers SET last_cart_addition_at = now() WHERE id = 1") // another item in the cart
		s.mustApprove(id)
		if n := s.count("deliveries"); n != 4 {
			t.Errorf("got %d deliveries, want 4", n)
		}
	})
}

// TestTimeAloneNeedsANewReviewOnlyLater approves on both sides of segment.CountFor.
func TestTimeAloneNeedsANewReviewOnlyLater(t *testing.T) {
	for name, tc := range map[string]struct {
		change string
		after  time.Duration
		want   int
	}{
		"out of the window, recently counted": {"", segment.CountFor, 200},
		"out of the window, counted earlier":  {"", segment.CountFor + time.Microsecond, 409},
		"still in the window much later":      {"UPDATE customers SET last_cart_addition_at = now()", 48 * time.Hour, 200},
		"a purchase never waits":              {"UPDATE customers SET last_purchase_at = now() WHERE id = 1", 0, 409},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newShop(t)
			id := s.draft()
			// Everybody's cart addition leaves the 30 days one minute after the count.
			s.exec("UPDATE customers SET last_purchase_at = NULL, last_cart_addition_at = evaluated_at - interval '720 hours' + interval '1 minute' FROM campaigns")
			if tc.change != "" {
				s.exec(tc.change)
			}
			var counted time.Time
			if err := s.pool.QueryRow(s.ctx, "SELECT evaluated_at FROM campaigns").Scan(&counted); err != nil {
				t.Fatal(err)
			}
			mux := http.NewServeMux()
			(&campaign.Service{DB: s.pool, Now: func() time.Time { return counted.Add(tc.after) }}).Register(mux)
			server := httptest.NewServer(mux)
			defer server.Close()
			s.url = server.URL
			if status, body := s.approve(id, 1, 1); status != tc.want {
				t.Errorf("got %d %s, want %d", status, body, tc.want)
			}
		})
	}
}

func TestApprovalHappensOnceOrNotAtAll(t *testing.T) {
	s := newShop(t)
	id := s.draft()

	// The database fails while the second channel is being stored.
	s.exec(`CREATE FUNCTION fail() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected'; END $$`)
	s.exec(`CREATE TRIGGER fail BEFORE INSERT ON deliveries FOR EACH ROW WHEN (NEW.channel = 'email' AND NEW.customer_id = 3) EXECUTE FUNCTION fail()`)
	status, body := s.approve(id, 1, 1)
	s.expect("failing approval", 503, "campaign_unavailable", status, body)
	if strings.Contains(body, "injected") {
		t.Error("the response leaks the underlying error")
	}
	if r := s.review(id); r.State != "draft" || s.count("deliveries") != 0 {
		t.Fatalf("a failed approval left %+v", r)
	}
	s.exec("DROP TRIGGER fail ON deliveries")

	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if status, body := s.approve(id, 1, 1); status != 200 {
				t.Errorf("concurrent approval: got %d %s", status, body)
			}
		})
	}
	wg.Wait()
	first := s.review(id)
	status, body = s.approve(id, 1, 1)
	s.expect("repeated approval", 200, `"state":"queued"`, status, body)
	if again := s.review(id); !again.ApprovedAt.Equal(*first.ApprovedAt) || s.count("deliveries") != 4 {
		t.Errorf("approval changed from %s to %s with %d deliveries", first.ApprovedAt, again.ApprovedAt, s.count("deliveries"))
	}
	status, body = s.approve(id, 2, 1)
	s.expect("another revision", 409, `"code":"campaign_approved"`, status, body)

	edit := decode[content.Content](t, goodDraft)
	edit.EmailSubject = "Yeni konu"
	status, body = save(t, s.url, id, 1, edit)
	s.expect("edit after approval", 409, "campaign_approved", status, body)
	status, body = call(t, "POST", s.url+"/campaigns/"+id+"/content", "")
	s.expect("generation after approval", 409, "campaign_approved", status, body)
}

// waitForLock returns once another session waits for a lock in this database.
func (s *shop) waitForLock() {
	s.Helper()
	for s.count("pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'") == 0 {
		if s.ctx.Err() != nil {
			s.Fatal("nobody waits for a lock")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestRevisionsRaceWithApproval(t *testing.T) {
	s := newShop(t)
	edit := decode[content.Content](t, goodDraft)
	edit.EmailSubject = "Yeni konu"
	type answer struct {
		status int
		body   string
	}
	// The other side holds the campaign's row and commits while the request waits.
	during := func(id, sql string, request func() (int, string)) answer {
		done := make(chan answer, 1)
		err := pgx.BeginFunc(s.ctx, s.pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(s.ctx, "SELECT 1 FROM campaigns WHERE id = $1::uuid FOR UPDATE", id); err != nil {
				return err
			}
			go func() { status, body := request(); done <- answer{status, body} }()
			s.waitForLock()
			_, err := tx.Exec(s.ctx, sql, id)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return <-done
	}

	id := s.draft()
	a := during(id, "UPDATE campaigns SET approved_revision = 1, approved_at = now() WHERE id = $1::uuid", func() (int, string) { return save(t, s.url, id, 1, edit) })
	s.expect("edit that waited for an approval", 409, "campaign_approved", a.status, a.body)
	if n := revisions(t, s.ctx, s.pool, id); n != 1 {
		t.Errorf("got %d revisions", n)
	}

	id = s.draft()
	a = during(id, "INSERT INTO content_revisions SELECT campaign_id, 2, now(), 'edited', greeting, neutral_greeting, sms_body, 'Yeni', email_body FROM content_revisions WHERE campaign_id = $1::uuid",
		func() (int, string) { return s.approve(id, 1, 1) })
	s.expect("approval that waited for an edit", 409, "content_changed", a.status, a.body)

	// Whoever wins, the approved text is the one that was named.
	for range 15 {
		id := s.draft()
		var saved, approved int
		var wg sync.WaitGroup
		wg.Go(func() { saved, _ = save(t, s.url, id, 1, edit) })
		wg.Go(func() { approved, _ = s.approve(id, 1, 1) })
		wg.Wait()
		changed := s.count("deliveries WHERE campaign_id = $1::uuid AND subject = $2", id, edit.EmailSubject)
		if (saved == 200) == (approved == 200) || changed != 0 {
			t.Fatalf("edit %d, approval %d, %d changed deliveries", saved, approved, changed)
		}
	}

	// A generation that is still running when the campaign gets approved.
	id = s.draft()
	started, release := make(chan struct{}), make(chan struct{})
	s.content.Model = modelFunc(func(ctx context.Context, in content.Input, emit func([]byte) error) error {
		close(started)
		<-release
		return says(goodDraft)(ctx, in, emit)
	})
	stream := generate(t, s.ctx, s.url, id)
	<-started
	s.mustApprove(id)
	close(release)
	if _, last := stream.rest(t); last.name != "error" || errorCode(t, last.data) != "campaign_approved" {
		t.Errorf("late generation: got %+v", last)
	}
	if n := revisions(t, s.ctx, s.pool, id); n != 1 {
		t.Errorf("got %d revisions", n)
	}
}

// interruptedDB changes customers between the audience query and the snapshot.
type interruptedDB struct {
	*pgxpool.Pool
	calls  int
	change func()
}

func (d *interruptedDB) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if d.calls++; d.calls == 2 {
		d.change()
	}
	return d.Pool.Query(ctx, sql, args...)
}

func TestSnapshotIsWhatWasCounted(t *testing.T) {
	s := newShop(t)
	db := &interruptedDB{Pool: s.pool, change: func() {
		s.exec("DELETE FROM customers WHERE id = 1")
		s.exec("UPDATE customers SET first_name = 'Changed', email_consent = false WHERE id = 3")
	}}
	p, err := segment.Previewer{Model: llm.Mock{}, DB: db, Now: time.Now}.Preview(s.ctx, loadEvaluation(t)[0].Brief)
	if err != nil {
		t.Fatal(err)
	}
	if r := s.review(p.CampaignID); r.Preview.Audience != p.Audience || p.Audience.PlannedDeliveries != 4 {
		t.Errorf("counted %+v but stored %+v", p.Audience, r.Preview.Audience)
	}
	if s.count("campaign_recipients WHERE first_name IN ('Ayşe', 'Ceren')") != 2 {
		t.Error("the snapshot has names from another moment")
	}
}

func TestUpgradeKeepsExistingCampaigns(t *testing.T) {
	ctx, pool := emptyDatabase(t)
	s := &shop{T: t, ctx: ctx, pool: pool}
	s.exec("CREATE TABLE schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())")
	for _, name := range []string{"migrations/0001_customers.sql", "migrations/0002_campaigns.sql"} {
		sql, err := os.ReadFile("../internal/database/" + name)
		if err != nil {
			t.Fatal(err)
		}
		s.exec(string(sql))
		s.exec("INSERT INTO schema_migrations (name) VALUES ($1)", name)
	}
	s.exec(`WITH c AS (INSERT INTO campaigns (brief, language, city, window_days, discount_basis_points, content_preferences, evaluated_at)
			VALUES ('old', 'tr', 'Istanbul', 30, 3000, '{}', now()) RETURNING id),
		r AS (INSERT INTO campaign_recipients SELECT id, n, 'A', true, false FROM c, generate_series(1, 2) n)
		INSERT INTO content_revisions SELECT id, 1, now(), 'generated', 'Hi {{first_name}},', 'Hi,', '%30', 'x', '%30' FROM c`)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if s.count("campaigns WHERE brief = 'old' AND matched_customers = 2 AND audience_version = 1 AND approved_at IS NULL") != 1 ||
		s.count("campaign_recipients") != 2 || s.count("content_revisions") != 1 {
		t.Error("the upgrade changed existing data")
	}
}

// TestStackDeliversAnApprovedCampaign goes through nginx, the API, the worker and the
// mock provider as they run in Compose, and reads live progress.
func TestStackDeliversAnApprovedCampaign(t *testing.T) {
	ctx, pool := openDatabase(t)
	s := &shop{T: t, ctx: ctx, pool: pool, url: "http://web/api"}
	s.exec("UPDATE channel_pacing SET paused_until = now() + interval '1 hour' WHERE channel = 'sms'") // hold SMS back
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = pool.Exec(ctx, "UPDATE channel_pacing SET paused_until = now()")
		_, _ = pool.Exec(ctx, "UPDATE customers SET sms_consent = true WHERE id = 6")
	})
	brief, _ := json.Marshal(map[string]string{"brief": loadEvaluation(t)[0].Brief})
	_, body := call(t, "POST", s.url+"/audience/preview", string(brief))
	id := decode[segment.Preview](t, body).CampaignID
	if _, last := generate(t, ctx, s.url, id).rest(t); last.name != "complete" {
		t.Fatalf("got %+v", last)
	}
	const requests = "provider.requests WHERE idempotency_key IN (SELECT id::text FROM deliveries WHERE campaign_id = $1::uuid)"
	status, body := call(t, "GET", s.url+"/campaigns/"+id+"/events", "")
	s.expect("progress before approval", 404, "campaign_not_found", status, body)
	if s.count(requests, id) != 0 || s.count("deliveries WHERE campaign_id = $1::uuid", id) != 0 {
		t.Fatal("something was sent before approval")
	}
	s.mustApprove(id)
	s.mustApprove(id)
	s.exec("UPDATE customers SET sms_consent = false WHERE id = 6") // Fatih

	req, _ := http.NewRequestWithContext(ctx, "GET", s.url+"/campaigns/"+id+"/events", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	events := newStream(res)
	var p campaign.Progress
	pings := 0
	next := func() bool {
		switch e := events.next(); e.name {
		case "":
			return false
		case "ping": // the page notices a dead connection when these stay away
			pings++
		default:
			p = decode[campaign.Progress](t, e.data)
		}
		return true
	}
	for p.Email.Accepted < 2 {
		if !next() {
			t.Fatalf("the stream ended early: %+v", p)
		}
	}
	for pings == 0 && next() {
	}
	if p.State != "sending" || p.SMS.Pending != 2 || !p.SMS.Paused || p.Email.Paused || pings != 1 {
		t.Errorf("with SMS held back: %+v, %d pings", p, pings)
	}
	s.exec("UPDATE channel_pacing SET paused_until = now() WHERE channel = 'sms'")
	for next() {
	}
	want := campaign.Progress{
		State: "completed", Email: campaign.Tally{Total: 2, Accepted: 2}, SMS: campaign.Tally{Total: 2, Accepted: 1, Skipped: 1},
		Outcomes: []campaign.Outcome{{Status: "skipped", Reason: "consent_withdrawn", Count: 1}},
	}
	if fmt.Sprint(p) != fmt.Sprint(want) {
		t.Errorf("got %+v, want %+v", p, want)
	}
	if n := s.count(requests, id); n != 3 {
		t.Errorf("the provider got %d requests, want 3", n)
	}
	if r := s.review(id); r.State != "completed" {
		t.Errorf("after a reload: %+v", r)
	}
}
