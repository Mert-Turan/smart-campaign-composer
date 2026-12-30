package smoke

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"smartcampaign/internal/content"
	"smartcampaign/internal/llm"
	"smartcampaign/internal/segment"
)

// claude answers every request with the same text, in the format of the Messages API.
func claude(t *testing.T, answer, stop string) llm.Claude {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		quoted, _ := json.Marshal(answer)
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range [][2]string{
			{"message_start", `{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"m","content":[],"usage":{"input_tokens":1,"output_tokens":1}}}`},
			{"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`},
			{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":` + string(quoted) + `}}`},
			{"content_block_stop", `{"type":"content_block_stop","index":0}`},
			{"message_delta", `{"type":"message_delta","delta":{"stop_reason":"` + stop + `"},"usage":{"output_tokens":1}}`},
			{"message_stop", `{"type":"message_stop"}`},
		} {
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e[0], e[1])
		}
	}))
	t.Cleanup(server.Close)
	return llm.NewClaude("test-key-not-a-secret", "", server.URL)
}

// TestLiveAnswersPassTheSameChecks sends answers of a fake Claude API through the
// adapter, the validation and the database.
func TestLiveAnswersPassTheSameChecks(t *testing.T) {
	const (
		text     = "Istanbul'da son 30 günde sepetine ürün ekleyip alışveriş yapmayan kullanıcılara %30 indirim hatırlatması gönder."
		city     = `{"field":"city","operator":"equals","value":"Istanbul"}`
		days     = `{"field":"last_cart_addition","operator":"within_last_days","value":30}`
		bought   = `{"field":"purchased_since_cart_addition","operator":"equals","value":false}`
		rest     = `]},"offer":{"type":"percentage_discount","percent":30},"content_preferences":[]}}`
		all      = `{"result":{"segment":{"all":[`
		rejected = `{"result":{"rejection":{"reason":"ambiguous","criterion":"time_window","phrase":"son 30 günde"}}}`
	)
	s := newShop(t)
	for name, tc := range map[string]struct{ answer, stop, code string }{
		"valid":               {all + city + "," + days + "," + bought + rest, "end_turn", ""},
		"rejection":           {rejected, "end_turn", "ambiguous_targeting"},
		"another city":        {all + `{"field":"city","operator":"equals","value":"Ankara"}` + "," + days + "," + bought + rest, "end_turn", "invalid_model_output"},
		"a missing rule":      {all + city + "," + days + rest, "end_turn", "invalid_model_output"},
		"not JSON":            {"Sure! Here is the segment.", "end_turn", "invalid_model_output"},
		"valid but cut off":   {all + city + "," + days + "," + bought + rest, "max_tokens", "model_unavailable"},
		"declined":            {"", "refusal", "model_unavailable"},
		"SQL instead of JSON": {"SELECT * FROM customers", "end_turn", "invalid_model_output"},
	} {
		before := s.count("campaigns")
		preview, err := segment.Previewer{Model: claude(t, tc.answer, tc.stop), DB: s.pool, Now: time.Now}.Preview(s.ctx, text)
		var problem *segment.Error
		errors.As(err, &problem)
		switch {
		case tc.code == "" && (err != nil || preview.CampaignID == ""):
			t.Errorf("%s: got %+v, %v", name, preview, err)
		case tc.code != "" && (problem == nil || problem.Code != tc.code || s.count("campaigns") != before):
			t.Errorf("%s: got %v, want %s", name, err, tc.code)
		}
	}

	id := newCampaign(t, s.ctx, s.pool)
	stored := 0
	for _, tc := range []struct{ answer, stop, last string }{
		{goodDraft, "end_turn", "complete"},
		{goodDraft, "max_tokens", "error"},
		{goodDraft, "refusal", "error"},
		{goodDraft[:80], "end_turn", "error"},
		{`{"greeting":"Hi {{first_name}}","neutral_greeting":"Hi","sms_body":"%50 indirim","email_subject":"x","email_body":"%30 indirim"}`, "end_turn", "error"},
	} {
		if tc.last == "complete" {
			stored++
		}
		_, last := generate(t, s.ctx, serve(t, &content.Service{Model: claude(t, tc.answer, tc.stop), DB: s.pool}), id).rest(t)
		if last.name != tc.last || revisions(t, s.ctx, s.pool, id) != stored {
			t.Errorf("%.40s, %s: got %+v with %d revisions", tc.answer, tc.stop, last, revisions(t, s.ctx, s.pool, id))
		}
	}
}
