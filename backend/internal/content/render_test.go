package content

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

// fixtureText is a string or a repeated one.
type fixtureText string

func (f *fixtureText) UnmarshalJSON(raw []byte) error {
	var long struct {
		Repeat string
		Times  int
	}
	if raw[0] == '{' {
		err := json.Unmarshal(raw, &long)
		*f = fixtureText(strings.Repeat(long.Repeat, long.Times))
		return err
	}
	return json.Unmarshal(raw, (*string)(f))
}

// TestRendering shares its cases with web/tests/content.test.ts, so the preview and
// the stored message cannot drift apart. `make test` compares the two files.
func TestRendering(t *testing.T) {
	raw, err := os.ReadFile("testdata/render.json")
	if err != nil {
		t.Fatal(err)
	}
	type expected struct {
		Variant, Text string
		Length        int
	}
	var cases []struct {
		Case       string
		Name       *fixtureText
		SMSBody    fixtureText `json:"sms_body"`
		EmailBody  fixtureText `json:"email_body"`
		SMS, Email expected
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		c := Content{Greeting: "Merhaba {{first_name}},", NeutralGreeting: "Merhaba,", SMSBody: "%30 indirim", EmailBody: "%30 indirim"}
		if tc.SMSBody != "" {
			c.SMSBody = string(tc.SMSBody)
		}
		if tc.EmailBody != "" {
			c.EmailBody = string(tc.EmailBody)
		}
		check := func(channel string, got Message, want expected) {
			if n := utf8.RuneCountInString(got.Body); got.Variant != want.Variant || want.Text != "" && got.Body != want.Text || want.Length != 0 && n != want.Length {
				t.Errorf("%s, %s: got %s with %d characters %.60q, want %+v", tc.Case, channel, got.Variant, n, got.Body, want)
			}
		}
		check("SMS", c.SMS((*string)(tc.Name)), tc.SMS)
		check("email", c.Email((*string)(tc.Name)), tc.Email)
	}
}
