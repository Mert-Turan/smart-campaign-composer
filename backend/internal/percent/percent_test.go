package percent

import (
	"encoding/json"
	"testing"
)

func TestParse(t *testing.T) {
	for in, want := range map[string]struct {
		points BasisPoints
		text   string
	}{
		"0.01": {1, "0.01"}, "0.5": {50, "0.5"}, "0.50": {50, "0.5"}, "1": {100, "1"},
		"7.99": {799, "7.99"}, "12.5": {1250, "12.5"}, "12,50": {1250, "12.5"}, "30": {3000, "30"},
		"30.05": {3005, "30.05"}, "99.99": {9999, "99.99"}, "100": {10000, "100"}, "100,00": {10000, "100"},
	} {
		got, err := Parse(in)
		if err != nil || got != want.points || !got.Valid() || got.String() != want.text {
			t.Errorf("Parse(%q) = %d (%s), %v", in, got, got, err)
		}
		raw, err := json.Marshal(got)
		if err != nil || string(raw) != want.text {
			t.Errorf("%q marshals to %s, %v", in, raw, err)
		}
		var back BasisPoints
		if err := json.Unmarshal(raw, &back); err != nil || back != got {
			t.Errorf("%s unmarshals to %d, %v", raw, back, err)
		}
	}
	for _, in := range []string{"", "-1", "+1", "1.", ".5", "0.001", "30.000", "1,000", "1.2.3", "1e1", "030", "1000", "３０", "NaN", `"30"`, "null", "99999999999999999999"} {
		if got, err := Parse(in); err == nil {
			t.Errorf("Parse(%q) = %d, want an error", in, got)
		}
	}
	for _, in := range []string{"0", "0.00", "100.01", "101", "999.99"} {
		if got, err := Parse(in); err != nil || got.Valid() {
			t.Errorf("%q must parse but be out of range, got %d, %v", in, got, err)
		}
	}
}
