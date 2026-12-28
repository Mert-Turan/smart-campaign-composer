package segment

import (
	"net/http"
	"strings"
	"testing"
)

const validEnglish = "Send 30% off to Istanbul customers who added an item to their cart in the last 30 days and did not purchase."

// The stub always returns the standard segment for both channels.
func TestChannelRestrictionsAreRefused(t *testing.T) {
	for _, extra := range []string{
		"Sadece SMS gönder.", "Yalnızca SMS gönder.", "Sadece email gönder.", "Yalnızca e-posta gönder.",
		"Email gönderme.", "SMS gönderme.", "E-posta istemiyorum.", "SMS'i kullanma.", "SMS yerine email gönder.",
		"SMS ve email gönder, ancak SMS gönderme.", "SMS ve email gönderme.", "Hem SMS hem e-posta gönderilmesin.",
		"SMS veya email gönder.", "Ne SMS ne email gönder.", "Email değil SMS gönder.", "SMS hariç email gönder.",
		"Only send SMS.", "SMS only.", "Email only.", "Just e-mail.", "Do not send emails.", "Don't send SMS.", "Do not send SMS.",
		"Send both SMS and email, but do not send email.", "Do not send SMS and email.", "SMS and email should not be sent.",
		"Send SMS instead of email.", "Send either SMS or email.", "Send SMS and not email.", "SMS and email, but SMS only.",
	} {
		for _, text := range []string{validBrief + " " + extra, extra + " " + validEnglish} {
			status, problem, queried := post(t, stubModel{raw: validModel}, briefBody(text))
			if status != http.StatusUnprocessableEntity || problem.Code != codeUnsupported || problem.Criterion != "channel" || queried {
				t.Errorf("%s\n got %d %+v, database reached: %t", text, status, problem, queried)
			}
		}
	}
}

func TestBothChannelsAreAccepted(t *testing.T) {
	for _, text := range []string{
		validBrief, validEnglish, // no channel instruction
		validBrief + " SMS ve email gönder.",
		validBrief + " Hem SMS hem de e-posta gönder.",
		validBrief + " Email ve SMS göndermeyi unutma.",
		validBrief + " SMS'i ve e-postayı kullan. Çok resmi olmasın.",
		validEnglish + " Send both SMS and email.",
		validEnglish + " Send an SMS and an e-mail. Keep it short.",
		"Send 30% off by SMS and email only to Istanbul customers who added an item to their cart in the last 30 days and did not purchase.",
		"Send Istanbul customers who added an item to their cart in the last 30 days and did not purchase via SMS and email a 30% discount.",
	} {
		if status, problem, queried := post(t, stubModel{raw: validModel}, briefBody(text)); !queried {
			t.Errorf("%s\n got %d %+v", text, status, problem)
		}
	}
}

func TestPreferencesCannotRestrictChannels(t *testing.T) {
	withPreference := func(quote string) stubModel {
		return stubModel{raw: strings.Replace(validModel, `"offer"`, `"content_preferences":["`+quote+`"],"offer"`, 1)}
	}
	status, problem, queried := post(t, withPreference("Sadece SMS gönder"), briefBody(validBrief+" Sadece SMS gönder."))
	if status != http.StatusUnprocessableEntity || problem.Criterion != "channel" || queried {
		t.Errorf("restriction in the brief: got %d %+v, database reached: %t", status, problem, queried)
	}
	status, problem, queried = post(t, withPreference("SMS"), briefBody(validBrief+" SMS ve email gönder."))
	if status != http.StatusBadGateway || problem.Code != codeModelOutput || queried {
		t.Errorf("restriction cut out by the model: got %d %+v, database reached: %t", status, problem, queried)
	}
}

func TestOtherCartActivitiesAreRefused(t *testing.T) {
	for _, text := range []string{
		"Son 30 günde sepetini görüntüleyen ancak alışveriş yapmayan İstanbul'daki müşterilere %30 indirim gönder.",
		"Son 30 günde sepetini boşaltan ve alışveriş yapmayan İstanbul'daki müşterilere %30 indirim gönder.",
		"Son 30 günde sepetinden ürün çıkaran ve alışveriş yapmayan İstanbul'daki müşterilere %30 indirim gönder.",
		"Son 30 günde sepetine bakıp alışveriş yapmayan İstanbul'daki müşterilere %30 indirim gönder.",
		"Son 30 günde sepetine ürün ekleyip sonra sepetini temizleyen ve alışveriş yapmayan İstanbul'daki müşterilere %30 indirim gönder.",
		"Send 30% off to Istanbul customers who viewed their cart in the last 30 days and did not purchase.",
		"Send 30% off to Istanbul customers who emptied their cart in the last 30 days and did not purchase.",
		"Send 30% off to Istanbul customers who removed items from their cart in the last 30 days and did not purchase.",
		"Send 30% off to Istanbul customers whose carts were cleared in the last 30 days and who did not purchase.",
	} {
		status, problem, queried := post(t, stubModel{raw: validModel}, briefBody(text))
		if status != http.StatusUnprocessableEntity || problem.Criterion != "cart_activity" || queried {
			t.Errorf("%s\n got %d %+v, database reached: %t", text, status, problem, queried)
		}
	}
	for _, text := range []string{
		validBrief + " Sepetini görüntülemeye davet et.",
		"Son 30 günde sepetine ürün atan ve ürünü inceleyen ama alışveriş yapmayan İstanbul'daki müşterilere %30 indirim gönder.",
		validEnglish + " Remind them to view their cart.",
	} {
		if status, problem, queried := post(t, stubModel{raw: validModel}, briefBody(text)); !queried {
			t.Errorf("%s\n got %d %+v", text, status, problem)
		}
	}
}
