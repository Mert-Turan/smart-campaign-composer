package database

import (
	"context"
	"fmt"
	"hash/fnv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The generated customers come after the six fixtures, 5,000 people in total. Every value
// follows from the customer's ID and the moment of seeding. All people are synthetic.
const (
	firstCustomerID = 1001
	customerCount   = 4994
	// customersSeed marks in schema_migrations that they were inserted. A later start then
	// does not bring back somebody who was deleted since.
	customersSeed = "seed/customers-1"
)

// Customer is one row of the customers table. Nil means unknown or never.
type Customer struct {
	ID          int64
	FirstName   *string
	City        string
	SMS, Email  bool
	CartAt      *time.Time
	CartItems   *int32
	PurchasedAt *time.Time
}

// roll returns a number below n that depends only on the ID and the question. It does not
// use math/rand, whose sequence may change with a Go version.
func roll(id int64, question string, n int) int {
	h := fnv.New64a()
	fmt.Fprintf(h, "%s/%d", question, id)
	x := h.Sum64()
	x ^= x >> 32 // FNV mixes the last digits of the ID mostly into the low bits
	x *= 0x9E3779B97F4A7C15
	return int((x >> 32) % uint64(n))
}

// pick chooses by weight.
func pick[T any](id int64, question string, options []weighted[T]) T {
	total := 0
	for _, o := range options {
		total += o.weight
	}
	r := roll(id, question, total)
	for _, o := range options {
		if r -= o.weight; r < 0 {
			return o.value
		}
	}
	panic("unreachable")
}

type weighted[T any] struct {
	value  T
	weight int
}

var (
	// The last two cannot be targeted. A real customer table has such rows too.
	cities = []weighted[string]{{"Istanbul", 40}, {"Ankara", 20}, {"Izmir", 15}, {"Bursa", 10}, {"Antalya", 10}, {"Trabzon", 3}, {"Eskişehir", 2}}

	// SMS, email.
	consents = []weighted[[2]bool]{{[2]bool{true, true}, 50}, {[2]bool{true, false}, 18}, {[2]bool{false, true}, 22}, {[2]bool{false, false}, 10}}

	nameKinds = []weighted[string]{{"turkish", 74}, {"international", 15}, {"missing", 6}, {"blank", 1}, {"long", 3}, {"oversized", 1}}

	turkishNames = strings.Fields(`Ahmet Ali Arda Aslı Aylin Ayşe Barış Berk Beyza Burcu Büşra Can Cansu Cem Ceren Çağla Çağrı
		Defne Deniz Doğa Ebru Ece Eda Efe Elif Emine Emre Esra Fatma Furkan Gizem Gökçe Gökhan Gül Hakan Hande Hasan Hatice
		Hüseyin Ilgın Irmak İbrahim İpek İrem Kaan Kerem Kübra Levent Mehmet Melis Merve Mustafa Nazlı Oğuz Onur Ömer Özge Özlem
		Pınar Rüzgâr Selin Sinan Şebnem Şeyma Şule Tolga Tuğba Ufuk Umut Ümit Yağmur Yasemin Yiğit Zehra Zeynep`)
	internationalNames = []string{"Anna", "John", "Maria", "David", "Sofía", "José", "Zoë", "Chloé", "Jürgen", "Søren", "Łukasz", "Nguyễn",
		"Siobhán", "O’Brian", "Jean-Luc", "Mary Ann", "Ольга", "Дмитрий", "Ελένη", "محمد", "ليلى", "美咲", "김민준", "Nin\u0303o"} // the last one is written with a combining mark
	longNames = []string{"Fatmanur Zeynep Sultan", "Abdurrahman Muhammet Emin", "Maximiliane Friederike Charlotte", "Mehmet Alparslan Kılıçarslan Tuğrulşah"}
	// Together with any generated SMS this exceeds 160 characters, so the neutral text is used.
	oversizedName = "Ayşe Gül Nur Zehra Fatma Betül Sümeyye Hatice Kübra Rabia Zeynep Elif Nisa Hümeyra Esma Şerife Meryem Hacer Emine Sultan Leyla Havva Zübeyde Gülsüm"

	// Days since the last cart addition, recent ones being the most frequent.
	cartAges = []weighted[[2]int]{{[2]int{0, 7}, 22}, {[2]int{7, 30}, 30}, {[2]int{30, 90}, 22}, {[2]int{90, 365}, 10}, {[2]int{-1, -1}, 16}}
	// An unknown number of items is not the same as an empty cart.
	carts = []weighted[string]{{"filled", 72}, {"empty", 22}, {"unknown", 6}}
	// The latest purchase, compared with the cart addition.
	purchases = []weighted[string]{{"never", 35}, {"before", 40}, {"after", 24}, {"same moment", 1}}
)

func name(id int64) *string {
	text := ""
	switch pick(id, "kind of name", nameKinds) {
	case "turkish":
		text = turkishNames[roll(id, "name", len(turkishNames))]
	case "international":
		text = internationalNames[roll(id, "name", len(internationalNames))]
	case "long":
		text = longNames[roll(id, "name", len(longNames))]
	case "oversized":
		text = oversizedName
	case "blank":
		text = "  "
	default:
		return nil
	}
	return &text
}

// minutes returns a time between two ages in days before at.
func minutes(id int64, question string, at time.Time, from, to int) time.Time {
	const day = 24 * 60
	return at.Add(-time.Duration(from*day+1+roll(id, question, (to-from)*day)) * time.Minute)
}

// Customers returns the generated customers as of one moment. Nothing lies in its future.
func Customers(at time.Time) []Customer {
	at = at.UTC().Truncate(time.Microsecond) // PostgreSQL precision
	all := make([]Customer, customerCount)
	for i := range all {
		id := int64(firstCustomerID + i)
		consent := pick(id, "consent", consents)
		c := Customer{ID: id, FirstName: name(id), City: pick(id, "city", cities), SMS: consent[0], Email: consent[1]}

		purchase := pick(id, "purchase", purchases)
		if age := pick(id, "cart age", cartAges); age[0] < 0 {
			// Never added anything, so there is no cart state and nothing to compare with.
			if purchase != "never" {
				bought := minutes(id, "purchased", at, 1, 500)
				c.PurchasedAt = &bought
			}
		} else {
			added := minutes(id, "added", at, age[0], age[1])
			c.CartAt = &added
			var items int32
			switch pick(id, "cart", carts) {
			case "filled":
				items = int32(1 + roll(id, "items", 6))
				c.CartItems = &items
			case "empty":
				c.CartItems = &items
			}
			bought := added
			switch purchase {
			case "before":
				bought = minutes(id, "purchased", added, 1, 300)
			case "after":
				bought = added.Add(time.Duration(float64(at.Sub(added)) * float64(1+roll(id, "purchased", 98)) / 100)).Truncate(time.Microsecond)
			}
			if purchase != "never" {
				c.PurchasedAt = &bought
			}
		}
		all[i] = c
	}
	return all
}

// SeedCustomers inserts the generated customers once per database. It changes no existing
// row: campaigns, snapshots and withdrawn consents stay as they are.
func SeedCustomers(ctx context.Context, pool *pgxpool.Pool, at time.Time) (inserted int64, err error) {
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		// A second run at the same time waits here for the first one.
		tag, err := tx.Exec(ctx, "INSERT INTO schema_migrations (name) VALUES ($1) ON CONFLICT DO NOTHING", customersSeed)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		var (
			ids         []int64
			names       []*string
			cities      []string
			sms, email  []bool
			added, paid []*time.Time
			items       []*int32
		)
		for _, c := range Customers(at) {
			ids, names, cities = append(ids, c.ID), append(names, c.FirstName), append(cities, c.City)
			sms, email = append(sms, c.SMS), append(email, c.Email)
			added, items, paid = append(added, c.CartAt), append(items, c.CartItems), append(paid, c.PurchasedAt)
		}
		tag, err = tx.Exec(ctx, `
			INSERT INTO customers (id, first_name, city, sms_consent, email_consent, last_cart_addition_at, cart_item_count, last_purchase_at)
			SELECT * FROM unnest($1::bigint[], $2::text[], $3::text[], $4::boolean[], $5::boolean[], $6::timestamptz[], $7::integer[], $8::timestamptz[])
			ON CONFLICT (id) DO NOTHING`, ids, names, cities, sms, email, added, items, paid)
		inserted = tag.RowsAffected()
		return err
	})
	return inserted, err
}
