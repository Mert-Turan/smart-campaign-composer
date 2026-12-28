package segment

import (
	"regexp"

	"smartcampaign/internal/brief"
)

// Campaigns always use SMS and email. A brief may leave channels out or ask for
// both together. Instead of listing restrictive words such as "only", the check
// requires every channel name to belong to an "SMS and email" pair, so "Only send
// SMS" and "SMS and email, but no SMS" both fail on the unpaired name.
var (
	smsWord    = regexp.MustCompile(`^sms`)
	emailWord  = regexp.MustCompile(`^e?(mail|posta)`)
	pairJoiner = set("and ve hem ile + &")
	pairExtra  = set("both de da an a the i yi le la message messages mesaji") // may appear beside a joiner

	negatedSendTR  = regexp.MustCompile(`^(gonder(il)?|yolla|at|ilet|kullan)m[ae](yin|yiniz|yelim|sin|sinler|den|dan)?$`)
	refusedAfterTR = regexp.MustCompile(`^(degil|haric|disinda|yerine|yok|olmasin|olmadan|istemi)`)
	refusedBefore  = set("stop avoid skip instead except excluding")
)

type channelMention struct {
	first, last int // token range: "e-posta" is two tokens
	sms         bool
}

func checkChannels(text string) *Error {
	w := wording(brief.Tokens(text))
	var mentions []channelMention
	for i := 0; i < len(w); i++ {
		switch {
		case smsWord.MatchString(w.at(i)):
			mentions = append(mentions, channelMention{i, i, true})
		case w.at(i) == "e" && emailWord.MatchString(w.at(i+1)):
			mentions = append(mentions, channelMention{i, i + 1, false})
			i++
		case emailWord.MatchString(w.at(i)):
			mentions = append(mentions, channelMention{i, i, false})
		}
	}
	if len(mentions) == 0 {
		return nil
	}
	for i := 0; i < len(mentions); i += 2 {
		if i+1 == len(mentions) || !w.paired(mentions[i], mentions[i+1]) || w.pairRefused(mentions[i].first, mentions[i+1].last) {
			at := mentions[i]
			return revise(codeUnsupported, "channel", text[w[at.first].Start:w[at.last].End])
		}
	}
	for _, token := range w {
		if negatedSendTR.MatchString(token.Fold) {
			return revise(codeUnsupported, "channel", token.Text)
		}
	}
	return nil
}

func (w wording) paired(a, b channelMention) bool {
	joined := false
	for i := a.last + 1; i < b.first; i++ {
		joined = joined || pairJoiner[w.at(i)]
		if !pairJoiner[w.at(i)] && !pairExtra[w.at(i)] {
			return false
		}
	}
	return joined && a.sms != b.sms
}

// pairRefused looks for a negation around the pair without crossing into a
// purchase or another clause: "did not purchase via SMS and email" is not one.
func (w wording) pairRefused(first, last int) bool {
	for i := first - 1; i >= max(0, first-5); i-- {
		word := w.at(i)
		if clauseBreakEN[word] || purchaseEN.MatchString(word) {
			break
		}
		if negationEN[word] || refusedBefore[word] {
			return true
		}
	}
	for i := last + 1; i <= last+3 && !clauseBreakEN[w.at(i)]; i++ {
		if negationEN[w.at(i)] || i <= last+2 && refusedAfterTR.MatchString(w.at(i)) {
			return true
		}
	}
	return false
}
