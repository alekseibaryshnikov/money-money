// Package money provides exact monetary arithmetic on integer minor units.
//
// Amounts are int64 minor units paired with a Currency. Floats are never used.
// Rounding happens in exactly one place: Convert (half-even, a.k.a. banker's rounding).
package money

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/shopspring/decimal"
)

// Errors returned by this package. Use errors.Is.
var (
	ErrInvalidAmount     = errors.New("invalid amount")
	ErrTooManyDecimals   = fmt.Errorf("%w: too many decimal places", ErrInvalidAmount)
	ErrOverflow          = errors.New("amount overflow")
	ErrCurrencyMismatch  = errors.New("currency mismatch")
	ErrInvalidCurrency   = errors.New("invalid currency")
	ErrInvalidRate       = errors.New("exchange rate must be positive")
	maxMinorUnitExponent = uint8(4)
)

// Currency describes an ISO 4217 currency.
type Currency struct {
	Code       string // three uppercase ASCII letters, e.g. "USD"
	MinorUnits uint8  // decimal places of the minor unit: USD=2, JPY=0, KWD=3
}

// NewCurrency validates and builds a Currency.
func NewCurrency(code string, minorUnits uint8) (Currency, error) {
	if len(code) != 3 {
		return Currency{}, fmt.Errorf("%w: code %q", ErrInvalidCurrency, code)
	}
	for i := 0; i < 3; i++ {
		if code[i] < 'A' || code[i] > 'Z' {
			return Currency{}, fmt.Errorf("%w: code %q", ErrInvalidCurrency, code)
		}
	}
	if minorUnits > maxMinorUnitExponent {
		return Currency{}, fmt.Errorf("%w: %d minor units", ErrInvalidCurrency, minorUnits)
	}
	return Currency{Code: code, MinorUnits: minorUnits}, nil
}

// Amount is an immutable value: Minor units of Currency. Minor is never math.MinInt64.
type Amount struct {
	Minor    int64
	Currency Currency
}

// New builds an Amount from minor units.
func New(minor int64, c Currency) (Amount, error) {
	if minor == math.MinInt64 {
		return Amount{}, ErrOverflow
	}
	return Amount{Minor: minor, Currency: c}, nil
}

// Parse reads a strict decimal string such as "100", "100.5" or "-0.01" in currency c.
//
// Rejected: empty input, whitespace, '+', exponents, leading '.', trailing '.',
// superfluous leading zeros ("01"), more fraction digits than c.MinorUnits, and
// values that do not fit int64 minor units.
func Parse(s string, c Currency) (Amount, error) {
	orig := s
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	intPart, frac, hasDot := strings.Cut(s, ".")
	if intPart == "" || !allDigits(intPart) || (len(intPart) > 1 && intPart[0] == '0') {
		return Amount{}, fmt.Errorf("%w: %q", ErrInvalidAmount, orig)
	}
	if hasDot && (frac == "" || !allDigits(frac)) {
		return Amount{}, fmt.Errorf("%w: %q", ErrInvalidAmount, orig)
	}
	if len(frac) > int(c.MinorUnits) {
		return Amount{}, fmt.Errorf("%w: %q for %s", ErrTooManyDecimals, orig, c.Code)
	}
	digits := intPart + frac + strings.Repeat("0", int(c.MinorUnits)-len(frac))

	var v uint64
	for i := 0; i < len(digits); i++ {
		d := uint64(digits[i] - '0')
		if v > (math.MaxInt64-d)/10 {
			return Amount{}, fmt.Errorf("%w: %q", ErrOverflow, orig)
		}
		v = v*10 + d
	}
	minor := int64(v)
	if neg {
		minor = -minor
	}
	return Amount{Minor: minor, Currency: c}, nil
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return len(s) > 0
}

// String renders the amount as a decimal string with exactly MinorUnits fraction digits
// (no currency code), e.g. 10050 USD -> "100.50", 1500 JPY -> "1500".
func (a Amount) String() string {
	exp := int(a.Currency.MinorUnits)
	m := a.Minor
	sign := ""
	var u uint64
	if m < 0 {
		sign = "-"
		u = uint64(-m) // safe: Minor is never MinInt64
	} else {
		u = uint64(m)
	}
	s := fmt.Sprintf("%d", u)
	if exp == 0 {
		return sign + s
	}
	if len(s) <= exp {
		s = strings.Repeat("0", exp-len(s)+1) + s
	}
	return sign + s[:len(s)-exp] + "." + s[len(s)-exp:]
}

// IsZero reports whether the amount is zero.
func (a Amount) IsZero() bool { return a.Minor == 0 }

// IsPositive reports whether the amount is > 0.
func (a Amount) IsPositive() bool { return a.Minor > 0 }

// Neg returns -a.
func (a Amount) Neg() Amount { return Amount{Minor: -a.Minor, Currency: a.Currency} }

// Add returns a+b. Currencies must match; overflow is an error.
func (a Amount) Add(b Amount) (Amount, error) {
	if a.Currency != b.Currency {
		return Amount{}, fmt.Errorf("%w: %s vs %s", ErrCurrencyMismatch, a.Currency.Code, b.Currency.Code)
	}
	s := a.Minor + b.Minor
	if (b.Minor > 0 && s < a.Minor) || (b.Minor < 0 && s > a.Minor) || s == math.MinInt64 {
		return Amount{}, ErrOverflow
	}
	return Amount{Minor: s, Currency: a.Currency}, nil
}

// Sub returns a-b. Currencies must match; overflow is an error.
func (a Amount) Sub(b Amount) (Amount, error) {
	return a.Add(b.Neg())
}

// Cmp compares two amounts of the same currency, returning -1, 0 or +1.
func (a Amount) Cmp(b Amount) (int, error) {
	if a.Currency != b.Currency {
		return 0, fmt.Errorf("%w: %s vs %s", ErrCurrencyMismatch, a.Currency.Code, b.Currency.Code)
	}
	switch {
	case a.Minor < b.Minor:
		return -1, nil
	case a.Minor > b.Minor:
		return 1, nil
	}
	return 0, nil
}

// Convert converts a into currency dest at rate (1 unit of a's major currency = rate units
// of dest's major currency), scaling for differing minor-unit exponents and rounding
// half-even to dest's minor unit. This is the only place money is rounded.
func Convert(a Amount, dest Currency, rate decimal.Decimal) (Amount, error) {
	if !rate.IsPositive() {
		return Amount{}, ErrInvalidRate
	}
	shift := int32(dest.MinorUnits) - int32(a.Currency.MinorUnits)
	d := decimal.NewFromInt(a.Minor).Mul(rate).Shift(shift).RoundBank(0)
	bi := d.BigInt()
	if !bi.IsInt64() || bi.Int64() == math.MinInt64 {
		return Amount{}, ErrOverflow
	}
	return Amount{Minor: bi.Int64(), Currency: dest}, nil
}
