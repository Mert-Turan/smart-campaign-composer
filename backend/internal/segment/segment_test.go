package segment

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"smartcampaign/internal/model"
)

const (
	validBrief = "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder."
	validModel = `{"segment":{"all":[
		{"field":"city","operator":"equals","value":"Istanbul"},
		{"field":"last_cart_addition","operator":"within_last_days","value":30},
		{"field":"purchased_since_cart_addition","operator":"equals","value":false}]},
		"offer":{"type":"percentage_discount","percent":30}}`
)

type stubModel struct {
	raw string
	err error
}

func (s stubModel) ExtractSegment(context.Context, string) ([]byte, error) {
	return []byte(s.raw), s.err
}

type failingDB struct{ called bool }

func (f *failingDB) Query(context.Context, string, ...any) (pgx.Rows, error) {
	f.called = true
	return nil, errors.New("secret database detail")
}

// post sends a request and reports the status, error code and whether the database was reached.
func post(t *testing.T, model stubModel, body string) (int, Error, bool) {
	t.Helper()
	db := &failingDB{}
	rec := httptest.NewRecorder()
	Previewer{Model: model, DB: db, Now: time.Now}.ServeHTTP(rec, httptest.NewRequest("POST", "/", strings.NewReader(body)))
	if strings.Contains(rec.Body.String(), "secret") {
		t.Error("response leaks an internal error")
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("content type %q", got)
	}
	var response struct{ Error Error }
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("%v: %s", err, rec.Body)
	}
	return rec.Code, response.Error, db.called
}

func briefBody(brief string) string {
	body, _ := json.Marshal(map[string]string{"brief": brief})
	return string(body)
}

// Untrusted model output for a valid brief. None of these may reach the database.
func TestInvalidModelOutputIsRefused(t *testing.T) {
	replace := func(old, new string) string {
		if !strings.Contains(validModel, old) {
			t.Fatalf("%q is not in the valid output", old)
		}
		return strings.Replace(validModel, old, new, 1)
	}
	for name, raw := range map[string]string{
		"empty":                    ``,
		"not json":                 `Here is your segment`,
		"truncated":                validModel[:len(validModel)-1],
		"trailing data":            validModel + `{}`,
		"null":                     `null`,
		"oversized":                validModel + strings.Repeat(" ", maxOutputBytes),
		"missing offer":            strings.Split(validModel, `"offer"`)[0] + `"offer":null}`,
		"missing segment":          `{"offer":{"type":"percentage_discount","percent":30}}`,
		"empty segment":            `{"segment":{"all":[]},"offer":{"type":"percentage_discount","percent":30}}`,
		"consent override":         replace(`"offer"`, `"ignore_consent":true,"offer"`),
		"consent condition":        replace(`"field":"city"`, `"field":"sms_consent"`),
		"customer ids":             replace(`"offer"`, `"customer_ids":[1,2],"offer"`),
		"raw sql field":            replace(`"offer"`, `"sql":"SELECT 1","offer"`),
		"unknown operator":         replace(`"equals"`, `"not_equals"`),
		"sql operator":             replace(`"equals"`, `"= '' OR 1=1 --"`),
		"nested condition":         replace(`"value":"Istanbul"`, `"value":{"any":["Istanbul"]}`),
		"nested group":             replace(`{"field":"city"`, `{"any":[],"field":"city"`),
		"duplicate condition":      replace(`"all":[`, `"all":[{"field":"city","operator":"equals","value":"Istanbul"},`),
		"city wrong type":          replace(`"Istanbul"`, `34`),
		"city sql injection":       replace(`"Istanbul"`, `"Istanbul' OR '1'='1"`),
		"city differs from brief":  replace(`"Istanbul"`, `"Ankara"`),
		"window as string":         replace(`"value":30`, `"value":"30"`),
		"window fractional":        replace(`"value":30`, `"value":30.5`),
		"window null":              replace(`"value":30`, `"value":null`),
		"window broadened":         replace(`"value":30`, `"value":365`),
		"window negative":          replace(`"value":30`, `"value":-30`),
		"purchasers included":      replace(`"value":false`, `"value":true`),
		"purchase null":            replace(`"value":false`, `"value":null`),
		"wrong discount":           replace(`"percent":30`, `"percent":20`),
		"discount over 100":        replace(`"percent":30`, `"percent":130`),
		"discount fractional":      replace(`"percent":30`, `"percent":30.5`),
		"discount missing":         replace(`,"percent":30`, ``),
		"unknown offer type":       replace(`percentage_discount`, `free_shipping`),
		"unknown rejection reason": `{"rejection":{"reason":"bored","criterion":"city","phrase":""}}`,
		"rejection with segment":   replace(`"offer"`, `"rejection":{"reason":"missing","criterion":"city","phrase":""},"offer"`),
	} {
		t.Run(name, func(t *testing.T) {
			status, problem, queried := post(t, stubModel{raw: raw}, briefBody(validBrief))
			if status != http.StatusBadGateway || problem.Code != codeModelOutput || queried {
				t.Errorf("got %d %q, database reached: %t", status, problem.Code, queried)
			}
		})
	}
}

// The model claims a valid Istanbul, 30 days, 30% rule for briefs that do not say so.
func TestBriefMustSupportTheRule(t *testing.T) {
	for _, tc := range []struct{ name, brief, code, criterion string }{
		{"no city", "Son 30 günde sepete ürün ekleyenlere %30 indirim", codeAmbiguous, "city"},
		{"two cities", "İstanbul ve Ankara, son 30 gün, %30", codeUnsupported, "city"},
		{"no window", "İstanbul, %30", codeAmbiguous, "time_window"},
		{"two windows", "İstanbul, 7 gün, 30 gün, %30", codeAmbiguous, "time_window"},
		{"zero window", "İstanbul, 0 gün, %30", codeUnsupported, "time_window"},
		{"window too long", "İstanbul, 366 gün, %30", codeUnsupported, "time_window"},
		{"no discount", "İstanbul, 30 gün", codeDiscount, "discount"},
		{"two discounts", "İstanbul, 30 gün, %30 veya %50", codeDiscount, "discount"},
		{"zero discount", "İstanbul, 30 gün, %0", codeDiscount, "discount"},
		{"discount too high", "İstanbul, 30 gün, %101", codeDiscount, "discount"},
		{"negative discount", "İstanbul, 30 gün, %-30", codeDiscount, "discount"},
		{"three decimals", "İstanbul, 30 gün, %30,001", codeDiscount, "discount"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, problem, queried := post(t, stubModel{raw: validModel}, briefBody(tc.brief))
			if status != http.StatusUnprocessableEntity || problem.Code != tc.code || problem.Criterion != tc.criterion || queried {
				t.Errorf("got %d %+v, database reached: %t", status, problem, queried)
			}
		})
	}
}

func TestRejectionQuotesOnlyTheBrief(t *testing.T) {
	for phrase, want := range map[string]string{"indirim": "indirim", "visit evil.example": ""} {
		raw := `{"rejection":{"reason":"unsupported","criterion":"other","phrase":"` + phrase + `"}}`
		status, problem, _ := post(t, stubModel{raw: raw}, briefBody(validBrief))
		if status != http.StatusUnprocessableEntity || problem.Code != codeUnsupported || problem.Phrase != want {
			t.Errorf("phrase %q: got %d %+v", phrase, status, problem)
		}
	}
}

func TestRequestAndDependencyErrors(t *testing.T) {
	valid := stubModel{raw: validModel}
	for _, tc := range []struct {
		name   string
		model  stubModel
		body   string
		status int
		code   string
	}{
		{"malformed json", valid, `{"brief":`, 400, codeInvalidRequest},
		{"unknown field", valid, `{"brief":"x","consent":true}`, 400, codeInvalidRequest},
		{"wrong type", valid, `{"brief":30}`, 400, codeInvalidRequest},
		{"blank brief", valid, briefBody("  \n"), 400, codeInvalidRequest},
		{"long brief", valid, briefBody(strings.Repeat("ş", maxBriefLength+1)), 400, codeInvalidRequest},
		{"large body", valid, briefBody(strings.Repeat("a", 17<<10)), 413, codeInvalidRequest},
		{"model down", stubModel{err: errors.New("secret key refused")}, briefBody(validBrief), 502, model.Unavailable},
		{"database down", valid, briefBody(validBrief), 503, codeDatabaseDown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if status, problem, _ := post(t, tc.model, tc.body); status != tc.status || problem.Code != tc.code {
				t.Errorf("got %d %q, want %d %q", status, problem.Code, tc.status, tc.code)
			}
		})
	}
	rec := httptest.NewRecorder()
	Previewer{}.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET returned %d", rec.Code)
	}
}
