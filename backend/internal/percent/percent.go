// Package percent represents discounts exactly, without floating point.
package percent

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// BasisPoints is a percentage in hundredths: 12.5% is 1250. In JSON it is the
// percentage itself, so 1250 reads and writes as 12.5.
type BasisPoints int

const Max BasisPoints = 100_00

var pattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,2})(?:[.,]([0-9]{1,2}))?$`)

// Parse reads a plain decimal with a point or comma and at most two decimal
// places. Anything else is an error, never a rounded value. It does not check the range.
func Parse(s string) (BasisPoints, error) {
	m := pattern.FindStringSubmatch(s)
	if m == nil {
		return 0, fmt.Errorf("not a percentage with at most two decimal places: %.20q", s)
	}
	n, err := strconv.Atoi(m[1] + (m[2] + "00")[:2])
	return BasisPoints(n), err
}

// Valid reports whether p is a usable discount: more than 0%, at most 100%.
func (p BasisPoints) Valid() bool { return p > 0 && p <= Max }

func (p BasisPoints) String() string {
	s := fmt.Sprintf("%d.%02d", p/100, p%100)
	return strings.TrimSuffix(strings.TrimRight(s, "0"), ".")
}

func (p BasisPoints) MarshalJSON() ([]byte, error) {
	if p < 0 {
		return nil, errors.New("negative percentage")
	}
	return []byte(p.String()), nil
}

func (p *BasisPoints) UnmarshalJSON(raw []byte) error {
	value, err := Parse(string(raw)) // quotes, signs, exponents and null do not match
	if err != nil {
		return err
	}
	*p = value
	return nil
}
