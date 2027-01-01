package smoke

import (
	"testing"
	"time"

	"smartcampaign/internal/campaign"
	"smartcampaign/internal/database"
	"smartcampaign/internal/segment"
)

// seedCustomers adds the generated customers as of at.
func (s *shop) seedCustomers(at time.Time, want int64) {
	s.Helper()
	if n, err := database.SeedCustomers(s.ctx, s.pool, at); err != nil || n != want {
		s.Fatalf("added %d customers, want %d: %v", n, want, err)
	}
}

// TestCustomersAreAddedOnce upgrades a database that is already in use.
func TestCustomersAreAddedOnce(t *testing.T) {
	s := newShop(t)
	approved, draft := s.draft(), s.draft()
	s.exec("UPDATE channel_pacing SET paused_until = now() + interval '1 hour'")
	s.mustApprove(approved)
	s.exec("UPDATE customers SET sms_consent = false WHERE id = 2")
	s.exec("INSERT INTO customers VALUES (1500, 'Mevcut', 'Bursa', false, false, NULL, NULL, NULL)") // this ID was taken
	s.exec("CREATE TABLE before AS SELECT * FROM customers")

	done := make(chan int64, 3)
	for range 3 { // stacks that start together
		go func() {
			n, err := database.SeedCustomers(s.ctx, s.pool, time.Now())
			if err != nil {
				t.Error(err)
			}
			done <- n
		}()
	}
	if n := <-done + <-done + <-done; n != 4993 || s.count("customers") != 5000 {
		t.Errorf("added %d, %d customers in total", n, s.count("customers"))
	}
	if n := s.count("(SELECT * FROM before EXCEPT SELECT * FROM customers) changed"); n != 0 {
		t.Errorf("%d existing customers changed", n)
	}
	if s.count("campaign_recipients") != 6 || s.count("deliveries") != 4 || s.review(approved).Preview.Audience.MatchedCustomers != 3 {
		t.Error("a stored campaign changed")
	}
	s.mustApprove(draft) // the new people were not reviewed, so they are neither added nor in the way
	if n := s.count("deliveries"); n != 8 {
		t.Errorf("%d deliveries, want 8", n)
	}

	s.exec("UPDATE customers SET email_consent = NOT email_consent WHERE id = 2000")
	s.exec("DELETE FROM customers WHERE id = 3000") // somebody asked to be forgotten
	s.exec("DROP TABLE before")
	s.exec("CREATE TABLE before AS SELECT * FROM customers")
	s.seedCustomers(time.Now().Add(240*time.Hour), 0)
	if s.count("customers") != 4999 || s.count("(SELECT * FROM before EXCEPT SELECT * FROM customers) changed") != 0 {
		t.Error("a second start changed customers")
	}
}

// TestGeneratedAudiences compares the audience query with a count in Go over the same people.
func TestGeneratedAudiences(t *testing.T) {
	s := newShop(t)
	s.exec("DELETE FROM customers") // without the fixtures, whose times come from another clock
	s.seedCustomers(fixedT, 4994)
	people := database.Customers(fixedT)
	for _, tc := range []struct {
		rule segment.Rule
		want segment.Counts // written down from the first run, which the count in Go confirmed
	}{
		{segment.Rule{City: "Istanbul", WindowDays: 30}, segment.Counts{MatchedCustomers: 552, EligibleSMS: 369, EligibleEmail: 404, PlannedDeliveries: 773}},
		{segment.Rule{City: "Istanbul", WindowDays: 7}, segment.Counts{MatchedCustomers: 234, EligibleSMS: 145, EligibleEmail: 176, PlannedDeliveries: 321}},
		{segment.Rule{City: "Istanbul", WindowDays: 365}, segment.Counts{MatchedCustomers: 883, EligibleSMS: 581, EligibleEmail: 646, PlannedDeliveries: 1227}},
		{segment.Rule{City: "Ankara", WindowDays: 14}, segment.Counts{MatchedCustomers: 154, EligibleSMS: 105, EligibleEmail: 120, PlannedDeliveries: 225}},
		{segment.Rule{City: "Izmir", WindowDays: 30}, segment.Counts{MatchedCustomers: 209, EligibleSMS: 157, EligibleEmail: 146, PlannedDeliveries: 303}},
		{segment.Rule{City: "Bursa", WindowDays: 60}, segment.Counts{MatchedCustomers: 186, EligibleSMS: 120, EligibleEmail: 136, PlannedDeliveries: 256}},
		{segment.Rule{City: "Antalya", WindowDays: 1}, segment.Counts{MatchedCustomers: 8, EligibleSMS: 8, EligibleEmail: 5, PlannedDeliveries: 13}},
	} {
		recipients, err := segment.Resolve(s.ctx, s.pool, tc.rule, fixedT)
		if err != nil {
			t.Fatal(err)
		}
		var counted segment.Counts
		for _, c := range people {
			if c.City != tc.rule.City || c.CartAt == nil || fixedT.Sub(*c.CartAt) > time.Duration(tc.rule.WindowDays)*24*time.Hour ||
				c.CartItems == nil || *c.CartItems == 0 || c.PurchasedAt != nil && !c.PurchasedAt.Before(*c.CartAt) {
				continue
			}
			counted.MatchedCustomers++
			if c.SMS {
				counted.EligibleSMS++
			}
			if c.Email {
				counted.EligibleEmail++
			}
		}
		counted.PlannedDeliveries = counted.EligibleSMS + counted.EligibleEmail
		if got := segment.Count(recipients); got != counted || got != tc.want {
			t.Errorf("%s, %d days: the query found %+v, Go counts %+v, want %+v", tc.rule.City, tc.rule.WindowDays, got, counted, tc.want)
		}
	}
}

// TestTheWholeDemoAudience sends the example campaign to the generated customers.
func TestTheWholeDemoAudience(t *testing.T) {
	s := newShop(t)
	s.seedCustomers(time.Now(), 4994)
	started := time.Now()
	id := s.draft()
	drafted := time.Since(started)
	r := s.review(id)
	a := r.Content.Assignments
	if a.SMS.Personalized == 0 || a.SMS.NeutralMissingName == 0 || a.SMS.NeutralTooLong == 0 || a.Email.NeutralMissingName == 0 {
		t.Errorf("a kind of message is missing from the demonstration: %+v", a)
	}
	started = time.Now()
	s.mustApprove(id)
	t.Logf("%+v, analyzed and drafted in %s, approved in %s", r.Preview.Audience, drafted, time.Since(started))
	planned := r.Preview.Audience.PlannedDeliveries
	if n := s.count("deliveries"); n != planned || planned < 400 {
		t.Fatalf("%d deliveries, %d planned", n, planned)
	}
	url := s.provide(nil)
	for range 2 {
		s.start(s.worker(url))
	}
	s.deliver(s.worker(url))
	p := s.review(id).Progress
	if p.State != "completed" || p.SMS.Accepted+p.Email.Accepted != planned || s.count("provider.requests") != planned {
		t.Errorf("got %+v after %d requests", p, s.count("provider.requests"))
	}
}

// TestEverybodyAtOnce is the largest campaign these customers allow: all 5,000, both
// channels, one name that does not fit.
func TestEverybodyAtOnce(t *testing.T) {
	s := newShop(t)
	s.seedCustomers(time.Now(), 4994)
	s.exec(`UPDATE customers SET city = 'Istanbul', sms_consent = true, email_consent = true, cart_item_count = 1,
		last_cart_addition_at = now() - interval '1 day', last_purchase_at = NULL, first_name = CASE WHEN id = 4000 THEN repeat('ğ', 150) ELSE 'Ayşe' END`)
	s.exec("UPDATE channel_pacing SET paused_until = now() + interval '1 hour'")
	id := s.draft()
	if a := s.review(id).Content.Assignments; a.SMS.Personalized != 4999 || a.SMS.NeutralTooLong != 1 || a.Email.Personalized != 5000 {
		t.Errorf("got %+v", a)
	}
	started := time.Now()
	s.mustApprove(id)
	took := time.Since(started)
	t.Logf("approved 10,000 deliveries in %s", took)
	if took > 10*time.Second { // the page waits 20 seconds and the API 15
		t.Errorf("the approval took %s", took)
	}
	if want := (campaign.Tally{Total: 5000, Pending: 5000, Paused: true}); s.review(id).Progress.SMS != want || s.count("deliveries") != 10000 {
		t.Errorf("got %+v", s.review(id).Progress)
	}
}
