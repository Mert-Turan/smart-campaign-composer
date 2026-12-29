package smoke

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaign/internal/content"
	"smartcampaign/internal/llm"
	"smartcampaign/internal/segment"
)

const goodDraft = `{"greeting":"Merhaba {{first_name}},","neutral_greeting":"Merhaba,","sms_body":"Sepetin hazır, %30 indirim de.","email_subject":"Sepetin hazır","email_body":"Bekliyoruz.\n\n%30 indirimle tamamla."}`

// modelFunc is a scripted model.
type modelFunc func(ctx context.Context, in content.Input, emit func([]byte) error) error

func (f modelFunc) GenerateContent(ctx context.Context, in content.Input, emit func([]byte) error) error {
	return f(ctx, in, emit)
}

func says(chunks ...string) modelFunc {
	return func(_ context.Context, _ content.Input, emit func([]byte) error) error {
		for _, chunk := range chunks {
			if err := emit([]byte(chunk)); err != nil {
				return err
			}
		}
		return nil
	}
}

func contentHandler(s *content.Service) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /campaigns/{id}/content", s.Generate)
	mux.HandleFunc("POST /campaigns/{id}/revisions", s.Save)
	return mux
}

func serve(t *testing.T, s *content.Service) string {
	server := httptest.NewServer(contentHandler(s))
	t.Cleanup(server.Close)
	return server.URL
}

// newCampaign stores a 30% campaign with four recipients: a name for both channels,
// one without a name for both, a blank name for email and a long name for SMS.
func newCampaign(t *testing.T, ctx context.Context, pool *pgxpool.Pool) string {
	t.Helper()
	var id string
	err := pool.QueryRow(ctx, `
		WITH c AS (
			INSERT INTO campaigns (brief, language, city, window_days, discount_basis_points, content_preferences, evaluated_at, matched_customers)
			VALUES ('test', 'tr', 'Istanbul', 30, 3000, '{}', now(), 4) RETURNING id
		), r AS (
			INSERT INTO campaign_recipients SELECT c.id, v.* FROM c, (VALUES
				(1, 'Ayşe', true, true), (2, NULL, true, true), (3, '  ', false, true), (4, repeat('ğ', 200), true, false)) AS v
		)
		SELECT id::text FROM c`).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func revisions(t *testing.T, ctx context.Context, pool *pgxpool.Pool, id string) (n int) {
	t.Helper()
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM content_revisions WHERE campaign_id = $1::uuid", id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

type event struct{ name, data string }

type stream struct {
	*http.Response
	lines *bufio.Scanner
}

func generate(t *testing.T, ctx context.Context, base, id string) stream {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, base+"/campaigns/"+id+"/content", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/event-stream" {
		body, _ := io.ReadAll(res.Body)
		t.Fatalf("got %d %s %s", res.StatusCode, res.Header.Get("Content-Type"), body)
	}
	return newStream(res)
}

func newStream(res *http.Response) stream { return stream{res, bufio.NewScanner(res.Body)} }

// next returns one event, or an empty one at the end of the stream.
func (s stream) next() (e event) {
	for s.lines.Scan() {
		switch name, value, _ := strings.Cut(s.lines.Text(), ": "); name {
		case "event":
			e.name = value
		case "data":
			e.data = value
		case "":
			return e
		}
	}
	return event{}
}

// rest collects provisional text per field up to the final event.
func (s stream) rest(t *testing.T, first ...event) (text map[string]string, last event) {
	t.Helper()
	text = map[string]string{}
	add := func(e event) {
		var d struct{ Field, Text string }
		if err := json.Unmarshal([]byte(e.data), &d); err != nil {
			t.Fatal(err)
		}
		text[d.Field] += d.Text
	}
	for _, e := range first {
		add(e)
	}
	for e := s.next(); e.name != ""; e = s.next() {
		if last.name != "" {
			t.Fatalf("%s after the final %s event", e.name, last.name)
		}
		if e.name == "delta" {
			add(e)
		} else {
			last = e
		}
	}
	return text, last
}

func decode[T any](t *testing.T, raw string) (v T) {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return v
}

func errorCode(t *testing.T, raw string) string {
	t.Helper()
	return decode[content.Error](t, raw).Code
}

func TestDraftsArriveBeforeTheModelFinishes(t *testing.T) {
	ctx, pool := openDatabase(t)
	id := newCampaign(t, ctx, pool)
	release := make(chan struct{})
	url := serve(t, &content.Service{DB: pool, Model: modelFunc(func(ctx context.Context, in content.Input, emit func([]byte) error) error {
		if in.Language != "tr" || in.Percent != 30_00 {
			t.Errorf("got input %+v", in)
		}
		if err := emit([]byte(goodDraft[:30])); err != nil {
			return err
		}
		select {
		case <-release:
			return emit([]byte(goodDraft[30:]))
		case <-ctx.Done():
			return ctx.Err()
		}
	})})
	s := generate(t, ctx, url, id)
	first := s.next() // the model is still blocked here
	if first.name != "delta" || revisions(t, ctx, pool, id) != 0 {
		t.Fatalf("got %+v", first)
	}
	close(release)
	text, last := s.rest(t, first)
	if last.name != "complete" {
		t.Fatalf("got %+v", last)
	}
	got := decode[content.Revision](t, last.data)
	if got.Revision != 1 || got.Content != decode[content.Content](t, goodDraft) || text["email_body"] != got.Content.EmailBody || text["greeting"] != got.Content.Greeting {
		t.Errorf("got %+v from %v", got, text)
	}
	if want := (content.Assignments{SMS: content.Tally{Personalized: 1, NeutralMissingName: 1, NeutralTooLong: 1}, Email: content.Tally{Personalized: 1, NeutralMissingName: 2}}); got.Assignments != want {
		t.Errorf("got assignments %+v, want %+v", got.Assignments, want)
	}
	if strings.Contains(last.data, "Ayşe") {
		t.Error("a customer name left the backend")
	}
}

func TestBadModelOutputIsNeverStored(t *testing.T) {
	ctx, pool := openDatabase(t)
	id := newCampaign(t, ctx, pool)
	swap := func(old, new string) modelFunc { return says(strings.Replace(goodDraft, old, new, 1)) }
	for name, tc := range map[string]struct {
		model modelFunc
		want  string
	}{
		"nothing":              {says(), "invalid_model_output"},
		"prose":                {says("Here are your drafts."), "invalid_model_output"},
		"cut off":              {says(goodDraft[:len(goodDraft)-2]), "invalid_model_output"},
		"trailing text":        {says(goodDraft, " done"), "invalid_model_output"},
		"extra field":          {swap(`{`, `{"approved":"yes",`), "invalid_model_output"},
		"missing field":        {swap(`"email_subject":"Sepetin hazır",`, ``), "invalid_model_output"},
		"duplicate field":      {swap(`{`, `{"sms_body":"%30",`), "invalid_model_output"},
		"wrong discount":       {swap("%30", "%20"), "invalid_model_output"},
		"no discount":          {swap("%30 indirim de", "bekliyoruz"), "invalid_model_output"},
		"unknown placeholder":  {swap("Bekliyoruz", "Bekliyoruz {{city}}"), "invalid_model_output"},
		"neutral SMS too long": {swap("Sepetin hazır,", strings.Repeat("ü", 160)), "invalid_model_output"},
		"endless":              {says(goodDraft[:40], strings.Repeat("a", 20<<10)), "model_unavailable"},
		"model error": {func(context.Context, content.Input, func([]byte) error) error {
			return errors.New("overloaded: secret")
		}, "model_unavailable"},
	} {
		t.Run(name, func(t *testing.T) {
			_, last := generate(t, ctx, serve(t, &content.Service{DB: pool, Model: tc.model}), id).rest(t)
			if last.name != "error" || errorCode(t, last.data) != tc.want || strings.Contains(last.data, "secret") {
				t.Errorf("got %+v, want %s", last, tc.want)
			}
		})
	}
	if n := revisions(t, ctx, pool, id); n != 0 {
		t.Errorf("%d revisions were stored", n)
	}
}

// stuck emits part of a draft and waits to be stopped.
func stuck(stopped chan<- error) modelFunc {
	return func(ctx context.Context, _ content.Input, emit func([]byte) error) error {
		_ = emit([]byte(goodDraft[:40]))
		<-ctx.Done()
		stopped <- ctx.Err()
		return ctx.Err()
	}
}

func TestStoppedGenerations(t *testing.T) {
	ctx, pool := openDatabase(t)

	t.Run("a disconnect reaches the model", func(t *testing.T) {
		id, stopped := newCampaign(t, ctx, pool), make(chan error, 1)
		request, leave := context.WithCancel(ctx)
		s := generate(t, request, serve(t, &content.Service{DB: pool, Model: stuck(stopped)}), id)
		s.next()
		leave()
		select {
		case <-stopped:
		case <-ctx.Done():
			t.Fatal("the model kept running")
		}
		if revisions(t, ctx, pool, id) != 0 {
			t.Error("a cancelled draft was stored")
		}
	})

	t.Run("a slow model times out", func(t *testing.T) {
		id := newCampaign(t, ctx, pool)
		s := generate(t, ctx, serve(t, &content.Service{DB: pool, Model: stuck(make(chan error, 1)), Timeout: 50 * time.Millisecond}), id)
		if _, last := s.rest(t); last.name != "error" || errorCode(t, last.data) != "model_unavailable" {
			t.Errorf("got %+v", last)
		}
	})

	t.Run("a second generation replaces the first", func(t *testing.T) {
		id, calls, stopped := newCampaign(t, ctx, pool), 0, make(chan error, 1)
		url := serve(t, &content.Service{DB: pool, Model: modelFunc(func(ctx context.Context, in content.Input, emit func([]byte) error) error {
			calls++ // the second call starts only after the first has ended
			if calls == 1 {
				return stuck(stopped)(ctx, in, emit)
			}
			return says(goodDraft)(ctx, in, emit)
		})})
		one := generate(t, ctx, url, id)
		one.next()
		if _, last := generate(t, ctx, url, id).rest(t); last.name != "complete" {
			t.Errorf("second: got %+v", last)
		}
		if _, last := one.rest(t); last.name != "error" || errorCode(t, last.data) != "generation_superseded" {
			t.Errorf("first: got %+v", last)
		}
		if n := revisions(t, ctx, pool, id); n != 1 {
			t.Errorf("got %d revisions, want 1", n)
		}
	})
}

func save(t *testing.T, base, id string, revision int, c content.Content) (int, string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"base_revision": revision, "content": c})
	res, err := http.Post(base+"/campaigns/"+id+"/revisions", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(raw)
}

func TestEditsAreValidatedAndNeverOverwritten(t *testing.T) {
	ctx, pool := openDatabase(t)
	id := newCampaign(t, ctx, pool)
	started, release, calls := make(chan struct{}), make(chan struct{}), 0
	url := serve(t, &content.Service{DB: pool, Model: modelFunc(func(ctx context.Context, in content.Input, emit func([]byte) error) error {
		if calls++; calls == 2 {
			close(started)
			<-release
		}
		return says(goodDraft)(ctx, in, emit)
	})})
	if _, last := generate(t, ctx, url, id).rest(t); last.name != "complete" {
		t.Fatalf("got %+v", last)
	}
	edit := decode[content.Content](t, goodDraft)
	expect := func(what string, wantStatus int, wantBody string, status int, body string) {
		t.Helper()
		if status != wantStatus || !strings.Contains(body, wantBody) {
			t.Errorf("%s: got %d %s, want %d with %s", what, status, body, wantStatus, wantBody)
		}
	}
	check := func(what string, wantStatus int, wantBody string, revision int, c content.Content) {
		t.Helper()
		status, body := save(t, url, id, revision, c)
		expect(what, wantStatus, wantBody, status, body)
	}

	wrong := edit
	wrong.SMSBody, wrong.EmailSubject = "%50 indirim", strings.Repeat("ş", 81)
	check("invalid edit", 422, `"field":"sms_body"`, 1, wrong)
	check("invalid edit", 422, `"field":"email_subject"`, 1, wrong)

	edit.SMSBody = "Sepetin seni bekliyor – %30 indirim 🎉"
	check("edit", 200, `"revision":2`, 1, edit)
	check("same edit after a lost response", 200, `"revision":2`, 1, edit)
	other := edit
	other.EmailSubject = "Başka bir konu"
	check("edit of an old revision", 409, `"revision":2`, 1, other)
	check("revision from the future", 409, `"content_changed"`, 7, other)
	check("no draft yet", 400, `"invalid_request"`, 0, other)
	status, body := save(t, url, "00000000-0000-0000-0000-000000000000", 1, other)
	expect("unknown campaign", 404, "campaign_not_found", status, body)
	status, body = save(t, url, "1 OR 1=1", 1, other)
	expect("malformed campaign", 404, "campaign_not_found", status, body)

	// An edit saved while a new draft is being written wins.
	s := generate(t, ctx, url, id)
	<-started
	check("edit during generation", 200, `"revision":3`, 2, other)
	close(release)
	if _, last := s.rest(t); last.name != "error" || errorCode(t, last.data) != "content_changed" {
		t.Errorf("late draft: got %+v", last)
	}
	if n := revisions(t, ctx, pool, id); n != 3 {
		t.Errorf("got %d revisions, want 3", n)
	}
	if calls != 2 {
		t.Errorf("%d model calls: saving must not make any", calls)
	}
}

type countingModel struct {
	llm.Mock
	segments, contents int
}

func (m *countingModel) ExtractSegment(ctx context.Context, brief string) ([]byte, error) {
	m.segments++
	return m.Mock.ExtractSegment(ctx, brief)
}

func (m *countingModel) GenerateContent(ctx context.Context, in content.Input, emit func([]byte) error) error {
	m.contents++
	return m.Mock.GenerateContent(ctx, in, emit)
}

// TestMockContentEvaluation takes each brief through both stages. Like the segment
// evaluation it checks our contract and the mock, not the quality of a real model.
func TestMockContentEvaluation(t *testing.T) {
	raw, err := os.ReadFile("testdata/content.json")
	if err != nil {
		t.Fatal(err)
	}
	type evaluation struct {
		Name, Brief, Offer, Greeting, Neutral string
		MaxSMS                                int `json:"max_sms"`
	}
	bodies := map[string]string{}
	for _, tc := range decode[[]evaluation](t, string(raw)) {
		t.Run(tc.Name, func(t *testing.T) {
			ctx, tx := withFixtures(t)
			model := &countingModel{}
			preview, err := segment.Previewer{Model: model, DB: tx, Now: func() time.Time { return fixedT }}.Preview(ctx, tc.Brief)
			if err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			contentHandler(&content.Service{Model: model, DB: tx}).ServeHTTP(w, httptest.NewRequest("POST", "/campaigns/"+preview.CampaignID+"/content", nil))
			_, last := newStream(w.Result()).rest(t)
			if last.name != "complete" {
				t.Fatalf("got %+v", last)
			}
			got := decode[content.Revision](t, last.data)
			c := got.Content
			if c.Greeting != tc.Greeting || c.NeutralGreeting != tc.Neutral || !strings.Contains(c.SMSBody, tc.Offer+" ") ||
				!strings.Contains(c.EmailBody, tc.Offer) || utf8.RuneCountInString(c.NeutralGreeting+" "+c.SMSBody) > tc.MaxSMS {
				t.Errorf("got %+v", c)
			}
			if a := got.Assignments; a.SMS != (content.Tally{Personalized: 2}) || a.Email != (content.Tally{Personalized: 2}) {
				t.Errorf("got assignments %+v", a) // A and F by SMS, A and C by email
			}
			if model.segments != 1 || model.contents != 1 {
				t.Errorf("got %d targeting and %d content calls, want one each", model.segments, model.contents)
			}
			if same := bodies[c.EmailBody]; same != "" {
				t.Errorf("same copy as %s", same)
			}
			bodies[c.EmailBody] = tc.Name
		})
	}
}

func TestOnlyEligibleAudiencesBecomeCampaigns(t *testing.T) {
	for name, change := range map[string]string{
		"no_consent": "UPDATE customers SET sms_consent = false, email_consent = false",
		"no_matches": "UPDATE customers SET cart_item_count = 0",
	} {
		t.Run(name, func(t *testing.T) {
			ctx, tx := withFixtures(t)
			if _, err := tx.Exec(ctx, change); err != nil {
				t.Fatal(err)
			}
			const count = "SELECT count(*) FROM campaigns"
			var before, after int
			if err := tx.QueryRow(ctx, count).Scan(&before); err != nil {
				t.Fatal(err)
			}
			got, err := segment.Previewer{Model: llm.Mock{}, DB: tx, Now: func() time.Time { return fixedT }}.Preview(ctx, loadEvaluation(t)[0].Brief)
			if err != nil {
				t.Fatal(err)
			}
			if err := tx.QueryRow(ctx, count).Scan(&after); err != nil {
				t.Fatal(err)
			}
			if got.Status != name || got.CampaignID != "" || before != after {
				t.Errorf("%s: got %+v and %d new campaigns", name, got, after-before)
			}
		})
	}
}

// TestContentThroughNginx uses the running stack, so it fails if the proxy buffers.
func TestContentThroughNginx(t *testing.T) {
	ctx, pool := openDatabase(t)
	analyze := func() string {
		body, _ := json.Marshal(map[string]string{"brief": loadEvaluation(t)[0].Brief})
		res, err := http.Post("http://web/api/audience/preview", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		id := decode[segment.Preview](t, string(raw)).CampaignID
		if id == "" {
			t.Fatalf("no campaign: %s", raw)
		}
		return id
	}

	id := analyze()
	s := generate(t, ctx, "http://web/api", id)
	first := s.next()
	// The draft is stored only after its last chunk, so the first one arrived early.
	if first.name != "delta" || revisions(t, ctx, pool, id) != 0 {
		t.Fatalf("the first event arrived after the draft was finished: %+v", first)
	}
	started := time.Now()
	text, last := s.rest(t, first)
	if last.name != "complete" {
		t.Fatalf("got %+v", last)
	}
	if spread := time.Since(started); spread < 200*time.Millisecond { // the test stack takes about a second
		t.Errorf("all events arrived within %s", spread)
	}
	got := decode[content.Revision](t, last.data)
	if got.Content.SMSBody != text["sms_body"] || got.Content.EmailBody != text["email_body"] {
		t.Errorf("streamed %v, stored %+v", text, got.Content)
	}
	got.Content.EmailSubject = "Sepetin hazır 🎉"
	if status, body := save(t, "http://web/api", id, 1, got.Content); status != 200 || !strings.Contains(body, `"revision":2`) {
		t.Errorf("edit: got %d %s", status, body)
	}

	// Leaving stops the generation behind the proxy too.
	id = analyze()
	request, leave := context.WithCancel(ctx)
	generate(t, request, "http://web/api", id).next()
	leave()
	time.Sleep(2 * time.Second) // longer than a whole draft
	if revisions(t, ctx, pool, id) != 0 {
		t.Error("a cancelled draft was finished and stored")
	}
}
