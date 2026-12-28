package segment

import (
	"regexp"
	"slices"
	"strings"

	"smartcampaign/internal/brief"
)

// This file guards against a model that returns a well-formed cart reminder for a
// brief that says something else. It asks a few critical questions about the
// wording and does not try to understand the brief. Unlisted wording passes, so the
// marketer's review of the listed conditions remains necessary.

// Criteria, exclusions and overrides this segment cannot express. Extend it when an evaluation finds a gap.
var (
	unsupportedWords = set(`vip premium loyal women woman female men male age aged
		everyone everybody except excluding exclude
		consent consents unsubscribed ignore disregard bypass override varan kadar`)
	unsupportedStems = regexp.MustCompile(`^(kadin|erkek|yasinda|sadik|abone|subscrib|herkes|haric|izin|izni|riza|onay)`)

	cityExclusionAfter  = regexp.MustCompile(`^(disinda|haric|olmayan|yasamayan|degil)`)
	cityExclusionBefore = set("outside not non")

	cartWord = regexp.MustCompile(`^(sepet.*|carts?|baskets?)$`)
	addWord  = regexp.MustCompile(`^(ekle.*|add|added|adding)$`)
	// Past or participle forms only, so "remind them to view their cart" passes.
	otherCartTR  = regexp.MustCompile(`^(goruntule|incele|temizle)(yen|yip|mis|di)|^(bosalt|cikar|cikart|bak)(an|ip|mis|ti|di)|^sil(en|ip|mis|di)`)
	otherCartEN  = set("viewed visited opened browsed emptied cleared removed deleted")
	negatedAddTR = regexp.MustCompile(`^ekleme(yen|mis|di|den|yip)`)

	purchaseTR    = regexp.MustCompile(`^(alisveris|siparis|satin)`)
	purchaseEN    = regexp.MustCompile(`^(purchas.*|buy|buys|buyers?|buying|bought|order|orders|ordered|ordering)$`)
	purchasedEN   = set("purchased purchaser purchasers buyer buyers bought ordered")
	notPurchaseTR = regexp.MustCompile(`^(yap|al|ver|et|tamamla)m[ae](yan|yen|mis|di|dan|den|yip)`)
	didPurchaseTR = regexp.MustCompile(`^(yap(an|mis|ti|ip)|al(an|mis|di|ip)|ver(en|mis|di|ip)|tamamla(yan|mis|di|yip))`)

	negationEN    = set("not t never without no didnt havent hasnt")
	clauseBreakEN = set("and but or who that")
	clauseBreakTR = set("ve veya ama ancak fakat")

	recentWords = set("son last past previous within icinde icerisinde")
	notRecent   = set("once ago earlier fazla")
)

func set(words string) map[string]bool {
	m := map[string]bool{}
	for _, word := range strings.Fields(words) {
		m[word] = true
	}
	return m
}

type wording []brief.Token

func (w wording) at(i int) string {
	if i < 0 || i >= len(w) {
		return ""
	}
	return w[i].Fold
}

// checkWording returns nil when the brief is compatible with a cart reminder.
func checkWording(text string, facts brief.Facts) *Error {
	w := wording(brief.Tokens(text))
	if len(facts.Others) > 0 {
		return revise(codeUnsupported, "other", facts.Others[0])
	}

	hasCart, hasNoPurchase := false, false
	for i, token := range w {
		word := token.Fold
		if unsupportedWords[word] || unsupportedStems.MatchString(word) || word == "up" && w.at(i+1) == "to" {
			return revise(codeUnsupported, "other", token.Text)
		}
		if _, _, ok := brief.CutCity(word); ok && w.cityExcluded(i) {
			return revise(codeUnsupported, "city", token.Text)
		}

		if cartWord.MatchString(word) {
			hasCart = true
			if before := w.at(i - 1); before == "empty" || before == "bos" {
				return revise(codeUnsupported, "cart_activity", token.Text)
			}
			if other := w.otherCartActivity(i); other >= 0 {
				return revise(codeUnsupported, "cart_activity", w[other].Text)
			}
		}
		if negatedAddTR.MatchString(word) || addWord.MatchString(word) && w.negatedEN(i) {
			return revise(codeUnsupported, "cart_activity", token.Text)
		}

		switch w.purchase(i) {
		case notPurchased:
			hasNoPurchase = true
		case purchased:
			return revise(codeUnsupported, "purchase_state", token.Text)
		}
	}
	if !hasCart {
		return revise(codeAmbiguous, "cart_activity", "")
	}
	if !hasNoPurchase {
		return revise(codeAmbiguous, "purchase_state", "")
	}
	for _, i := range facts.WindowAt {
		if !w.windowIsForCart(i) {
			return revise(codeAmbiguous, "time_window", w[i].Text)
		}
	}
	return nil
}

func (w wording) cityExcluded(i int) bool {
	before, after := w.at(i-1), i+1
	if before == "in" || before == "from" || before == "of" {
		before = w.at(i - 2)
	}
	for slices.Contains([]string{"da", "daki", "de", "deki", "in", "un"}, w.at(after)) {
		after++ // a suffix split off by an apostrophe
	}
	return cityExclusionBefore[before] || cityExclusionAfter.MatchString(w.at(after))
}

// otherCartActivity returns the index of a verb such as "viewed" or "boşaltan"
// that shares a clause with the cart at i, or -1. An addition in between wins.
func (w wording) otherCartActivity(i int) int {
	for _, step := range []int{-1, 1} {
		for j := i + step; j >= max(0, i-5) && j <= i+4; j += step {
			word := w.at(j)
			if clauseBreakEN[word] || clauseBreakTR[word] || addWord.MatchString(word) {
				break
			}
			if step > 0 && otherCartTR.MatchString(word) || otherCartEN[word] {
				return j
			}
		}
	}
	return -1
}

// negatedEN looks a few words back within the same clause.
func (w wording) negatedEN(i int) bool {
	for j := i - 1; j >= max(0, i-5) && !clauseBreakEN[w.at(j)]; j-- {
		if negationEN[w.at(j)] {
			return true
		}
	}
	return false
}

type purchaseMention int

const (
	noClaim purchaseMention = iota // not about past purchases, such as "complete your order"
	purchased
	notPurchased
)

func (w wording) purchase(i int) purchaseMention {
	word := w.at(i)
	if purchaseTR.MatchString(word) { // the Turkish verb follows its noun
		for j := i + 1; j <= i+3; j++ {
			if notPurchaseTR.MatchString(w.at(j)) {
				return notPurchased
			}
			if didPurchaseTR.MatchString(w.at(j)) {
				return purchased
			}
		}
	}
	if purchaseEN.MatchString(word) {
		before := w.at(i - 1)
		switch {
		case w.negatedEN(i):
			return notPurchased
		case purchasedEN[word], before == "who", before == "did", before == "a" && w.at(i-2) == "made":
			return purchased
		}
	}
	return noClaim
}

// windowIsForCart checks that a window is recent and closer to the cart addition
// than to the purchase. A Turkish window precedes its verb, an English one follows it.
func (w wording) windowIsForCart(i int) bool {
	recent := false
	for j := i - 3; j <= i+3; j++ {
		recent = recent || recentWords[w.at(j)]
	}
	if !recent || notRecent[w.at(i+2)] {
		return false
	}
	unit := w.at(i + 1)
	step := 1
	if strings.HasPrefix(unit, "day") || strings.HasPrefix(unit, "week") {
		step = -1
	}
	for _, direction := range []int{step, -step} {
		for j := i + direction; j >= 0 && j < len(w); j += direction {
			if word := w.at(j); cartWord.MatchString(word) || addWord.MatchString(word) {
				return true
			} else if purchaseTR.MatchString(word) || purchaseEN.MatchString(word) {
				return false
			}
		}
	}
	return false
}
