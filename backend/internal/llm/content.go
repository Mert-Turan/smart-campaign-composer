package llm

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"smartcampaign/internal/brief"
	"smartcampaign/internal/content"
)

// The mock writes from fixed copy per language and tone. The first matching tone
// wins, and length wishes select the shorter text. PCT stands for the discount.
var (
	formalTone = regexp.MustCompile(` (?:resmi|profesyonel|formal|professional) `)
	livelyTone = regexp.MustCompile(` (?:eglenceli|enerjik|neseli|esprili|fun|playful|energetic) `)
	warmTone   = regexp.MustCompile(` (?:samimi|sicak|friendly|warm|casual) `)
	shortText  = regexp.MustCompile(` (?:kisa|sade|net|short|brief|concise|simple|clear) `)
)

type copyText struct {
	content.Content
	shortSMS, shortEmail string
}

var copyTexts = map[string]copyText{
	"tr": {content.Content{
		Greeting: "Merhaba {{first_name}},", NeutralGreeting: "Merhaba,",
		SMSBody:      "Sepetinizdeki ürünler sizi bekliyor. Alışverişinizi şimdi tamamlayın, PCT indirimden yararlanın.",
		EmailSubject: "Sepetiniz için PCT indirim",
		EmailBody:    "Sepetinize eklediğiniz ürünler hâlâ sizi bekliyor.\n\nAlışverişinizi şimdi tamamlayın ve PCT indirimden yararlanın.\n\nKeyifli alışverişler dileriz.",
	}, "Sepetiniz sizi bekliyor. PCT indirimle tamamlayın.",
		"Sepetiniz sizi bekliyor.\n\nAlışverişinizi PCT indirimle tamamlayın."},
	"tr formal": {content.Content{
		Greeting: "Sayın {{first_name}},", NeutralGreeting: "Değerli müşterimiz,",
		SMSBody:      "Sepetinizdeki ürünler için PCT indirim tanımlanmıştır. Alışverişinizi tamamlayarak yararlanabilirsiniz.",
		EmailSubject: "Sepetinizdeki ürünler için PCT indirim",
		EmailBody:    "Sepetinizde tamamlanmamış bir alışverişiniz bulunmaktadır.\n\nBu alışverişinizde geçerli olmak üzere PCT indirim tanımlanmıştır.\n\nBizi tercih ettiğiniz için teşekkür ederiz.",
	}, "Sepetiniz için PCT indirim tanımlanmıştır.",
		"Sepetinizdeki ürünler için PCT indirim tanımlanmıştır.\n\nAlışverişinizi tamamlayarak yararlanabilirsiniz."},
	"tr lively": {content.Content{
		Greeting: "Selam {{first_name}}!", NeutralGreeting: "Selam!",
		SMSBody:      "Sepetin seni özledi! PCT indirimi kap, alışverişini şimdi tamamla 🎉",
		EmailSubject: "Sepetin seni özledi! PCT indirim burada 🎉",
		EmailBody:    "Sepetindeki ürünler yolunu gözlüyor!\n\nHaberler güzel: PCT indirim seni bekliyor. Hadi, alışverişini tamamla ve keyfini çıkar 🎉\n\nGörüşmek üzere!",
	}, "Sepetin hazır, PCT indirim de! 🎉",
		"Sepetin seni özledi!\n\nPCT indirimi kap, alışverişini tamamla 🎉"},
	"tr warm": {content.Content{
		Greeting: "Selam {{first_name}},", NeutralGreeting: "Selam,",
		SMSBody:      "Sepetindeki ürünler seni bekliyor. Alışverişini PCT indirimle tamamlamak ister misin?",
		EmailSubject: "Sepetin seni bekliyor, hem de PCT indirimle",
		EmailBody:    "Sepetine eklediğin ürünleri senin için hatırlatmak istedik.\n\nAlışverişini şimdi tamamlarsan PCT indirimden yararlanabilirsin.\n\nSevgiler,",
	}, "Sepetin seni bekliyor. PCT indirimle tamamla!",
		"Sepetin seni bekliyor.\n\nAlışverişini PCT indirimle tamamlamak ister misin?"},
	"en": {content.Content{
		Greeting: "Hello {{first_name}},", NeutralGreeting: "Hello,",
		SMSBody:      "The items in your cart are still waiting. Complete your purchase now and get PCT off.",
		EmailSubject: "Get PCT off the items in your cart",
		EmailBody:    "The items you added to your cart are still waiting for you.\n\nComplete your purchase now and get PCT off.\n\nHappy shopping!",
	}, "Your cart is waiting. Complete it now for PCT off.",
		"Your cart is waiting.\n\nComplete your purchase now and get PCT off."},
	"en formal": {content.Content{
		Greeting: "Dear {{first_name}},", NeutralGreeting: "Dear customer,",
		SMSBody:      "A PCT discount is available for the items in your cart. Please complete your purchase to use it.",
		EmailSubject: "A PCT discount for the items in your cart",
		EmailBody:    "You have items in your cart from an unfinished purchase.\n\nA PCT discount is available when you complete it.\n\nThank you for shopping with us.",
	}, "A PCT discount is available for your cart.",
		"A PCT discount is available for the items in your cart.\n\nPlease complete your purchase to use it."},
	"en lively": {content.Content{
		Greeting: "Hey {{first_name}}!", NeutralGreeting: "Hey there!",
		SMSBody:      "Your cart misses you! Grab PCT off and finish your order now 🎉",
		EmailSubject: "Your cart misses you! Here is PCT off 🎉",
		EmailBody:    "Your cart has been asking about you!\n\nGood news: PCT off is waiting. Finish your order and enjoy 🎉\n\nSee you soon!",
	}, "Your cart is ready, and so is PCT off 🎉",
		"Your cart misses you!\n\nGrab PCT off and finish your order 🎉"},
	"en warm": {content.Content{
		Greeting: "Hi {{first_name}},", NeutralGreeting: "Hi there,",
		SMSBody:      "You left something in your cart, so we saved you PCT off. Ready to finish your order?",
		EmailSubject: "Still thinking it over? Here is PCT off",
		EmailBody:    "You left a few things in your cart, and we wanted to remind you.\n\nFinish your order now and enjoy PCT off.\n\nWarm wishes,",
	}, "Your cart is waiting, with PCT off just for you.",
		"Your cart is still here for you.\n\nFinish your order now and enjoy PCT off."},
}

// GenerateContent streams the JSON contract in small pieces. Nine bytes cut
// through characters and escapes on purpose, as a real stream may.
func (m Mock) GenerateContent(ctx context.Context, in content.Input, emit func([]byte) error) error {
	wishes := join(brief.Tokens(strings.Join(in.Preferences, " . ")))
	key := in.Language
	switch {
	case formalTone.MatchString(wishes):
		key += " formal"
	case livelyTone.MatchString(wishes):
		key += " lively"
	case warmTone.MatchString(wishes):
		key += " warm"
	}
	text := copyTexts[key]
	if shortText.MatchString(wishes) {
		text.SMSBody, text.EmailBody = text.shortSMS, text.shortEmail
	}
	discount := in.Percent.String() + "%"
	if in.Language == "tr" {
		discount = "%" + strings.Replace(in.Percent.String(), ".", ",", 1)
	}
	for _, field := range []*string{&text.SMSBody, &text.EmailSubject, &text.EmailBody} {
		*field = strings.ReplaceAll(*field, "PCT", discount)
	}

	raw, err := json.Marshal(text.Content)
	if err != nil {
		return err
	}
	for len(raw) > 0 {
		n := min(9, len(raw))
		if err := emit(raw[:n]); err != nil {
			return err
		}
		raw = raw[n:]
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(m.Delay):
		}
	}
	return nil
}
