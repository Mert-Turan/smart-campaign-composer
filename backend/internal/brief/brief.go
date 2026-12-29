// Package brief reads the explicit facts in a marketer's text: cities, day
// windows, percentages and any other numbers. It does not interpret meaning.
package brief

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"smartcampaign/internal/percent"
)

// Cities are the supported targeting values, spelled as stored in the database.
var Cities = []string{"Istanbul", "Ankara", "Izmir", "Bursa", "Antalya"}

// Token is one word, number or symbol at text[Start:End]. Fold is its lowercase
// form without Turkish diacritics and is never empty.
type Token struct {
	Text, Fold string
	Start, End int
}

// Signs and decimals stay attached to numbers, so "-30" and "12.5" are never read
// as 30 or 5. Symbols other than common punctuation become tokens of their own.
var tokenPattern = regexp.MustCompile(`[-−–]?[.,]?\d+(?:[.,]\d+)*|[\p{L}\p{M}]+|[^\s\p{Z}.,;:!?'’"“”()\-–…]`)

func Tokens(text string) []Token {
	var tokens []Token
	for _, at := range tokenPattern.FindAllStringIndex(text, -1) {
		word := text[at[0]:at[1]]
		folded := fold(word)
		if folded == "" { // only combining marks: keep it visible as an unknown token
			folded = word
		}
		tokens = append(tokens, Token{word, folded, at[0], at[1]})
	}
	return tokens
}

var plain = strings.NewReplacer("ı", "i", "ş", "s", "ğ", "g", "ü", "u", "ö", "o", "ç", "c", "â", "a", "î", "i", "û", "u")

func fold(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) { // combining marks in decomposed text
			return -1
		}
		return unicode.ToLower(r)
	}, s)
	return plain.Replace(s)
}

// Facts lists the distinct values stated in a brief. A stated but unusable day
// count is -1 and an unusable percentage is 0, so neither looks valid or absent.
type Facts struct {
	Cities   []string
	Days     []int
	Percents []percent.BasisPoints
	WindowAt []int    // token index of every day or week number
	Others   []string // numbers that are neither, such as an age or a price
}

func Read(text string) Facts {
	var f Facts
	tokens := Tokens(text)
	at := func(i int) string {
		if i < 0 || i >= len(tokens) {
			return ""
		}
		return tokens[i].Fold
	}
	for i, token := range tokens {
		if city, _, ok := CutCity(token.Fold); ok {
			f.Cities = addUnique(f.Cities, city)
			continue
		}
		if last := token.Fold[len(token.Fold)-1]; last < '0' || last > '9' {
			continue
		}
		prev, next := at(i-1), at(i+1)
		switch {
		case prev == "%" || prev == "yuzde" || next == "%" || next == "percent":
			points, err := percent.Parse(token.Fold)
			if err != nil {
				points = 0
			}
			f.Percents = addUnique(f.Percents, points)
		case strings.HasPrefix(next, "gun") || next == "day" || next == "days":
			f.Days = addUnique(f.Days, days(token.Fold, 1))
			f.WindowAt = append(f.WindowAt, i)
		case strings.HasPrefix(next, "hafta") || next == "week" || next == "weeks":
			f.Days = addUnique(f.Days, days(token.Fold, 7))
			f.WindowAt = append(f.WindowAt, i)
		default:
			f.Others = append(f.Others, token.Text)
		}
	}
	if signedPercent.MatchString(text) {
		f.Percents = addUnique(f.Percents, 0)
	}
	return f
}

// signedPercent finds a minus sign, or a word for one, on a percentage: "-%10",
// "% - 10", "- 10%", "10-%". It reads the raw text because Tokens drops a dash that
// does not touch a digit. A dash used as punctuation there, as in "sale - 10% off",
// looks the same and also matches. "30-percent" and "30% - today" do not.
var signedPercent = regexp.MustCompile(strings.NewReplacer(
	"DASH", `[\p{Pd}−]`,
	"GAP", `[\s\p{Z}\p{Cf}]*`,
	"SIGN", `(?:%|y[uü]\p{M}*zde)`,
	"NUMBER", `[.,]?\d[\d.,]*`,
).Replace(`(?i)(?:DASH|\b(?:eksi|minus|negative)\b)GAP(?:SIGN|NUMBERGAP(?:%|percent))|SIGNGAPDASHGAPNUMBER|\dGAPDASHGAP%`))

// CutCity splits a folded word such as "istanbuldaki" into the city and its suffix.
func CutCity(word string) (city, suffix string, ok bool) {
	for _, city := range Cities {
		if suffix, ok := strings.CutPrefix(word, strings.ToLower(city)); ok {
			return city, suffix, true
		}
	}
	return "", "", false
}

// days bounds the count before multiplying, so no input can overflow into a valid value.
func days(s string, unit int) int {
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 10_000 {
		return -1
	}
	return n * unit
}

func addUnique[T comparable](list []T, v T) []T {
	if slices.Contains(list, v) {
		return list
	}
	return append(list, v)
}

var turkishWord = regexp.MustCompile(`^(sepet|musteri|kullanici|indirim|gonder|alisveris)`)

// Language returns "tr" or "en", the language the campaign copy is written in.
func Language(text string) string {
	for _, token := range Tokens(text) {
		if turkishWord.MatchString(token.Fold) {
			return "tr"
		}
	}
	return "en"
}
