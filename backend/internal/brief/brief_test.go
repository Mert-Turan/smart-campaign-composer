package brief

import (
	"reflect"
	"slices"
	"testing"
	"unicode/utf8"

	"smartcampaign/internal/percent"
)

func TestRead(t *testing.T) {
	type points = []percent.BasisPoints
	for text, want := range map[string]Facts{
		"Son 30 günde İstanbul'daki kullanıcılara %30 indirim": {Cities: []string{"Istanbul"}, Days: []int{30}, Percents: points{3000}, WindowAt: []int{1}},
		"ISTANBUL, last 2 weeks, 15% off":                      {Cities: []string{"Istanbul"}, Days: []int{14}, Percents: points{1500}, WindowAt: []int{2}},
		"İzmirli müşteriler, yüzde 12,50":                      {Cities: []string{"Izmir"}, Percents: points{1250}},
		"I\u0307zmir 3 gu\u0308n":                              {Cities: []string{"Izmir"}, Days: []int{3}, WindowAt: []int{1}}, // decomposed Unicode
		"%30 ya da %50":                                        {Percents: points{3000, 5000}},
		"%30 indirim, evet 30.00%":                             {Percents: points{3000}},
		"12.555% ve -10%":                                      {Percents: points{0}},
		"%99999999999999999999":                                {Percents: points{0}},
		"%30-50":                                               {Percents: points{3000}, Others: []string{"-50"}},
		"25 yaş üstü, 1000 TL":                                 {Others: []string{"25", "1000"}},
		"İzmit ve Paris":                                       {},
		"":                                                     {},

		// Each of these must stay invalid, including after conversion to days.
		"0 gün":                     {Days: []int{-1}, WindowAt: []int{0}},
		"-1 hafta":                  {Days: []int{-1}, WindowAt: []int{0}},
		"1.5 hafta":                 {Days: []int{-1}, WindowAt: []int{0}},
		"9223372036854775807 hafta": {Days: []int{-1}, WindowAt: []int{0}},
		"2635249153387078803 weeks": {Days: []int{-1}, WindowAt: []int{0}}, // times 7 wraps to 5 in 64 bits
		"99999999999999999999 days": {Days: []int{-1}, WindowAt: []int{0}},
	} {
		if got := Read(text); !reflect.DeepEqual(got, want) {
			t.Errorf("Read(%q) = %+v, want %+v", text, got, want)
		}
	}
}

func TestSignedPercentagesAreInvalid(t *testing.T) {
	for _, text := range []string{
		"%-10", "-%10", "% - 10", "-%12,50", "%−10", "- 10% discount", // reported cases
		"- %10", "%- 10", "-10%", "-10 %", "- 10 percent", "10-%", "10 - %",
		"−%10", "–%10", "—%10", "% — 10", "‐ 10%", "%\u201110", "－10%", "-\u00a0%10", "-\u200b%10",
		"-yüzde 10", "yüzde - 10", "YÜZDE -10", "- yu\u0308zde 10", "eksi %10", "eksi yüzde 10", "minus 10%",
		"sale - 10% off", // ambiguous
	} {
		if got := Read(text).Percents; !slices.Contains(got, 0) {
			t.Errorf("Read(%q) reads %v, want an invalid percentage", text, got)
		}
	}
	for text, want := range map[string]percent.BasisPoints{
		"%10 - bugün": 1000, "10% - today": 1000, "10%-off": 1000, "a 10-percent discount": 1000,
		"e-posta ve SMS ile %12,50": 1250, "e-mail 12.5% off": 1250, "7-day win-back, 10% off": 1000,
		"İstanbul - Kadıköy, %10": 1000, "Kampanya – kısa, yüzde 10": 1000,
	} {
		if got := Read(text).Percents; len(got) != 1 || got[0] != want {
			t.Errorf("Read(%q) reads %v, want %d", text, got, want)
		}
	}
}

// FuzzRead checks that no input panics or yields an empty token. The seeds run in `go test`.
func FuzzRead(f *testing.F) {
	for _, seed := range []string{
		"\u0301", "a \u0307 b", "30 \u0301 gün", "\u0301\u0301%30", "%", "30", "-", "%-", "\u200d\ufeff", "👩‍👩‍👧 %30",
		"۳۰ gün", "３０％", "\U0010ffff", "\x00", "\xff\xfe", "İ", "ẞ", "ﷺ",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		Read(text)
		for _, token := range Tokens(text) {
			if token.Fold == "" || text[token.Start:token.End] != token.Text || utf8.ValidString(text) && !utf8.ValidString(token.Fold) {
				t.Errorf("bad token %+v in %q", token, text)
			}
		}
	})
}
