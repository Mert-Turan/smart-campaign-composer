// Package content drafts, validates and stores campaign copy. Model output and
// marketer edits go through the same checks.
package content

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"smartcampaign/internal/brief"
	"smartcampaign/internal/percent"
)

// Limits count Unicode code points after rendering.
const (
	MaxSMS       = 160
	MaxSubject   = 80
	maxEmailBody = 5000 // our own bound, not a case requirement
	Placeholder  = "{{first_name}}"
)

// Content is the JSON contract of the second model call. The greeting is the only
// place for a name, and the neutral greeting replaces it as a whole.
type Content struct {
	Greeting        string `json:"greeting"`
	NeutralGreeting string `json:"neutral_greeting"`
	SMSBody         string `json:"sms_body"`
	EmailSubject    string `json:"email_subject"`
	EmailBody       string `json:"email_body"`
}

// Input is everything the model learns about a campaign: no customers, no counts
// and not the raw brief, only values that already passed validation.
type Input struct {
	Language    string // "tr" or "en"
	Percent     percent.BasisPoints
	Preferences []string // tone and length wishes quoted from the brief
}

// Model streams the JSON of one Content. Chunks may split it at any byte. It must
// return when ctx ends or emit fails.
type Model interface {
	GenerateContent(ctx context.Context, in Input, emit func(chunk []byte) error) error
}

// Problem is one reason a draft cannot be used.
type Problem struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func renderSMS(greeting, body string) string   { return greeting + " " + body }
func renderEmail(greeting, body string) string { return greeting + "\n\n" + body }

// personalize inserts the name once and literally. The result is never expanded again.
func personalize(greeting, name string) string {
	return strings.Replace(greeting, Placeholder, name, 1)
}

// Check returns every problem in the copy itself. Names cannot cause one: a
// recipient whose name does not fit gets the neutral greeting, so that is what must fit.
func (c Content) Check(offer percent.BasisPoints) []Problem {
	var problems []Problem
	add := func(field, format string, args ...any) {
		problems = append(problems, Problem{field, fmt.Sprintf(format, args...)})
	}
	fields := []struct{ name, text string }{
		{"greeting", c.Greeting}, {"neutral_greeting", c.NeutralGreeting},
		{"sms_body", c.SMSBody}, {"email_subject", c.EmailSubject}, {"email_body", c.EmailBody},
	}
	for _, f := range fields {
		text := f.text
		body := strings.HasSuffix(f.name, "_body")
		if f.name == "greeting" {
			if strings.Count(text, Placeholder) != 1 {
				add(f.name, "Use %s exactly once.", Placeholder)
				continue
			}
			text = strings.Replace(text, Placeholder, "", 1)
		}
		switch {
		case strings.TrimSpace(text) == "" && f.name != "greeting":
			add(f.name, "Write some text here.")
		case strings.ContainsAny(text, "{}"):
			add(f.name, "Remove the braces. Only %s works, and only in the greeting with a name.", Placeholder)
		case !utf8.ValidString(text) || strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) && !(body && r == '\n') }):
			add(f.name, "Remove line breaks and hidden characters.")
		default:
			if message := checkOffer(text, offer, body); message != "" {
				add(f.name, "%s", message)
			}
		}
	}
	if n := utf8.RuneCountInString(renderSMS(c.NeutralGreeting, c.SMSBody)); n > MaxSMS {
		add("sms_body", "The SMS without a name has %d characters, greeting included. Shorten it to %d.", n, MaxSMS)
	}
	if n := utf8.RuneCountInString(c.EmailSubject); n > MaxSubject {
		add("email_subject", "The subject has %d characters. Shorten it to %d.", n, MaxSubject)
	}
	if n := utf8.RuneCountInString(renderEmail(c.NeutralGreeting, c.EmailBody)); n > maxEmailBody {
		add("email_body", "The email has %d characters, greeting included. Shorten it to %d.", n, maxEmailBody)
	}
	return problems
}

const amount = `[\d.,]+`

var (
	// brief.Read takes a dash before a percentage as a minus sign. In copy, a dash
	// between spaces or at the start of a line is punctuation: "Sepetin hazır – %30 indirim".
	spacedDash = regexp.MustCompile(`(?m)(^|\s)[-–—]\s`)
	percentage = regexp.MustCompile(` (?:(?:%|yuzde) ` + amount + `|` + amount + ` (?:%|percent)) `)
	// A limit on the offer, or a second one. A short list: the marketer's review still matters.
	limited = regexp.MustCompile(` (?:up to|at least|en az|en fazla) (?:% |yuzde )?\d| (?:%|yuzde) ` + amount + ` (?:(?:a|e|ya|ye) )?(?:varan|kadar) `)
	other   = regexp.MustCompile(` (?:₺|\$|€|£) ?\d| ` + amount + ` (?:₺|\$|€|£|tl|lira|usd|eur|euros?|dollars?|off|discount|indirim\S*) | (?:half (?:price|off)|yari fiyat\S*|yari yariya) `)
	// Gifts and deadlines the campaign does not have.
	invented = regexp.MustCompile(` (?:free (?:shipping|delivery|gift)|(?:ucretsiz|bedava) (?:kargo|teslimat|hediye)\S*|kargo (?:ucretsiz|bedava)|buy one get one|(?:bir|1) alana (?:bir|1)|` +
		`(?:today|tonight) only|only today|last (?:day|chance)|until (?:midnight|tonight|tomorrow)|(?:sadece|yalnizca) bugun|son (?:gun|saatler|sans)) `)
)

// checkOffer compares every percentage in the text with the validated offer.
func checkOffer(text string, offer percent.BasisPoints, required bool) string {
	text = spacedDash.ReplaceAllString(text, "$1, ")
	stated := brief.Read(text).Percents
	words := " "
	for _, token := range brief.Tokens(text) {
		words += token.Fold + " "
	}
	rest := percentage.ReplaceAllString(words, " ")
	if slices.ContainsFunc(stated, func(p percent.BasisPoints) bool { return p != offer }) {
		return fmt.Sprintf("This campaign offers %s%%. Remove any other percentage or minus sign.", offer)
	}
	if limited.MatchString(words) || other.MatchString(rest) || invented.MatchString(words) || strings.Contains(rest, " % ") || strings.Contains(rest, " yuzde ") || strings.Contains(rest, " percent ") {
		return fmt.Sprintf("This changes the offer. State only the approved %s%% discount, in digits.", offer)
	}
	if required && len(stated) == 0 {
		return fmt.Sprintf("Mention the approved %s%% discount.", offer)
	}
	return ""
}

// Tally says which version the reviewed recipients of one channel would get.
type Tally struct {
	Personalized       int `json:"personalized"`
	NeutralMissingName int `json:"neutral_missing_name"`
	NeutralTooLong     int `json:"neutral_too_long"`
}

type Assignments struct {
	SMS   Tally `json:"sms"`
	Email Tally `json:"email"`
}

type recipient struct {
	FirstName  *string
	SMS, Email bool
}

// Which version of a message a recipient gets, and why.
const (
	Personalized       = "personalized"
	NeutralMissingName = "neutral_missing_name"
	NeutralTooLong     = "neutral_too_long"
)

// Message is the final text for one recipient and channel.
type Message struct {
	Variant string
	Body    string
}

// SMS renders the message for one stored name, nil if there is none. The web preview
// mirrors this in render.ts. Both are tested with testdata/render.json.
func (c Content) SMS(name *string) Message { return c.message(name, renderSMS, c.SMSBody, MaxSMS) }

// Email renders the body. The subject is the same for everyone.
func (c Content) Email(name *string) Message {
	return c.message(name, renderEmail, c.EmailBody, maxEmailBody)
}

func (c Content) message(name *string, render func(greeting, body string) string, body string, limit int) Message {
	neutral := render(c.NeutralGreeting, body)
	// A name with line breaks or hidden characters is bad data. Treat it as missing.
	if name == nil || strings.TrimSpace(*name) == "" || strings.ContainsFunc(*name, unicode.IsControl) {
		return Message{NeutralMissingName, neutral}
	}
	named := render(personalize(c.Greeting, strings.TrimSpace(*name)), body)
	if utf8.RuneCountInString(named) > limit {
		return Message{NeutralTooLong, neutral}
	}
	return Message{Personalized, named}
}

// assign counts each person once per channel they consented to.
func (c Content) assign(recipients []recipient) Assignments {
	var a Assignments
	count := func(t *Tally, m Message) {
		switch m.Variant {
		case Personalized:
			t.Personalized++
		case NeutralMissingName:
			t.NeutralMissingName++
		case NeutralTooLong:
			t.NeutralTooLong++
		}
	}
	for _, r := range recipients {
		if r.SMS {
			count(&a.SMS, c.SMS(r.FirstName))
		}
		if r.Email {
			count(&a.Email, c.Email(r.FirstName))
		}
	}
	return a
}
