package content

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"smartcampaign/internal/percent"
)

func valid() Content {
	return Content{"Merhaba {{first_name}},", "Merhaba,", "Sepetin hazır. %30 indirim seni bekliyor.", "Sepetin hazır", "Ürünlerin bekliyor.\n\n%30 indirimle tamamla."}
}

func with(change func(*Content)) Content {
	c := valid()
	change(&c)
	return c
}

func fields(problems []Problem) string {
	var names []string
	for _, p := range problems {
		names = append(names, p.Field)
	}
	return strings.Join(names, " ")
}

func TestLimitsCountRenderedCodePoints(t *testing.T) {
	// "Merhaba," and the joining space take 9 of the 160.
	const offer = "%30 indirim "
	for _, letter := range []string{"a", "ğ", "İ", "🎉"} {
		sms := func(total int) string {
			return offer + strings.Repeat(letter, total-9-utf8.RuneCountInString(offer))
		}
		for total, want := range map[int]string{159: "", 160: "", 161: "sms_body"} {
			if got := fields(with(func(c *Content) { c.SMSBody = sms(total) }).Check(30_00)); got != want {
				t.Errorf("SMS of %d %s: got %q, want %q", total, letter, got, want)
			}
		}
		for total, want := range map[int]string{79: "", 80: "", 81: "email_subject"} {
			if got := fields(with(func(c *Content) { c.EmailSubject = strings.Repeat(letter, total) }).Check(30_00)); got != want {
				t.Errorf("subject of %d %s: got %q, want %q", total, letter, got, want)
			}
		}
	}
	// A long neutral greeting is invalid even when the body alone fits.
	if got := fields(with(func(c *Content) { c.NeutralGreeting = strings.Repeat("a", 150) }).Check(30_00)); got != "sms_body" {
		t.Errorf("long neutral greeting: got %q", got)
	}
}

func TestPlaceholders(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*Content)
		want   string
	}{
		"missing in greeting":     {func(c *Content) { c.Greeting = "Merhaba," }, "greeting"},
		"twice":                   {func(c *Content) { c.Greeting = "{{first_name}} {{first_name}}" }, "greeting"},
		"another one":             {func(c *Content) { c.Greeting = "{{first_name}} {{last_name}}" }, "greeting"},
		"unclosed":                {func(c *Content) { c.Greeting = "{{first_name}} {{first" }, "greeting"},
		"wrong spacing":           {func(c *Content) { c.Greeting = "{{ first_name }}" }, "greeting"},
		"name alone":              {func(c *Content) { c.Greeting = "{{first_name}}" }, ""},
		"in neutral greeting":     {func(c *Content) { c.NeutralGreeting = "{{first_name}}" }, "neutral_greeting"},
		"in SMS":                  {func(c *Content) { c.SMSBody += " {{first_name}}" }, "sms_body"},
		"in subject":              {func(c *Content) { c.EmailSubject = "{{first_name}}" }, "email_subject"},
		"in email":                {func(c *Content) { c.EmailBody += " {{city}}" }, "email_body"},
		"blank neutral":           {func(c *Content) { c.NeutralGreeting = " " }, "neutral_greeting"},
		"blank subject":           {func(c *Content) { c.EmailSubject = "" }, "email_subject"},
		"line break in subject":   {func(c *Content) { c.EmailSubject = "a\nBcc: x" }, "email_subject"},
		"line break in greeting":  {func(c *Content) { c.NeutralGreeting = "a\nb" }, "neutral_greeting"},
		"null character in email": {func(c *Content) { c.EmailBody += "\x00" }, "email_body"},
		"line breaks in SMS stay": {func(c *Content) { c.SMSBody += "\nGörüşürüz" }, ""},
	} {
		if got := fields(with(tc.change).Check(30_00)); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

func TestOfferMustBeTheApprovedOne(t *testing.T) {
	for _, tc := range []struct {
		text  string
		offer percent.BasisPoints
		ok    bool
	}{
		{"%30 indirim", 30_00, true}, {"yüzde 30 indirim", 30_00, true}, {"30% off", 30_00, true}, {"30 percent off", 30_00, true},
		{"%12,5 indirim", 12_50, true}, {"%12,50 indirim", 12_50, true}, {"12.5% off", 12_50, true}, {"7.99% off", 7_99, true},
		{"Sepetin hazır – %30 indirim", 30_00, true}, {"- %30 indirim", 30_00, true},
		{"%30 indirim, 2 gün içinde kargoda", 30_00, true},
		{"%30 indirimi kap. Bu %30 kaçmaz", 30_00, true},

		{"%20 indirim", 30_00, false}, {"%30 indirim, sonra %50", 30_00, false}, {"%12 indirim", 12_50, false}, {"%12,51 indirim", 12_50, false},
		{"-%30 indirim", 30_00, false}, {"-30% off", 30_00, false}, {"%3 0 indirim", 30_00, false},
		{"büyük indirim", 30_00, false}, {"", 30_00, false},
		{"up to 30% off", 30_00, false}, {"%30'a varan indirim", 30_00, false}, {"at least 30% off", 30_00, false},
		{"%30 indirim ve 100 TL hediye", 30_00, false}, {"30% off plus $5 back", 30_00, false}, {"%30 indirim, 50₺", 30_00, false},
		{"30% off, or half price", 30_00, false}, {"%30 indirim, yüzde elli de olur", 30_00, false}, {"fifty percent and 30% off", 30_00, false},
		{"%30 indirim ve ücretsiz kargo", 30_00, false}, {"30% off, today only", 30_00, false}, {"Son gün: %30 indirim", 30_00, false},
		{"Son günlerde sepetine eklediklerin %30 indirimli", 30_00, true}, {"Feel free to use your 30% discount today", 30_00, true},
	} {
		if message := checkOffer(tc.text, tc.offer, true); (message == "") != tc.ok {
			t.Errorf("%q for %s%%: got %q, want ok %v", tc.text, tc.offer, message, tc.ok)
		}
	}
	// A subject may leave the offer out but not change it.
	if checkOffer("Sepetin hazır", 30_00, false) != "" || checkOffer("%50!", 30_00, false) == "" {
		t.Error("subject rule")
	}
}

func TestAssignments(t *testing.T) {
	person := func(name string, sms, email bool) recipient { return recipient{&name, sms, email} }
	long := strings.Repeat("ğ", 200)
	got := valid().assign([]recipient{
		person("Ayşe", true, true), person("Fatih", true, false), person("Ceren", false, true),
		{nil, true, true}, person(" \t\u00a0", true, false), person("a\nb", false, true),
		person(long, true, true), person("{{first_name}}", true, true),
	})
	want := Assignments{SMS: Tally{3, 2, 1}, Email: Tally{4, 2, 0}} // a long name still fits an email
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}

	// The name that reaches exactly 160 is used, and one more character is not.
	c := valid()
	room := MaxSMS - utf8.RuneCountInString(renderSMS(personalize(c.Greeting, ""), c.SMSBody))
	got = c.assign([]recipient{person(strings.Repeat("ş", room), true, false), person(strings.Repeat("ş", room+1), true, false)})
	if got.SMS != (Tally{1, 0, 1}) {
		t.Errorf("boundary: got %+v", got.SMS)
	}

	var many []recipient
	for range 4999 {
		many = append(many, person("Deniz", true, false))
	}
	if got := c.assign(append(many, person(long, true, false))); got.SMS != (Tally{4999, 0, 1}) {
		t.Errorf("one overflowing name: got %+v", got.SMS)
	}
}

func TestNamesAreLiteral(t *testing.T) {
	for _, name := range []string{"{{first_name}}", "$1", "<b>Ali</b>"} {
		if got := personalize("Hi {{first_name}},", name); got != "Hi "+name+"," {
			t.Errorf("got %q", got)
		}
	}
}

func TestPartialJSONAtEverySplit(t *testing.T) {
	want := Content{"Hi {{first_name}} \"😀\",", "Merhaba,", "İ\\ğ\n\t🎉", "a/b", "\u2028é"}
	plain, _ := json.Marshal(want)
	escaped := []byte(`{ "greeting" : "Hi {{first_name}} \"\ud83d\ude00\",", "neutral_greeting":"Merhaba,","sms_body":"\u0130\\\u011f\n\t\uD83C\uDF89","email_subject":"a\/b","email_body":"\u2028\u00e9"}`)
	for _, doc := range [][]byte{plain, escaped} {
		for size := 1; size <= len(doc); size++ {
			p, got := partial{sent: map[string]string{}}, map[string]string{}
			for i := 0; i < len(doc); i += size {
				for _, d := range p.add(doc[i:min(i+size, len(doc))]) {
					if !utf8.ValidString(d.Text) || strings.ContainsRune(d.Text, utf8.RuneError) {
						t.Fatalf("size %d: broken character in %q", size, d.Text)
					}
					got[d.Field] += d.Text
				}
			}
			text := Content{got["greeting"], got["neutral_greeting"], got["sms_body"], got["email_subject"], got["email_body"]}
			if !reflect.DeepEqual(text, want) {
				t.Fatalf("size %d: got %q", size, text)
			}
		}
	}
}

func TestPartialIgnoresAnythingElse(t *testing.T) {
	for _, doc := range []string{`[1]`, `null`, `"greeting"`, `{"greeting":null,"sms_body":"x"}`, `{"greeting":{"sms_body":"x"}}`, `{"note":"x"}`, "{\"greeting\":\"\xff", `{"greeting":"\q`, `{"greeting":"\u12`} {
		p := partial{sent: map[string]string{}}
		for _, d := range p.add([]byte(doc)) {
			if d.Text != "" && utf8.ValidString(d.Text) && !strings.Contains(d.Text, "\ufffd") {
				t.Errorf("%s: got %+v", doc, d)
			}
		}
	}
}
