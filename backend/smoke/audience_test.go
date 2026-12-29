package smoke

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"smartcampaign/internal/llm"
	"smartcampaign/internal/percent"
	"smartcampaign/internal/segment"
)

var istanbul30 = segment.Rule{City: "Istanbul", WindowDays: 30}

// TestAudienceRules changes the six fixtures one condition at a time.
func TestAudienceRules(t *testing.T) {
	person := func(id int64, sms, email bool) segment.Recipient {
		return segment.Recipient{ID: id, SMS: sms, Email: email}
	}
	type list = []segment.Recipient
	a, c, d, f := person(1, true, true), person(3, false, true), person(4, true, true), person(6, true, false)
	others := list{c, f} // the baseline without customer A

	for _, tc := range []struct {
		name   string
		rule   segment.Rule
		change string // $1 is fixedT
		want   list
	}{
		{"acceptance example", istanbul30, "", list{a, c, f}},
		{"other city", segment.Rule{City: "Ankara", WindowDays: 30}, "", list{person(5, true, true)}},
		{"no customers in city", segment.Rule{City: "Izmir", WindowDays: 30}, "", list{}},
		{"shorter window", segment.Rule{City: "Istanbul", WindowDays: 7}, "", list{a, f}},
		{"longer window", segment.Rule{City: "Istanbul", WindowDays: 31}, "", list{a, c, d, f}},

		{"cart exactly 720 hours ago", istanbul30, "last_cart_addition_at = $1::timestamptz - interval '720 hours', last_purchase_at = NULL", list{a, c, f}},
		{"cart a microsecond older", istanbul30, "last_cart_addition_at = $1::timestamptz - interval '720 hours 1 microsecond', last_purchase_at = NULL", others},
		{"cart at T", istanbul30, "last_cart_addition_at = $1::timestamptz", list{a, c, f}},
		{"cart after T", istanbul30, "last_cart_addition_at = $1::timestamptz + interval '1 microsecond'", others},
		{"never added to cart", istanbul30, "last_cart_addition_at = NULL, cart_item_count = 1, last_purchase_at = NULL", others},
		{"empty cart", istanbul30, "cart_item_count = 0", others},
		{"unknown cart state", istanbul30, "cart_item_count = NULL", others},

		{"purchase just before cart", istanbul30, "last_purchase_at = last_cart_addition_at - interval '1 microsecond'", list{a, c, f}},
		{"purchase at cart time", istanbul30, "last_purchase_at = last_cart_addition_at", others},
		{"purchase after cart", istanbul30, "last_purchase_at = last_cart_addition_at + interval '1 microsecond'", others},
		{"no purchase history", istanbul30, "last_purchase_at = NULL", list{a, c, f}},

		{"sms consent withdrawn", istanbul30, "sms_consent = false", list{person(1, false, true), c, f}},
		{"no consent still matches", istanbul30, "sms_consent = false, email_consent = false", list{person(1, false, false), c, f}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, tx := withFixtures(t)
			if tc.change != "" {
				// The extra condition gives $1 a use in every case.
				if _, err := tx.Exec(ctx, "UPDATE customers SET "+tc.change+" WHERE id = 1 AND $1::timestamptz IS NOT NULL", fixedT); err != nil {
					t.Fatal(err)
				}
			}
			got, err := segment.Resolve(ctx, tx, tc.rule, fixedT)
			if err != nil {
				t.Fatal(err)
			}
			for i := range got {
				got[i].FirstName = nil // names are not part of the rule
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestNoConsentIsNotAnEmptySegment(t *testing.T) {
	ctx, tx := withFixtures(t)
	if _, err := tx.Exec(ctx, "UPDATE customers SET sms_consent = false, email_consent = false"); err != nil {
		t.Fatal(err)
	}
	p := segment.Previewer{Model: llm.Mock{}, DB: tx, Now: func() time.Time { return fixedT }}
	got, err := p.Preview(ctx, loadEvaluation(t)[0].Brief)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "no_consent" || got.Audience != (segment.Counts{MatchedCustomers: 3}) {
		t.Errorf("got %+v", got)
	}
}

type evaluation struct {
	Name, Brief, City, Status, Error, Criterion, Phrase string
	Percent                                             percent.BasisPoints
	Days, SMS, Email                                    int
	Customers                                           []int64
	Preferences                                         []string
}

func loadEvaluation(t *testing.T) []evaluation {
	t.Helper()
	raw, err := os.ReadFile("testdata/briefs.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []evaluation
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cases); err != nil {
		t.Fatal(err)
	}
	return cases
}

// TestMockContractEvaluation runs the brief dataset through the mock and the real
// pipeline. It proves contract behavior only and says nothing about Claude's accuracy.
func TestMockContractEvaluation(t *testing.T) {
	cases := loadEvaluation(t)
	passed := 0
	for _, tc := range cases {
		if t.Run(tc.Name, func(t *testing.T) {
			ctx, tx := withFixtures(t)
			p := segment.Previewer{Model: llm.Mock{}, DB: tx, Now: func() time.Time { return fixedT }}
			got, err := p.Preview(ctx, tc.Brief)
			if tc.Error != "" {
				var problem *segment.Error
				if !errors.As(err, &problem) || problem.Code != tc.Error || problem.Criterion != tc.Criterion || problem.Phrase != tc.Phrase {
					t.Fatalf("got %+v, %#v, want %s for %s %q", got, err, tc.Error, tc.Criterion, tc.Phrase)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			counts := segment.Counts{MatchedCustomers: len(tc.Customers), EligibleSMS: tc.SMS, EligibleEmail: tc.Email, PlannedDeliveries: tc.SMS + tc.Email}
			if got.Status != tc.Status || got.Audience != counts || got.Offer.Percent != tc.Percent ||
				got.Targeting.City != tc.City || got.Targeting.WindowDays != tc.Days {
				t.Errorf("got %+v, want %+v", got, tc)
			}
			if !slices.Equal(got.ContentPreferences, tc.Preferences) {
				t.Errorf("got preferences %q, want %q", got.ContentPreferences, tc.Preferences)
			}
			recipients, err := segment.Resolve(ctx, tx, segment.Rule{City: got.Targeting.City, WindowDays: got.Targeting.WindowDays}, got.Targeting.EvaluatedAt)
			if err != nil {
				t.Fatal(err)
			}
			ids := []int64{}
			for _, r := range recipients {
				ids = append(ids, r.ID)
			}
			if !reflect.DeepEqual(ids, tc.Customers) {
				t.Errorf("got customers %v, want %v", ids, tc.Customers)
			}
		}) {
			passed++
		}
	}
	t.Logf("mock contract evaluation: %d of %d briefs as expected (not a measure of Claude accuracy)", passed, len(cases))
}

// TestPreviewEndpoint uses the running stack, its real clock and its own seed data.
func TestPreviewEndpoint(t *testing.T) {
	const url = "http://web/api/audience/preview"
	client := &http.Client{Timeout: 5 * time.Second}
	cases := loadEvaluation(t)
	post := func(t *testing.T, brief string) (int, string) {
		body, err := json.Marshal(map[string]string{"brief": brief})
		if err != nil {
			t.Fatal(err)
		}
		res, err := client.Post(url, "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		response, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(response)
	}

	before := time.Now().UTC()
	status, body := post(t, cases[0].Brief)
	after := time.Now().UTC()
	if status != http.StatusOK {
		t.Fatalf("acceptance example: got %d %s", status, body)
	}
	// Unknown fields fail, so a customer record cannot be added to the response unnoticed.
	var got segment.Preview
	dec := json.NewDecoder(strings.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&got); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	if want := (segment.Counts{MatchedCustomers: 3, EligibleSMS: 2, EligibleEmail: 2, PlannedDeliveries: 4}); got.Status != "eligible" || got.Audience != want {
		t.Errorf("got %s %+v, want eligible %+v", got.Status, got.Audience, want)
	}
	if want := (segment.Offer{Type: "percentage_discount", Percent: 30_00}); got.Offer != want {
		t.Errorf("got offer %+v, want %+v", got.Offer, want)
	}
	target := got.Targeting
	if target.City != "Istanbul" || target.WindowDays != 30 || len(target.Conditions) == 0 {
		t.Errorf("got targeting %+v", target)
	}
	if window := target.EvaluatedAt.Sub(target.WindowStart); window != 720*time.Hour {
		t.Errorf("window spans %s, want 720h", window)
	}
	// Containers share the host clock. The API truncates to microseconds.
	if target.EvaluatedAt.Before(before.Truncate(time.Microsecond)) || target.EvaluatedAt.After(after) {
		t.Errorf("evaluated at %s, outside the request from %s to %s", target.EvaluatedAt, before, after)
	}
	if !slices.Equal(got.ContentPreferences, []string{"Samimi ama kısa olsun"}) {
		t.Errorf("got preferences %q", got.ContentPreferences)
	}
	// The public contract carries percentages, not basis points.
	var offer struct {
		Offer struct{ Percent json.Number }
	}
	if err := json.Unmarshal([]byte(body), &offer); err != nil || offer.Offer.Percent != "30" {
		t.Errorf("percent is %q on the wire, want 30 (%v)", offer.Offer.Percent, err)
	}
	for _, private := range []string{"Ayşe", "Ceren", "Fatih", "first_name", `"id"`, "customer_id"} {
		if strings.Contains(body, private) {
			t.Errorf("response exposes %s: %s", private, body)
		}
	}

	for _, tc := range cases {
		want := http.StatusOK
		if tc.Error != "" {
			want = http.StatusUnprocessableEntity
		}
		if status, body := post(t, tc.Brief); status != want {
			t.Errorf("%s: got %d %s, want %d", tc.Name, status, body, want)
		}
	}
	if status, _ := post(t, ""); status != http.StatusBadRequest {
		t.Errorf("empty brief: got %d", status)
	}
}
