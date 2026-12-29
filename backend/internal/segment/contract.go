// Package segment turns a brief into a validated audience rule and resolves it
// against PostgreSQL. Every model adapter goes through the same path.
package segment

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"smartcampaign/internal/brief"
	"smartcampaign/internal/percent"
	"smartcampaign/internal/strictjson"
)

const (
	maxBriefLength = 2000 // code points
	maxOutputBytes = 8 << 10
	maxWindowDays  = 365 // MVP scope, not a case requirement
	maxPreferences = 5
)

// Rule is a validated cart reminder segment.
type Rule struct {
	City       string
	WindowDays int
	Percent    percent.BasisPoints
}

// interpretation is a rule and the content wishes kept for the drafting call.
type interpretation struct {
	Rule        Rule
	Preferences []string
}

// Error is safe to return to the marketer.
type Error struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Criterion string `json:"criterion,omitempty"`
	Phrase    string `json:"phrase,omitempty"` // quoted from the submitted brief
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

const (
	codeInvalidRequest = "invalid_request"
	codeAmbiguous      = "ambiguous_targeting"
	codeUnsupported    = "unsupported_criteria"
	codeDiscount       = "invalid_discount"
	codeModelOutput    = "invalid_model_output"
	codeModelDown      = "model_unavailable"
	codeDatabaseDown   = "audience_unavailable"
)

// output is the JSON contract of the first model call. It has no place for
// consent, customer IDs or SQL, and unknown fields are refused.
type output struct {
	Segment *struct {
		All []condition `json:"all"`
	} `json:"segment"`
	Offer *struct {
		Type    string               `json:"type"`
		Percent *percent.BasisPoints `json:"percent"`
	} `json:"offer"`
	// Tone and length wishes, quoted from the brief. They never affect the audience.
	Preferences []string   `json:"content_preferences"`
	Rejection   *rejection `json:"rejection"`
}

type condition struct {
	Field    string          `json:"field"`
	Operator string          `json:"operator"`
	Value    json.RawMessage `json:"value"`
}

type rejection struct {
	Reason    string `json:"reason"`
	Criterion string `json:"criterion"`
	Phrase    string `json:"phrase"`
}

// parse checks structure, fields, operators and types. It returns an interpretation or a rejection.
func parse(raw []byte) (*interpretation, *rejection, error) {
	if len(raw) > maxOutputBytes {
		return nil, nil, errors.New("output is too large")
	}
	var out output
	if err := strictjson.Decode(raw, &out); err != nil {
		return nil, nil, err
	}
	if r := out.Rejection; r != nil {
		if out.Segment != nil || out.Offer != nil || out.Preferences != nil {
			return nil, nil, errors.New("rejection combined with other fields")
		}
		if !slices.Contains([]string{"missing", "ambiguous", "unsupported"}, r.Reason) || criterionHelp[r.Criterion] == "" {
			return nil, nil, errors.New("unknown rejection reason or criterion")
		}
		return nil, r, nil
	}
	if out.Segment == nil || out.Offer == nil {
		return nil, nil, errors.New("segment and offer are required")
	}
	if out.Offer.Type != "percentage_discount" || out.Offer.Percent == nil {
		return nil, nil, errors.New("unsupported or incomplete offer")
	}

	var city *string
	var days *int
	var purchased *bool
	seen := map[string]bool{}
	for _, c := range out.Segment.All {
		var target any
		switch c.Field + " " + c.Operator {
		case "city equals":
			target = &city
		case "last_cart_addition within_last_days":
			target = &days
		case "purchased_since_cart_addition equals":
			target = &purchased
		default:
			return nil, nil, fmt.Errorf("unsupported field or operator: %.40q %.40q", c.Field, c.Operator)
		}
		if seen[c.Field] {
			return nil, nil, fmt.Errorf("duplicate condition %s", c.Field)
		}
		seen[c.Field] = true
		if err := json.Unmarshal(c.Value, target); err != nil {
			return nil, nil, fmt.Errorf("value of %s: %w", c.Field, err)
		}
	}
	if city == nil || days == nil || purchased == nil || *purchased {
		return nil, nil, errors.New("a cart reminder needs one city, one cart window and no later purchase")
	}
	rule := Rule{City: *city, WindowDays: *days, Percent: *out.Offer.Percent}
	return &interpretation{rule, out.Preferences}, nil, nil
}

// interpret validates raw model output against the contract and the brief itself.
func interpret(text string, raw []byte) (*interpretation, error) {
	facts := brief.Read(text)

	// Conflicting or out-of-range values in the brief need a revision whatever the model says.
	switch {
	case len(facts.Cities) > 1:
		return nil, revise(codeUnsupported, "city", "")
	case len(facts.Days) > 1:
		return nil, revise(codeAmbiguous, "time_window", "")
	case len(facts.Days) == 1 && (facts.Days[0] < 1 || facts.Days[0] > maxWindowDays):
		return nil, revise(codeUnsupported, "time_window", "")
	case len(facts.Percents) > 1, len(facts.Percents) == 1 && !facts.Percents[0].Valid():
		return nil, revise(codeDiscount, "discount", "")
	}
	if problem := checkChannels(text); problem != nil {
		return nil, problem
	}

	result, rejected, err := parse(raw)
	if err != nil {
		return nil, fmt.Errorf("contract: %w", err)
	}
	if rejected != nil {
		code := codeAmbiguous
		if rejected.Reason == "unsupported" {
			code = codeUnsupported
		}
		if rejected.Criterion == "discount" {
			code = codeDiscount
		}
		// The phrase is model text, so return it only as a quotation from the brief.
		phrase := rejected.Phrase
		if utf8.RuneCountInString(phrase) > 80 || !strings.Contains(text, phrase) {
			phrase = ""
		}
		return nil, revise(code, rejected.Criterion, phrase)
	}

	// The brief must state each value. A model guess is not enough.
	switch {
	case len(facts.Cities) == 0:
		return nil, revise(codeAmbiguous, "city", "")
	case len(facts.Days) == 0:
		return nil, revise(codeAmbiguous, "time_window", "")
	case len(facts.Percents) == 0:
		return nil, revise(codeDiscount, "discount", "")
	}
	if problem := checkWording(text, facts); problem != nil {
		return nil, problem
	}
	if err := checkPreferences(text, result.Preferences); err != nil {
		return nil, err
	}
	// Equality with the bounded brief values also bounds the model's values.
	if want := (Rule{facts.Cities[0], facts.Days[0], facts.Percents[0]}); result.Rule != want {
		return nil, fmt.Errorf("model rule differs from the brief: got %+v, want %+v", result.Rule, want)
	}
	return result, nil
}

var customerWord = regexp.MustCompile(`^(musteri|kullanici|customer|user|shopper)`)

// checkPreferences accepts only quotations from the brief. One that describes
// customers is a targeting criterion in the wrong place.
func checkPreferences(text string, preferences []string) error {
	if len(preferences) > maxPreferences {
		return errors.New("too many content preferences")
	}
	for _, quote := range preferences {
		if strings.TrimSpace(quote) == "" || !strings.Contains(text, quote) {
			return errors.New("content preference is not a quotation from the brief")
		}
		if checkChannels(quote) != nil { // such as "SMS" cut out of "SMS and email"
			return errors.New("content preference restricts channels")
		}
		for _, token := range brief.Tokens(quote) {
			if customerWord.MatchString(token.Fold) {
				return revise(codeUnsupported, "other", quote)
			}
		}
	}
	return nil
}

var criterionHelp = map[string]string{
	"city":           "Name exactly one supported city: " + strings.Join(brief.Cities, ", ") + ".",
	"time_window":    fmt.Sprintf("State one time window for the cart addition, from 1 to %d days.", maxWindowDays),
	"cart_activity":  "State that customers added an item to their cart within a number of recent days.",
	"purchase_state": "State that the customers did not purchase.",
	"discount":       "State one discount in digits, above 0% and at most 100%, with up to two decimal places.",
	"channel":        `Campaigns always use both SMS and email. Single-channel campaigns are not supported. Leave channels out or ask for "SMS and email" together.`,
	"other":          "The brief contains wording that is not supported. Remove or rephrase it.",
}

func revise(code, criterion, phrase string) *Error {
	return &Error{Code: code, Message: criterionHelp[criterion], Criterion: criterion, Phrase: phrase}
}
