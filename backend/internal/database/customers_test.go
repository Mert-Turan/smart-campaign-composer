package database

import (
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

var seededAt = time.Date(2026, 12, 28, 9, 0, 0, 123456789, time.UTC)

func TestCustomersAreReproducible(t *testing.T) {
	first := Customers(seededAt)
	if !reflect.DeepEqual(first, Customers(seededAt)) {
		t.Fatal("two runs differ")
	}
	// Another day gives the same people with the same ages.
	const later = 400 * 24 * time.Hour
	moved := Customers(seededAt.Add(later))
	for i := range first {
		for _, at := range []**time.Time{&moved[i].CartAt, &moved[i].PurchasedAt} {
			if *at != nil {
				back := (*at).Add(-later)
				*at = &back
			}
		}
	}
	if !reflect.DeepEqual(first, moved) {
		t.Error("the data depends on the date, not only its timestamps")
	}
	// Written down once, so a change of the generator cannot pass unnoticed.
	if c := first[0]; c.ID != 1001 || *c.FirstName != "Yağmur" || c.City != "Ankara" {
		t.Errorf("the first customer is now %d %q from %s", c.ID, *c.FirstName, c.City)
	}
}

// TestCustomersVary checks that every kind of customer exists often enough to be seen.
func TestCustomersVary(t *testing.T) {
	all := Customers(seededAt)
	if len(all)+6 != 5000 || all[0].ID <= 6 {
		t.Fatalf("%d customers from ID %d", len(all), all[0].ID)
	}
	count := map[string]int{}
	note := func(what string, is bool) {
		if is {
			count[what]++
		}
	}
	for _, c := range all {
		count["city "+c.City]++
		note("both channels", c.SMS && c.Email)
		note("only SMS", c.SMS && !c.Email)
		note("only email", !c.SMS && c.Email)
		note("no channel", !c.SMS && !c.Email)
		note("no name", c.FirstName == nil)
		if c.FirstName != nil {
			name := *c.FirstName
			if !utf8.ValidString(name) {
				t.Errorf("%d has an invalid name", c.ID)
			}
			note("blank name", strings.TrimSpace(name) == "")
			note("name over 20 characters", utf8.RuneCountInString(name) > 20)
			note("name over 140 characters", utf8.RuneCountInString(name) > 140)
			note("Turkish letters", strings.ContainsAny(name, "çğıöşüÇĞİÖŞÜâ"))
			note("other scripts", strings.ContainsFunc(name, func(r rune) bool { return r > 0x370 && r < 0x1E00 || r > 0x3000 }))
			note("combining mark", strings.Contains(name, "\u0303"))
		}
		note("never added to cart", c.CartAt == nil)
		note("cart state unknown", c.CartAt != nil && c.CartItems == nil)
		note("empty cart", c.CartItems != nil && *c.CartItems == 0)
		note("never purchased", c.PurchasedAt == nil)
		if c.CartAt != nil {
			note("cart within 30 days", c.CartAt.After(seededAt.AddDate(0, 0, -30)))
			note("cart older than 90 days", c.CartAt.Before(seededAt.AddDate(0, 0, -90)))
			if c.PurchasedAt != nil {
				note("purchase before cart", c.PurchasedAt.Before(*c.CartAt))
				note("purchase with cart", c.PurchasedAt.Equal(*c.CartAt))
				note("purchase after cart", c.PurchasedAt.After(*c.CartAt))
			}
		}
		for _, at := range []*time.Time{c.CartAt, c.PurchasedAt} {
			if at != nil && (at.After(seededAt) || at.Before(seededAt.AddDate(-2, 0, 0))) {
				t.Errorf("%d has a timestamp at %s", c.ID, at)
			}
		}
	}
	for what, least := range map[string]int{
		"city Istanbul": 1800, "city Ankara": 850, "city Izmir": 600, "city Bursa": 400, "city Antalya": 400, "city Trabzon": 50, "city Eskişehir": 50,
		"both channels": 2000, "only SMS": 700, "only email": 900, "no channel": 400,
		"no name": 200, "blank name": 20, "name over 20 characters": 100, "name over 140 characters": 20, "Turkish letters": 1000, "other scripts": 100, "combining mark": 10,
		"never added to cart": 600, "cart state unknown": 200, "empty cart": 700, "never purchased": 1500, "cart within 30 days": 2000, "cart older than 90 days": 300,
		"purchase before cart": 1300, "purchase with cart": 20, "purchase after cart": 800,
	} {
		if count[what] < least {
			t.Errorf("%s: %d, want at least %d", what, count[what], least)
		}
	}
	t.Logf("%v", count)
}
