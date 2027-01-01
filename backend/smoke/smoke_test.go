// Package smoke checks the running Compose stack. Run it with `make test`:
// it changes data and expects the isolated test database.
package smoke

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaign/internal/database"
)

func TestServicesRespond(t *testing.T) {
	client := &http.Client{Timeout: 5 * time.Second}
	for _, tc := range []struct{ name, url, want string }{
		{"web page", "http://web/", `<div id="app">`},
		{"api health through web", "http://web/api/healthz", `"status":"ok"`},
		{"api readiness through web", "http://web/api/readyz", `"database":"ok"`},
		{"model mode through web", "http://web/api/mode", `"model":"mock"`},
		{"api metrics through web", "http://web/api/metrics", `smartcampaign_deliveries{channel="sms",status="unknown"} 0`},
		{"worker metrics", "http://worker:8080/metrics", `smartcampaign_provider_responses_total{channel="sms",result="conflict"} 0`},
		{"worker readiness", "http://worker:8080/readyz", `"database":"ok"`},
		{"mock provider health", "http://mock-provider:8080/healthz", `"status":"ok"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := client.Get(tc.url)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			body, err := io.ReadAll(res.Body)
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != http.StatusOK || !strings.Contains(string(body), tc.want) {
				t.Fatalf("got %d %s, want 200 containing %s", res.StatusCode, body, tc.want)
			}
		})
	}
}

type customer struct {
	ID          int64
	FirstName   *string
	City        string
	SMS, Email  bool
	CartAt      *time.Time
	CartItems   *int32
	PurchasedAt *time.Time
}

// TestSimulationIsOffByDefault protects a normal start from demonstration rules.
func TestSimulationIsOffByDefault(t *testing.T) {
	if status, body := call(t, "POST", "http://mock-provider:8080/simulation", `[{"on":"send","status":500}]`); status != http.StatusNotFound {
		t.Errorf("got %d %s", status, body)
	}
}

// TestNoWayOut protects `make test` from a call to a paid or real service, whatever a later
// change does with keys and addresses.
func TestNoWayOut(t *testing.T) {
	for _, address := range []string{"api.anthropic.com:443", "1.1.1.1:443"} {
		if conn, err := net.DialTimeout("tcp", address, 2*time.Second); err == nil {
			conn.Close()
			t.Errorf("the test network reaches %s", address)
		}
	}
	if os.Getenv("ANTHROPIC_API_KEY") != "" {
		t.Error("the tests have an API key")
	}
}

func TestSeedMatchesFixtures(t *testing.T) {
	ctx, tx := withFixtures(t)
	rows, err := tx.Query(ctx, `SELECT id, first_name, city, sms_consent, email_consent,
		last_cart_addition_at, cart_item_count, last_purchase_at FROM customers ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[customer])
	if err != nil {
		t.Fatal(err)
	}

	const never = -1
	want := []struct {
		city              string
		sms, email        bool
		cartDays, buyDays int
	}{
		{"Istanbul", true, true, 5, 8},       // A
		{"Istanbul", true, true, 6, 2},       // B
		{"Istanbul", false, true, 10, never}, // C
		{"Istanbul", true, true, 31, never},  // D
		{"Ankara", true, true, 3, never},     // E
		{"Istanbul", true, false, 2, never},  // F
	}
	if len(got) != len(want) {
		t.Fatalf("got %d customers, want %d", len(got), len(want))
	}
	daysAgo := func(at *time.Time, days int) bool {
		if at == nil || days == never {
			return at == nil && days == never
		}
		return at.Equal(fixedT.Add(-time.Duration(days) * 24 * time.Hour))
	}
	for i, w := range want {
		g := got[i]
		if g.ID != int64(i+1) || g.FirstName == nil || g.City != w.city || g.SMS != w.sms || g.Email != w.email ||
			g.CartItems == nil || *g.CartItems != 1 || !daysAgo(g.CartAt, w.cartDays) || !daysAgo(g.PurchasedAt, w.buyDays) {
			t.Errorf("fixture %c: got %+v, want %+v", 'A'+i, g, w)
		}
	}
}

func TestMigrateAndSeedAreRepeatable(t *testing.T) {
	ctx, pool := openDatabase(t)
	const setConsent = "UPDATE customers SET sms_consent = $1 WHERE id = 6"
	var original bool
	var cartAt time.Time
	if err := pool.QueryRow(ctx, "SELECT sms_consent, last_cart_addition_at FROM customers WHERE id = 6").Scan(&original, &cartAt); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, setConsent, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// The test context may already have expired.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := pool.Exec(ctx, setConsent, original); err != nil {
			t.Error(err)
		}
	})

	// Overlapping runs, as when two stacks start against one database.
	done := make(chan error, 2)
	for range 2 {
		go func() {
			if err := database.Migrate(ctx, pool); err != nil {
				done <- err
				return
			}
			done <- database.Seed(ctx, pool, time.Now().Add(24*time.Hour))
		}()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}

	var count int
	var consent bool
	var cartAfter time.Time
	if err := pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM customers), sms_consent, last_cart_addition_at FROM customers WHERE id = 6").Scan(&count, &consent, &cartAfter); err != nil {
		t.Fatal(err)
	}
	if count != 6 {
		t.Errorf("got %d customers after reseeding, want 6", count)
	}
	if consent {
		t.Error("reseeding restored a withdrawn consent")
	}
	if !cartAfter.Equal(cartAt) {
		t.Errorf("reseeding moved a timestamp from %s to %s", cartAt, cartAfter)
	}
}

// fixedT is the frozen clock for the acceptance fixtures.
var fixedT = time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)

// withFixtures returns a transaction holding only the six fixtures, seeded at
// fixedT. It is always rolled back, so the shared test data never changes.
func withFixtures(t *testing.T) (context.Context, pgx.Tx) {
	t.Helper()
	ctx, pool := openDatabase(t)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	if _, err := tx.Exec(ctx, "DELETE FROM customers"); err != nil {
		t.Fatal(err)
	}
	if err := database.Seed(ctx, tx, fixedT); err != nil {
		t.Fatal(err)
	}
	return ctx, tx
}

// testDatabase is set in compose.test.yaml. Development uses a different name.
const testDatabase = "campaign_test"

// openDatabase fails the test unless the server confirms it is the test database.
func openDatabase(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	if os.Getenv("DATABASE_URL") == "" {
		t.Fatal("DATABASE_URL is not set, run `make test`")
	}
	pool, err := database.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var name string
	if err := pool.QueryRow(ctx, "SELECT current_database()").Scan(&name); err != nil {
		t.Fatal(err)
	}
	if name != testDatabase {
		t.Fatalf("refusing to run against database %q, want %q", name, testDatabase)
	}
	return ctx, pool
}
