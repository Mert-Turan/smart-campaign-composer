package segment

import "testing"

func TestDayCount(t *testing.T) {
	for n, want := range map[int]string{1: "1 day", 2: "2 days", 30: "30 days", 365: "365 days"} {
		if got := dayCount(n); got != want {
			t.Errorf("dayCount(%d) = %q, want %q", n, got, want)
		}
	}
}
