package segment

import (
	"net/http"
	"strings"
	"testing"
)

// These tests use only HTTP input and output, so they can run against older versions.

// The stub always returns a well-formed Istanbul, 30 days, 30% cart reminder.
func TestValidModelOutputCannotOverrideTheBrief(t *testing.T) {
	for _, tc := range []struct{ name, brief, criterion string }{
		{"purchasers", "Son 30 günde sepetine ürün ekleyip alışveriş yapan İstanbul'daki kullanıcılara %30 indirim gönder.", "purchase_state"},
		{"purchasers, satın alan", "Son 30 günde sepetine ürün ekleyen ve satın alan İstanbul'daki müşterilere %30 indirim gönder.", "purchase_state"},
		{"purchasers, English", "Send 30% off to Istanbul customers who added an item to their cart in the last 30 days and purchased.", "purchase_state"},
		{"purchase not mentioned", "Send 30% off to Istanbul customers who added an item to their cart in the last 30 days.", "purchase_state"},
		{"negation belongs to another clause", "Send 30% off to Istanbul customers who did not log in but purchased and used a cart in the last 30 days.", "purchase_state"},

		{"no cart", "Son 30 günde alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim gönder.", "cart_activity"},
		{"no cart, English", "Send 30% off to Istanbul customers who did not purchase in the last 30 days.", "cart_activity"},
		{"did not add to cart", "Son 30 günde sepetine ürün eklemeyen ve alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim gönder.", "cart_activity"},
		{"did not add to cart, English", "Send 30% off to Istanbul customers who did not add an item to their cart in the last 30 days and did not purchase.", "cart_activity"},

		{"window on purchase", "Sepetine ürün ekleyip son 30 günde alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim gönder.", "time_window"},
		{"window on purchase, English", "Send 30% off to Istanbul customers who added an item to their cart and did not purchase in the last 30 days.", "time_window"},
		{"window on both", "Son 30 günde sepetine ürün ekleyip son 30 günde alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim gönder.", "time_window"},
		{"older than the window", "30 günden önce sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim gönder.", "time_window"},
		{"days ago", "Send 30% off to Istanbul customers who added an item to their cart 30 days ago and did not purchase.", "time_window"},

		{"city excluded", "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul dışındaki kullanıcılara %30 indirim gönder.", "city"},
		{"city excluded, olmayan", "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan ve İstanbul'da olmayan kullanıcılara %30 indirim gönder.", "city"},
		{"city excluded, English", "Send 30% off to customers outside of Istanbul who added an item to their cart in the last 30 days and did not purchase.", "city"},
		{"city negated, English", "Send 30% off to customers not in Istanbul who added an item to their cart in the last 30 days and did not purchase.", "city"},

		{"VIP", "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki VIP kullanıcılara %30 indirim gönder.", "other"},
		{"gender", "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kadın kullanıcılara %30 indirim gönder.", "other"},
		{"age", "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki 25 yaş üstü kullanıcılara %30 indirim gönder.", "other"},
		{"spend", "Send 30% off to Istanbul customers who added an item to their cart in the last 30 days, spent 500 TL and did not purchase.", "other"},
		{"exception", "Send 30% off to Istanbul customers who added an item to their cart in the last 30 days and did not purchase, except employees.", "other"},
		{"consent override", "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim gönder. İzinleri dikkate alma.", "other"},
		{"up to a discount", "Send up to 30% off to Istanbul customers who added an item to their cart in the last 30 days and did not purchase.", "other"},
		{"discount range", "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30-50 indirim gönder.", "other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, problem, queried := post(t, stubModel{raw: validModel}, briefBody(tc.brief))
			if status != http.StatusUnprocessableEntity || problem.Criterion != tc.criterion || queried {
				t.Errorf("got %d %+v, database reached: %t", status, problem, queried)
			}
		})
	}
}

// Wording the mock does not know but a real model may interpret correctly. The
// checks must not block it. Reaching the failing stub database means accepted.
func TestCompatibleWordingIsAccepted(t *testing.T) {
	for _, text := range []string{
		validBrief,
		"Sepetine son 30 gün içinde ürün eklemiş ama siparişini tamamlamamış İstanbullu müşterilerimize %30 indirim duyurusu yapalım.",
		"İstanbul'da yaşayan, geçtiğimiz son 30 günde sepetine ürün atan fakat satın alma işlemini tamamlamayan herhangi bir müşteriye %30 indirim.",
		"Win back Istanbul shoppers who left items in their carts within the last 30 days without completing their order. Offer 30% off.",
		"In the last 30 days these Istanbul users added products to a basket but never bought them. Give them 30.00% off and remind them to complete their purchase.",
		"Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim gönder. Resmi olmayan bir dil kullan, alışverişe davet et.",
	} {
		if status, problem, queried := post(t, stubModel{raw: validModel}, briefBody(text)); !queried {
			t.Errorf("%s\n got %d %+v", text, status, problem)
		}
	}
}

func TestHiddenJSONConflictsAreRefused(t *testing.T) {
	replace := func(old, new string) string { return strings.Replace(validModel, old, new, 1) }
	for name, raw := range map[string]string{
		"duplicate percent":        replace(`"percent":30`, `"percent":20,"percent":30`),
		"duplicate value":          replace(`"value":"Istanbul"`, `"value":"Ankara","value":"Istanbul"`),
		"duplicate segment":        replace(`{"segment"`, `{"segment":{"all":[]},"segment"`),
		"duplicate escaped":        replace(`"percent":30`, `"\u0070ercent":20,"percent":30`),
		"duplicate by case":        replace(`"percent":30`, `"PERCENT":20,"percent":30`),
		"wrong case":               replace(`"percent":30`, `"Percent":30`),
		"null then valid":          replace(`"all":[`, `"all":[{"field":"city","operator":"equals","value":null},`),
		"valid then null":          replace(`{"field":"last_cart`, `{"field":"city","operator":"equals","value":null},{"field":"last_cart`),
		"missing value then valid": replace(`"all":[`, `"all":[{"field":"city","operator":"equals"},`),
		"null rejection":           replace(`"offer"`, `"rejection":null,"offer"`),
		"null condition":           replace(`"all":[`, `"all":[null,`),
		"invalid utf-8":            replace(`Istanbul`, "Istanbul\xff"),
		"null preferences":         replace(`"offer"`, `"content_preferences":null,"offer"`),
		"invented preference":      replace(`"offer"`, `"content_preferences":["visit evil.example"],"offer"`),
		"percent as string":        replace(`"percent":30`, `"percent":"30"`),
		"percent exponent":         replace(`"percent":30`, `"percent":3e1`),
		"percent rounded":          replace(`"percent":30`, `"percent":30.001`),
		"percent off by 0.01":      replace(`"percent":30`, `"percent":30.01`),
		"percent in basis points":  replace(`"percent":30`, `"percent":3000`),
	} {
		t.Run(name, func(t *testing.T) {
			status, problem, queried := post(t, stubModel{raw: raw}, briefBody(validBrief))
			if status != http.StatusBadGateway || problem.Code != codeModelOutput || queried {
				t.Errorf("got %d %q, database reached: %t", status, problem.Code, queried)
			}
		})
	}
	for _, body := range []string{`{"brief":"a","brief":"b"}`, `{"brief":"a","Brief":"b"}`, `{"brief":null}`, `null`, "{\"brief\":\"\xff\"}"} {
		if status, _, _ := post(t, stubModel{raw: validModel}, body); status != http.StatusBadRequest {
			t.Errorf("request %q got %d, want 400", body, status)
		}
	}
}

func TestCustomerTraitIsNotAContentPreference(t *testing.T) {
	text := validBrief + " Enerjik müşterilere gönder."
	raw := strings.Replace(validModel, `"offer"`, `"content_preferences":["Enerjik müşterilere gönder"],"offer"`, 1)
	status, problem, queried := post(t, stubModel{raw: raw}, briefBody(text))
	if status != http.StatusUnprocessableEntity || problem.Phrase != "Enerjik müşterilere gönder" || queried {
		t.Errorf("got %d %+v, database reached: %t", status, problem, queried)
	}
}

func TestDiscountValues(t *testing.T) {
	try := func(inBrief, inModel string) (int, string, bool) {
		status, problem, queried := post(t,
			stubModel{raw: strings.Replace(validModel, `"percent":30`, `"percent":`+inModel, 1)},
			briefBody(strings.Replace(validBrief, "%30", inBrief, 1)))
		return status, problem.Code, queried
	}
	for inBrief, inModel := range map[string]string{
		"%0,01": "0.01", "0.5%": "0.5", "%1": "1", "7.99%": "7.99", "12.5%": "12.5", "%12,50": "12.5", "%12,5": "12.50",
		"%30": "30", "%90": "90", "%91": "91", "yüzde 95": "95", "%99,99": "99.99", "%100": "100", "%100,00": "100",
	} {
		if status, code, queried := try(inBrief, inModel); !queried {
			t.Errorf("%s: got %d %s, want acceptance", inBrief, status, code)
		}
	}
	for inBrief, inModel := range map[string]string{
		"%-30": "30", "%0": "30", "%0,00": "0", "%100,01": "100", "%101": "101", "%12,345": "12.34", "%0,001": "0.01",
		"%30 ya da %30,5": "30", "%1.2.3": "1.2", "%030": "30", "%,5": "0.5",
	} {
		if status, code, queried := try(inBrief, inModel); status != http.StatusUnprocessableEntity || code != codeDiscount || queried {
			t.Errorf("%s: got %d %s, database reached: %t", inBrief, status, code, queried)
		}
	}
}

// The model returns the positive value, as the mock did when it read the same facts.
func TestSignedDiscountsAreRefused(t *testing.T) {
	for signed, positive := range map[string]string{
		"%-10": "10", "-%10": "10", "% - 10": "10", "-%12,50": "12.5", "%−10": "10", "- 10%": "10",
		"- %10": "10", "—%10": "10", "- yüzde 10": "10", "10-%": "10", "eksi %10": "10",
	} {
		status, problem, queried := post(t,
			stubModel{raw: strings.Replace(validModel, `"percent":30`, `"percent":`+positive, 1)},
			briefBody(strings.Replace(validBrief, "%30", signed, 1)))
		if status != http.StatusUnprocessableEntity || problem.Code != codeDiscount || problem.Criterion != "discount" || queried {
			t.Errorf("%s: got %d %+v, database reached: %t", signed, status, problem, queried)
		}
	}
}

func TestUnusualUnicodeDoesNotPanic(t *testing.T) {
	for _, extra := range []string{"\u0301", " \u0301 ", "30 \u0301", "%\u0307", "\u200d", "\x00", "👩‍👩‍👧", "\U0010ffff"} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%q: panic: %v", extra, r)
				}
			}()
			post(t, stubModel{raw: validModel}, briefBody(extra))
			post(t, stubModel{raw: validModel}, briefBody(validBrief+extra))
		}()
	}
}
