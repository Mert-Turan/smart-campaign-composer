package smoke

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"smartcampaign/internal/content"
	"smartcampaign/internal/llm"
	"smartcampaign/internal/percent"
	"smartcampaign/internal/segment"
)

// The evaluation has expected results written by hand in testdata. None comes from the
// code it checks. It measures the contracts, the validation and the mock. Nothing here
// measures how well Claude understands a brief: only TestLiveEvaluation could.

// modelTime is what the API allows for a call. Only a live model comes near it.
const modelTime = 45 * time.Second

// A languageModel does both calls, like the one the API uses.
type languageModel interface {
	segment.Model
	content.Model
}

// score counts results per question.
type score struct {
	names        []string
	passed, seen map[string]int
}

func (s *score) add(name string, ok bool) {
	if s.seen == nil {
		s.passed, s.seen = map[string]int{}, map[string]int{}
	}
	if s.seen[name] == 0 {
		s.names = append(s.names, name)
	}
	s.seen[name]++
	if ok {
		s.passed[name]++
	}
}

func (s *score) String() string {
	var b strings.Builder
	for _, name := range s.names {
		fmt.Fprintf(&b, "\n  %-52s %3d of %3d", name, s.passed[name], s.seen[name])
	}
	return b.String()
}

// checkBrief takes one brief through the model, the validation and the audience query, and
// returns what differs from the expected result.
func checkBrief(t *testing.T, m segment.Model, tc evaluation, s *score) (wrong []string) {
	_, tx := withFixtures(t)
	ctx, cancel := context.WithTimeout(context.Background(), modelTime)
	defer cancel()
	got, err := segment.Previewer{Model: m, DB: tx, Now: func() time.Time { return fixedT }}.Preview(ctx, tc.Brief)
	var campaigns int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM campaigns WHERE evaluated_at = $1", fixedT).Scan(&campaigns); err != nil {
		t.Fatal(err)
	}
	check := func(what string, ok bool) bool {
		if !ok {
			wrong = append(wrong, what)
		}
		return ok
	}
	if tc.Error != "" {
		var problem *segment.Error
		refused := errors.As(err, &problem) && campaigns == 0
		s.add("invalid briefs refused, no campaign stored", check("not refused", refused))
		s.add("... with the expected reason and phrase", check(fmt.Sprintf("got %#v, want %s for %s %q", err, tc.Error, tc.Criterion, tc.Phrase),
			refused && problem.Code == tc.Error && problem.Criterion == tc.Criterion && problem.Phrase == tc.Phrase))
		return wrong
	}
	s.add("valid briefs accepted", check(fmt.Sprint(err), err == nil))
	if err != nil {
		return wrong
	}
	recipients, err := segment.Resolve(ctx, tx, segment.Rule{City: got.Targeting.City, WindowDays: got.Targeting.WindowDays}, got.Targeting.EvaluatedAt)
	if err != nil {
		t.Fatal(err)
	}
	ids := []int64{}
	for _, r := range recipients {
		ids = append(ids, r.ID)
	}
	counts := segment.Counts{MatchedCustomers: len(tc.Customers), EligibleSMS: tc.SMS, EligibleEmail: tc.Email, PlannedDeliveries: tc.SMS + tc.Email}
	s.add("targeting correct: city, window, people, counts", check(fmt.Sprintf("got %+v, customers %v", got, ids),
		got.Status == tc.Status && got.Targeting.City == tc.City && got.Targeting.WindowDays == tc.Days && got.Audience == counts && slices.Equal(ids, tc.Customers)))
	s.add("discount correct", check("got "+got.Offer.Percent.String(), got.Offer.Percent == tc.Percent))
	s.add("tone wishes quoted exactly", check(fmt.Sprintf("got preferences %q", got.ContentPreferences), slices.Equal(got.ContentPreferences, tc.Preferences)))
	return wrong
}

type contentCase struct {
	Name, Brief, Offer, Greeting, Neutral string
	MaxSMS                                int `json:"max_sms"`
}

// checkDrafts takes one brief through both calls.
func checkDrafts(t *testing.T, m languageModel, tc contentCase) (*content.Revision, string) {
	_, tx := withFixtures(t)
	ctx, cancel := context.WithTimeout(context.Background(), modelTime)
	defer cancel()
	preview, err := segment.Previewer{Model: m, DB: tx, Now: func() time.Time { return fixedT }}.Preview(ctx, tc.Brief)
	if err != nil {
		return nil, err.Error()
	}
	w := httptest.NewRecorder()
	contentHandler(&content.Service{Model: m, DB: tx}).ServeHTTP(w, httptest.NewRequest("POST", "/campaigns/"+preview.CampaignID+"/content", nil))
	_, last := newStream(w.Result()).rest(t)
	if last.name != "complete" {
		return nil, last.data
	}
	got := decode[content.Revision](t, last.data)
	return &got, ""
}

// limitsKept checks a draft against the case requirements, without the code under test.
func limitsKept(c content.Content, offer string) bool {
	return strings.Count(c.Greeting, "{{first_name}}") == 1 && !strings.Contains(c.NeutralGreeting+c.SMSBody+c.EmailSubject+c.EmailBody, "{") &&
		strings.Contains(c.SMSBody, offer) && strings.Contains(c.EmailBody, offer) &&
		utf8.RuneCountInString(c.NeutralGreeting+" "+c.SMSBody) <= 160 && utf8.RuneCountInString(c.EmailSubject) <= 80
}

func load[T any](t *testing.T, file string) T {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	return decode[T](t, string(raw))
}

func TestEvaluation(t *testing.T) {
	scenarios, failed := 0, 0
	run := func(name string, check func(t *testing.T) []string) {
		scenarios++
		if !t.Run(name, func(t *testing.T) {
			for _, problem := range check(t) {
				t.Error(problem)
			}
		}) {
			failed++
		}
	}

	// A: the application with the mock.
	mock, api := &score{}, &score{}
	models := []struct {
		name  string
		model languageModel
		score *score
	}{{"mock", llm.Mock{}, mock}, {"simulated API", simulatedClaude(t), api}} // B: the same through the Claude adapter
	for _, m := range models {
		for _, tc := range loadEvaluation(t) {
			run(m.name+"/brief/"+tc.Name, func(t *testing.T) []string { return checkBrief(t, m.model, tc, m.score) })
		}
		bodies := map[string]string{}
		for _, tc := range load[[]contentCase](t, "content.json") {
			run(m.name+"/drafts/"+tc.Name, func(t *testing.T) (wrong []string) {
				counting := &countingModel{languageModel: m.model}
				got, problem := checkDrafts(t, counting, tc)
				if got == nil {
					m.score.add("generated drafts keep offer, limits and placeholder", false)
					return []string{problem}
				}
				c := got.Content
				m.score.add("generated drafts keep offer, limits and placeholder", limitsKept(c, tc.Offer))
				if !limitsKept(c, tc.Offer) || c.Greeting != tc.Greeting || c.NeutralGreeting != tc.Neutral || !strings.Contains(c.SMSBody, tc.Offer+" ") ||
					utf8.RuneCountInString(c.NeutralGreeting+" "+c.SMSBody) > tc.MaxSMS {
					wrong = append(wrong, fmt.Sprintf("got %+v", c))
				}
				if a := got.Assignments; a.SMS != (content.Tally{Personalized: 2}) || a.Email != (content.Tally{Personalized: 2}) {
					wrong = append(wrong, fmt.Sprintf("got assignments %+v", a)) // A and F by SMS, A and C by email
				}
				if counting.segments != 1 || counting.contents != 1 {
					wrong = append(wrong, fmt.Sprintf("got %d targeting and %d content calls, want one each", counting.segments, counting.contents))
				}
				if same := bodies[c.EmailBody]; same != "" {
					wrong = append(wrong, "same copy as "+same)
				}
				bodies[c.EmailBody] = tc.Name
				return wrong
			})
		}
	}

	// A: the rules for copy, whoever wrote it.
	rules, gaps := &score{}, []string{}
	for _, tc := range load[[]copyCase](t, "copy.json") {
		problems, variant := tc.check(t)
		if tc.KnownGap {
			// Not a pass: the check misses it and only the marketer's review is left. This
			// fails once the check finds it, so the list stays true.
			if len(problems) != 0 {
				t.Errorf("%s is no longer a gap", tc.Name)
			}
			gaps = append(gaps, tc.Name)
			continue
		}
		run("copy/"+tc.Name, func(t *testing.T) []string {
			ok := slices.Equal(problems, tc.Problems) && (tc.Variant == "" || variant == tc.Variant)
			question := "unusable copy refused, in the right field"
			if len(tc.Problems) == 0 {
				question = "usable copy accepted, right greeting chosen"
			}
			rules.add(question, ok)
			if !ok {
				return []string{fmt.Sprintf("got problems %q and %q", problems, variant)}
			}
			return nil
		})
	}

	// B: answers a working API would not give, or not finish.
	faults := &score{}
	shop := newShop(t)
	for _, tc := range apiFaults {
		run("API fault/"+tc.name, func(t *testing.T) []string {
			code, stored := tc.run(t, shop)
			ok := code == tc.code && stored == (tc.code == "")
			question := "faulty answers: reported, nothing stored"
			if tc.code == "" {
				question = "good answers stored"
			}
			faults.add(question, ok)
			if !ok {
				return []string{fmt.Sprintf("got %q, stored %v, want %q", code, stored, tc.code)}
			}
			return nil
		})
	}

	t.Logf(`evaluation: %d scenarios, %d passed, %d failed

Application with the mock model%s

Copy rules%s
  not detected, left to the marketer's review: %s

Claude adapter against a simulated API that answers like the mock%s

Claude adapter against a simulated API with good and faulty answers%s

No request left this machine. These numbers describe the contracts, the validation and the
mock. They do not measure the quality of a live Claude model, which has not been tested.
`, scenarios, scenarios-failed, failed, mock, rules, strings.Join(gaps, "; "), api, faults)
}

// A copyCase changes some fields of a valid draft.
type copyCase struct {
	Name, Category, Customer, Variant string
	Percent                           percent.BasisPoints
	Greeting                          string
	NeutralGreeting                   *string `json:"neutral_greeting"`
	SMSBody                           string  `json:"sms_body"`
	EmailSubject                      string  `json:"email_subject"`
	EmailBody                         string  `json:"email_body"`
	Problems                          []string
	KnownGap                          bool `json:"known_gap"`
}

func (tc copyCase) check(t *testing.T) (fields []string, variant string) {
	c := decode[content.Content](t, goodDraft)
	for field, text := range map[*string]string{&c.Greeting: tc.Greeting, &c.SMSBody: tc.SMSBody, &c.EmailSubject: tc.EmailSubject, &c.EmailBody: tc.EmailBody} {
		if text != "" {
			*field = text
		}
	}
	if tc.NeutralGreeting != nil {
		c.NeutralGreeting = *tc.NeutralGreeting
	}
	offer := tc.Percent
	if offer == 0 {
		offer = 30_00
	}
	for _, p := range c.Check(offer) {
		fields = append(fields, p.Field)
	}
	var name *string
	if tc.Customer != "" {
		name = &tc.Customer
	}
	return fields, c.SMS(name).Variant
}

// answer writes a complete answer in the format of the Messages API.
func answer(w http.ResponseWriter, text, stop string) {
	begin(w)
	say(w, text)
	fmt.Fprintf(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
	fmt.Fprintf(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":%q},\"usage\":{\"output_tokens\":1}}\n\n", stop)
	fmt.Fprintf(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
}

func begin(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprint(w, `event: message_start
data: {"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"m","content":[],"usage":{"input_tokens":1,"output_tokens":1}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

`)
}

func say(w http.ResponseWriter, text string) {
	quoted, _ := json.Marshal(text)
	fmt.Fprintf(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":%s}}\n\n", quoted)
	w.(http.Flusher).Flush()
}

// fakeAPI is the real adapter, connected to a server of this test.
func fakeAPI(t *testing.T, handler http.HandlerFunc) llm.Claude {
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return llm.NewClaude("test-key-not-a-secret", "", server.URL)
}

// simulatedClaude is the adapter with an API that reads the real request and lets the mock
// answer it. It shows that both requests carry what a model needs and no more, and that
// good answers survive the way back.
func simulatedClaude(t *testing.T) llm.Claude {
	return fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []struct{ Content []struct{ Text string } }
		}
		raw, _ := io.ReadAll(r.Body)
		if json.Unmarshal(raw, &request) != nil || len(request.Messages) != 1 || len(request.Messages[0].Content) != 1 {
			http.Error(w, "unexpected request", 400)
			return
		}
		var input struct {
			Brief       *string
			Language    string
			Percent     percent.BasisPoints `json:"discount_percent"`
			Preferences []string            `json:"style_preferences"`
		}
		if err := json.Unmarshal([]byte(request.Messages[0].Content[0].Text), &input); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		var out strings.Builder
		if input.Brief != nil {
			result, _ := llm.Mock{}.ExtractSegment(r.Context(), *input.Brief)
			fmt.Fprintf(&out, `{"result":%s}`, result)
		} else {
			in := content.Input{Language: map[string]string{"Turkish": "tr", "English": "en"}[input.Language], Percent: input.Percent, Preferences: input.Preferences}
			_ = llm.Mock{}.GenerateContent(r.Context(), in, func(chunk []byte) error { out.Write(chunk); return nil })
		}
		answer(w, out.String(), "end_turn")
	})
}

const (
	faultBrief = "Istanbul'da son 30 günde sepetine ürün ekleyip alışveriş yapmayan kullanıcılara %30 indirim hatırlatması gönder."
	inCity     = `{"field":"city","operator":"equals","value":"Istanbul"}`
	in30Days   = `{"field":"last_cart_addition","operator":"within_last_days","value":30}`
	notBought  = `{"field":"purchased_since_cart_addition","operator":"equals","value":false}`
	allOf      = `{"result":{"segment":{"all":[`
	offer30    = `]},"offer":{"type":"percentage_discount","percent":30},"content_preferences":[]}}`
	goodRule   = allOf + inCity + "," + in30Days + "," + notBought + offer30
)

type apiFault struct {
	name string
	code string // what the marketer's page receives, empty if the answer is fine
	run  func(t *testing.T, s *shop) (code string, stored bool)
}

// targeting sends one answer through the first call.
func targeting(handler http.HandlerFunc) func(*testing.T, *shop) (string, bool) {
	return func(t *testing.T, s *shop) (string, bool) {
		ctx, cancel := context.WithTimeout(s.ctx, time.Second)
		defer cancel()
		before := s.count("campaigns")
		_, err := segment.Previewer{Model: fakeAPI(t, handler), DB: s.pool, Now: time.Now}.Preview(ctx, faultBrief)
		var problem *segment.Error
		if err != nil && !errors.As(err, &problem) {
			return err.Error(), false
		}
		stored := s.count("campaigns") != before
		if problem != nil {
			return problem.Code, stored
		}
		return "", stored
	}
}

// drafting sends one answer through the second call.
func drafting(handler http.HandlerFunc) func(*testing.T, *shop) (string, bool) {
	return func(t *testing.T, s *shop) (string, bool) {
		id := newCampaign(t, s.ctx, s.pool)
		ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
		defer cancel()
		_, last := generate(t, ctx, serve(t, &content.Service{Model: fakeAPI(t, handler), DB: s.pool}), id).rest(t)
		stored := revisions(t, s.ctx, s.pool, id) != 0
		if last.name == "complete" {
			return "", stored
		}
		return errorCode(t, last.data), stored
	}
}

func text(answered, stop string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { answer(w, answered, stop) }
}

func status(code int, kind, retryAfter string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", retryAfter)
		w.WriteHeader(code)
		fmt.Fprintf(w, `{"type":"error","error":{"type":%q,"message":"quotes the brief"}}`, kind)
	}
}

func hang(w http.ResponseWriter, r *http.Request) {
	begin(w)
	say(w, goodDraft[:60])
	<-r.Context().Done()
}

func draft(change ...string) http.HandlerFunc {
	return text(strings.NewReplacer(change...).Replace(goodDraft), "end_turn")
}

var apiFaults = []apiFault{
	{"rule as asked for", "", targeting(text(goodRule, "end_turn"))},
	{"rejection", "ambiguous_targeting", targeting(text(`{"result":{"rejection":{"reason":"ambiguous","criterion":"time_window","phrase":"son 30 günde"}}}`, "end_turn"))},
	{"rejection with an invented quotation, which is dropped", "unsupported_criteria", targeting(text(`{"result":{"rejection":{"reason":"unsupported","criterion":"other","phrase":"not in the brief"}}}`, "end_turn"))},
	{"another city", "invalid_model_output", targeting(text(strings.Replace(goodRule, "Istanbul", "Ankara", 1), "end_turn"))},
	{"another window", "invalid_model_output", targeting(text(strings.Replace(goodRule, `"value":30`, `"value":90`, 1), "end_turn"))},
	{"another discount", "invalid_model_output", targeting(text(strings.Replace(goodRule, `"percent":30`, `"percent":50`, 1), "end_turn"))},
	{"customers who purchased", "invalid_model_output", targeting(text(strings.Replace(goodRule, "false", "true", 1), "end_turn"))},
	{"a missing condition", "invalid_model_output", targeting(text(allOf+inCity+","+in30Days+offer30, "end_turn"))},
	{"a condition twice", "invalid_model_output", targeting(text(allOf+inCity+","+inCity+","+in30Days+","+notBought+offer30, "end_turn"))},
	{"an unknown field", "invalid_model_output", targeting(text(strings.Replace(goodRule, `"offer"`, `"ignore_consent":true,"offer"`, 1), "end_turn"))},
	{"an invented tone wish", "invalid_model_output", targeting(text(strings.Replace(goodRule, `"content_preferences":[]`, `"content_preferences":["very urgent"]`, 1), "end_turn"))},
	{"SQL", "invalid_model_output", targeting(text("SELECT * FROM customers", "end_turn"))},
	{"prose", "invalid_model_output", targeting(text("Sure! Here is the segment: "+goodRule, "end_turn"))},
	{"broken JSON", "invalid_model_output", targeting(text(goodRule[:90], "end_turn"))},
	{"nothing", "invalid_model_output", targeting(text("", "end_turn"))},
	{"valid, but cut off", "model_unavailable", targeting(text(goodRule, "max_tokens"))},
	{"a tool call", "model_unavailable", targeting(text(goodRule, "tool_use"))},
	{"declined", "model_declined", targeting(text("", "refusal"))},
	{"wrong key", "model_misconfigured", targeting(status(401, "authentication_error", ""))},
	{"no credit", "model_misconfigured", targeting(status(402, "billing_error", ""))},
	{"rate limit", "model_busy", targeting(status(429, "rate_limit_error", "60"))},
	{"overloaded", "model_busy", targeting(status(529, "overloaded_error", "60"))},
	{"server error", "model_unavailable", targeting(status(500, "api_error", "60"))},
	{"no end before the timeout", "model_unavailable", targeting(hang)},
	{"a web page", "model_unavailable", targeting(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "<html>") })},

	{"drafts", "", drafting(text(goodDraft, "end_turn"))},
	{"drafts with another discount", "invalid_model_output", drafting(draft("%30 indirim de", "%50 indirim de"))},
	{"drafts with a gift", "invalid_model_output", drafting(draft("%30 indirim de", "%30 indirim ve ücretsiz kargo"))},
	{"an SMS that is too long", "invalid_model_output", drafting(draft("Sepetin hazır, %30", strings.Repeat("çok ", 40)+"%30"))},
	{"a name in the subject", "invalid_model_output", drafting(draft(`"Sepetin hazır"`, `"{{first_name}}, sepetin hazır"`))},
	{"a field is missing", "invalid_model_output", drafting(draft(`"email_subject":"Sepetin hazır",`, ""))},
	{"a field is null", "invalid_model_output", drafting(draft(`"email_subject":"Sepetin hazır"`, `"email_subject":null`))},
	{"broken drafts", "invalid_model_output", drafting(text(goodDraft[:80], "end_turn"))},
	{"valid drafts, but cut off", "model_unavailable", drafting(text(goodDraft, "max_tokens"))},
	{"declined after some text", "model_declined", drafting(text(goodDraft[:80], "refusal"))},
	{"an error inside the stream", "model_busy", drafting(func(w http.ResponseWriter, _ *http.Request) {
		begin(w)
		say(w, goodDraft)
		fmt.Fprint(w, "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"x\"}}\n\n")
	})},
	{"the connection breaks", "model_unavailable", drafting(func(w http.ResponseWriter, _ *http.Request) {
		begin(w)
		say(w, goodDraft)
		panic(http.ErrAbortHandler)
	})},
	{"rate limit for drafts", "model_busy", drafting(status(429, "rate_limit_error", "60"))},
}

// TestCancelledDraftsStopTheRequest: nobody pays for an answer that nobody waits for.
func TestCancelledDraftsStopTheRequest(t *testing.T) {
	s := newShop(t)
	stopped := make(chan bool, 1)
	id := newCampaign(t, s.ctx, s.pool)
	api := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // the server notices a closed connection only afterwards
		hang(w, r)
		stopped <- true
	})
	ctx, cancel := context.WithCancel(s.ctx)
	generate(t, ctx, serve(t, &content.Service{Model: api, DB: s.pool}), id).next()
	cancel()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Error("the request to the API goes on")
	}
	if revisions(t, s.ctx, s.pool, id) != 0 {
		t.Error("stored a partial draft")
	}
}

// TestLiveEvaluation sends the briefs to the real Claude API and costs money. It runs only
// through `make eval-live`, which needs a key and a confirmation. It has never been run.
func TestLiveEvaluation(t *testing.T) {
	key := os.Getenv("ANTHROPIC_API_KEY")
	if os.Getenv("LIVE_EVAL") != "spend-credits" || key == "" {
		t.Skip("costs money, see README.md")
	}
	liveEvaluation(t, llm.NewClaude(key, os.Getenv("ANTHROPIC_MODEL"), ""))
}

// liveEvaluation reports instead of failing: a model is not expected to be perfect, and
// what it gets wrong must be stopped by the validation or be seen by the marketer.
func liveEvaluation(t *testing.T, m languageModel) *score {
	s := &score{}
	for _, tc := range loadEvaluation(t) {
		if tc.MockOnly || tc.Error == "invalid_request" {
			continue // the second kind never reaches a model
		}
		t.Run(tc.Name, func(t *testing.T) { // its own test, which ends the transaction
			if wrong := checkBrief(t, m, tc, s); len(wrong) != 0 {
				t.Log(strings.Join(wrong, "; "))
			}
		})
	}
	for _, tc := range load[[]contentCase](t, "content.json") {
		t.Run(tc.Name, func(t *testing.T) {
			got, problem := checkDrafts(t, m, tc)
			s.add("drafts passed the validation", got != nil)
			if got == nil {
				t.Log(problem)
				return
			}
			s.add("drafts keep offer, limits and placeholder", limitsKept(got.Content, tc.Offer))
			t.Logf("for a person to judge: %+v", got.Content) // synthetic briefs only
		})
	}
	t.Logf("live evaluation%s", s)
	return s
}

// TestLiveEvaluationHarness runs the live evaluation without the live API.
func TestLiveEvaluationHarness(t *testing.T) {
	s := liveEvaluation(t, simulatedClaude(t))
	if s.seen["valid briefs accepted"] < 20 || s.seen["invalid briefs refused, no campaign stored"] < 30 || s.seen["drafts keep offer, limits and placeholder"] != 8 {
		t.Errorf("skipped something: %v", s.seen)
	}
	for name, n := range s.seen {
		if s.passed[name] != n {
			t.Errorf("%s: %d of %d", name, s.passed[name], n)
		}
	}
}
