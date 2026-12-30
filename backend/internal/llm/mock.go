// Package llm holds the model adapters: Claude and a deterministic mock that needs no key.
package llm

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"

	"smartcampaign/internal/brief"
)

// Mock recognizes the brief patterns documented in README.md. It has a closed
// vocabulary: any word it does not know causes a rejection, so a condition it
// cannot express is never silently dropped.
type Mock struct {
	Delay time.Duration // between content chunks
}

const number = `[-−–\d.,]+`

// Patterns run on folded tokens joined by single spaces. The time window must
// belong to the cart addition. "Did not purchase in the last 30 days" is another rule.
var (
	cartPattern = regexp.MustCompile(` (?:` +
		`son ` + number + ` (?:gunde|haftada|(?:gun|hafta) (?:icinde|icerisinde)) (?:sepetine|sepete) (?:bir )?urun (?:ekleyip|ekleyen)|` +
		`added (?:an item |items )?to (?:their |the )?cart (?:in|within|over|during) the (?:last|past) ` + number + ` (?:days?|weeks?)` +
		`) `)
	purchasePattern = regexp.MustCompile(` (?:` +
		`alisveris yapmayan|satin almayan|satin alma yapmayan|siparis vermeyen|` +
		`(?:did not|didn t) (?:purchase|buy)|(?:have not|haven t) (?:purchased|bought)|without purchasing` +
		`) `)
	discountPattern = regexp.MustCompile(` (?:` +
		`(?:%|yuzde) ` + number + ` (?:luk |lik )?indirim(?:i|li)?|` +
		number + ` (?:%|percent) (?:indirim|discount|off)` +
		`) `)
)

// fillers carry no targeting meaning. Never add negations, quantifiers, channels,
// customer traits or adjectives. Tone words belong in tones below.
var fillers = wordSet(`
	kullanici kullanicilar kullanicilara musteri musteriler musterilere
	hatirlatma hatirlatmasi mesaj mesaji kampanya kampanyasi gonder hazirla lutfen
	bir icin ve ama fakat ancak olan yasayan
	a an the to for from in of with and but who send create please
	customer customers user users shopper shoppers reminder message campaign`)

// A tone word counts only when the grammar ties it to the message: "Mesaj enerjik
// olsun" and "a friendly reminder" are preferences, "enerjik müşterilere" is not.
const (
	tone = `(?:(?:cok|very) )?(?:samimi|kisa|sicak|resmi|net|sade|eglenceli|enerjik|neseli|esprili|profesyonel|` +
		`short|brief|concise|friendly|warm|formal|casual|clear|simple|fun|playful|energetic|professional)`
	tones = tone + `(?: (?:(?:ve|ama|fakat|and|but) )?` + tone + `)*`
)

// Group 1 is the quoted preference. Patterns run on one sentence at a time.
var preferencePatterns = []*regexp.Regexp{
	// A sentence, or the end of one after the send request: "Samimi ama kısa olsun."
	regexp.MustCompile(`^(?: | .* (?:gonder|hazirla) )((?:(?:mesaj|mesajin dili|mesajin tonu|dil|dili|ton|tonu) )?` + tones + `(?: bir)?(?: (?:dil|ton|mesaj))? (?:olsun|olmali|kullan)) $`),
	regexp.MustCompile(`^ ((?:(?:keep|make) (?:it|the message|the tone)|(?:it|the message|the tone) should be|use an?) ` + tones + `(?: (?:tone|style|language))?) $`),
	// Directly before the message noun: "short, friendly 30% discount reminder".
	regexp.MustCompile(` (` + tones + `) (?:bir )?(?:(?:%|yuzde) ` + number + ` (?:luk |lik )?indirim |` + number + ` (?:%|percent) (?:indirim |discount |off )|indirim |discount )?` +
		`(?:hatirlatma|hatirlatmasi|mesaj|mesaji|kampanya|kampanyasi|reminder|message|campaign) `),
}

var sentenceEnd = regexp.MustCompile(`[.!?;]+(?:\s|$)|\n`)

// takePreferences removes content preferences from the tokens and returns them as quotations.
func takePreferences(text string, tokens []brief.Token) (rest []brief.Token, quotes []string) {
	quotes = []string{}
	ends := append(sentenceEnd.FindAllStringIndex(text, -1), []int{len(text), len(text)})
	for _, end := range ends {
		n := 0
		for n < len(tokens) && tokens[n].End <= end[0] {
			n++
		}
		sentence := tokens[:n]
		tokens = tokens[n:]
		for _, pattern := range preferencePatterns {
			joined := join(sentence)
			m := pattern.FindStringSubmatchIndex(joined)
			if m == nil {
				continue
			}
			first, last := tokenRange(joined, m[2], m[3])
			quotes = append(quotes, text[sentence[first].Start:sentence[last].End])
			sentence = slices.Delete(slices.Clone(sentence), first, last+1)
		}
		rest = append(rest, sentence...)
	}
	return rest, quotes
}

// Both channels together are the default campaign, so an explicit request changes
// nothing. Group 1 is removed. A channel name anywhere else stays an unknown word.
const (
	email       = `(?:emails?|mail|eposta|e (?:mail|posta))`
	smsAndEmail = `(?:sms (?:ve|and|ile|hem) ` + email + `|` + email + ` (?:ve|and|ile|hem) sms)`
)

var channelPattern = regexp.MustCompile(
	` ((?:hem )?` + smsAndEmail + ` (?:uzerinden|yoluyla|ile)|(?:via|by|through) (?:both )?` + smsAndEmail + `) ` +
		`| ((?:hem )?` + smsAndEmail + `) (?:gonder|hatirlatmasi|mesaji|kampanyasi|reminder|messages?|campaign) ` +
		`| send ((?:both )?` + smsAndEmail + `) `)

func takeChannels(tokens []brief.Token) []brief.Token {
	joined := join(tokens)
	m := channelPattern.FindStringSubmatchIndex(joined)
	if m == nil {
		return tokens
	}
	for group := 2; group < len(m); group += 2 {
		if m[group] >= 0 {
			first, last := tokenRange(joined, m[group], m[group+1])
			return slices.Delete(slices.Clone(tokens), first, last+1)
		}
	}
	return tokens
}

// tokenRange maps a match in joined text to token indexes. Tokens contain no
// spaces, so spaces count tokens.
func tokenRange(joined string, start, end int) (first, last int) {
	first = strings.Count(joined[:start], " ") - 1
	return first, first + strings.Count(joined[start:end], " ")
}

// join returns folded tokens with a space around each one.
func join(tokens []brief.Token) string {
	joined := " "
	for _, token := range tokens {
		joined += token.Fold + " "
	}
	return joined
}

var citySuffixes = wordSet("da daki de deki li lu")

func wordSet(words string) map[string]bool {
	set := map[string]bool{}
	for _, word := range strings.Fields(words) {
		set[word] = true
	}
	return set
}

// ExtractSegment returns the same JSON contract expected from a real model.
func (Mock) ExtractSegment(_ context.Context, text string) ([]byte, error) {
	tokens, preferences := takePreferences(text, takeChannels(brief.Tokens(text)))
	rest := join(tokens)

	for _, part := range []struct {
		pattern   *regexp.Regexp
		criterion string
	}{
		{cartPattern, "cart_activity"}, {purchasePattern, "purchase_state"}, {discountPattern, "discount"},
	} {
		if !part.pattern.MatchString(rest) {
			return reject("missing", part.criterion, "")
		}
		rest = part.pattern.ReplaceAllString(rest, " ")
	}

	for _, word := range strings.Fields(rest) {
		_, suffix, isCity := brief.CutCity(word)
		if fillers[word] || citySuffixes[word] || isCity && (suffix == "" || citySuffixes[suffix]) {
			continue
		}
		for _, token := range tokens {
			if token.Fold == word {
				return reject("unsupported", "other", token.Text)
			}
		}
	}

	facts := brief.Read(text)
	switch {
	case len(facts.Cities) == 0:
		return reject("missing", "city", "")
	case len(facts.Cities) > 1:
		return reject("ambiguous", "city", "")
	case len(facts.Days) != 1:
		return reject("ambiguous", "time_window", "")
	case len(facts.Percents) != 1:
		return reject("ambiguous", "discount", "")
	}
	return json.Marshal(map[string]any{
		"segment": map[string]any{"all": []map[string]any{
			{"field": "city", "operator": "equals", "value": facts.Cities[0]},
			{"field": "last_cart_addition", "operator": "within_last_days", "value": facts.Days[0]},
			{"field": "purchased_since_cart_addition", "operator": "equals", "value": false},
		}},
		"offer":               map[string]any{"type": "percentage_discount", "percent": facts.Percents[0]},
		"content_preferences": preferences,
	})
}

func reject(reason, criterion, phrase string) ([]byte, error) {
	return json.Marshal(map[string]any{
		"rejection": map[string]string{"reason": reason, "criterion": criterion, "phrase": phrase},
	})
}
