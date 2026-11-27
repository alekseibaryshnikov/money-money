package money

import (
	"errors"
	"math"
	"testing"

	"github.com/shopspring/decimal"
)

var (
	usd = Currency{"USD", 2}
	jpy = Currency{"JPY", 0}
	kwd = Currency{"KWD", 3}
	eur = Currency{"EUR", 2}
)

func TestParseAndString(t *testing.T) {
	cases := []struct {
		in    string
		c     Currency
		minor int64
		out   string
	}{
		{"0", usd, 0, "0.00"},
		{"0.00", usd, 0, "0.00"},
		{"100", usd, 10000, "100.00"},
		{"100.5", usd, 10050, "100.50"},
		{"100.50", usd, 10050, "100.50"},
		{"0.01", usd, 1, "0.01"},
		{"-0.01", usd, -1, "-0.01"},
		{"-12.34", usd, -1234, "-12.34"},
		{"1500", jpy, 1500, "1500"},
		{"0", jpy, 0, "0"},
		{"1.234", kwd, 1234, "1.234"},
		{"1.2", kwd, 1200, "1.200"},
		{"92233720368547758.07", usd, math.MaxInt64, "92233720368547758.07"},
	}
	for _, tc := range cases {
		a, err := Parse(tc.in, tc.c)
		if err != nil {
			t.Fatalf("Parse(%q): %v", tc.in, err)
		}
		if a.Minor != tc.minor {
			t.Errorf("Parse(%q).Minor = %d, want %d", tc.in, a.Minor, tc.minor)
		}
		if got := a.String(); got != tc.out {
			t.Errorf("String() = %q, want %q", got, tc.out)
		}
	}
}

func TestParseRejects(t *testing.T) {
	bad := []struct {
		in  string
		c   Currency
		err error
	}{
		{"", usd, ErrInvalidAmount},
		{"-", usd, ErrInvalidAmount},
		{" 1", usd, ErrInvalidAmount},
		{"1 ", usd, ErrInvalidAmount},
		{"+1", usd, ErrInvalidAmount},
		{".5", usd, ErrInvalidAmount},
		{"5.", usd, ErrInvalidAmount},
		{"01", usd, ErrInvalidAmount},
		{"1e3", usd, ErrInvalidAmount},
		{"1,000.00", usd, ErrInvalidAmount},
		{"1.2.3", usd, ErrInvalidAmount},
		{"--1", usd, ErrInvalidAmount},
		{"abc", usd, ErrInvalidAmount},
		{"1.001", usd, ErrTooManyDecimals},
		{"1.5", jpy, ErrTooManyDecimals},
		{"1.2345", kwd, ErrTooManyDecimals},
		{"92233720368547758.08", usd, ErrOverflow},
		{"99999999999999999999", usd, ErrOverflow},
	}
	for _, tc := range bad {
		if _, err := Parse(tc.in, tc.c); !errors.Is(err, tc.err) {
			t.Errorf("Parse(%q, %s) err = %v, want %v", tc.in, tc.c.Code, err, tc.err)
		}
	}
}

func TestAddSub(t *testing.T) {
	a, _ := New(100, usd)
	b, _ := New(250, usd)
	s, err := a.Add(b)
	if err != nil || s.Minor != 350 {
		t.Fatalf("add: %v %v", s, err)
	}
	d, err := a.Sub(b)
	if err != nil || d.Minor != -150 {
		t.Fatalf("sub: %v %v", d, err)
	}
	if _, err := a.Add(Amount{1, eur}); !errors.Is(err, ErrCurrencyMismatch) {
		t.Fatalf("mismatch: %v", err)
	}
	max, _ := New(math.MaxInt64, usd)
	one, _ := New(1, usd)
	if _, err := max.Add(one); !errors.Is(err, ErrOverflow) {
		t.Fatalf("overflow add: %v", err)
	}
	min := Amount{-math.MaxInt64, usd}
	if _, err := min.Sub(one); !errors.Is(err, ErrOverflow) {
		t.Fatalf("overflow sub: %v", err)
	}
}

func TestNewRejectsMinInt64(t *testing.T) {
	if _, err := New(math.MinInt64, usd); !errors.Is(err, ErrOverflow) {
		t.Fatalf("got %v", err)
	}
}

func TestNewCurrency(t *testing.T) {
	if _, err := NewCurrency("USD", 2); err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{"", "US", "usd", "USDD", "U$D"} {
		if _, err := NewCurrency(code, 2); !errors.Is(err, ErrInvalidCurrency) {
			t.Errorf("%q: %v", code, err)
		}
	}
	if _, err := NewCurrency("USD", 5); !errors.Is(err, ErrInvalidCurrency) {
		t.Error("exponent 5 accepted")
	}
}

func TestConvert(t *testing.T) {
	d := func(s string) decimal.Decimal { return decimal.RequireFromString(s) }
	cases := []struct {
		name  string
		minor int64
		from  Currency
		to    Currency
		rate  string
		want  int64
	}{
		{"usd->eur", 10000, usd, eur, "0.92", 9200},
		{"half-even ties to even (down)", 5, usd, usd, "0.5", 2},      // 2.5 -> 2
		{"half-even ties to even (up)", 7, usd, usd, "0.5", 4},        // 3.5 -> 4
		{"just below half rounds down", 6, usd, usd, "0.58333333", 3}, // 3.49999998 -> 3
		{"usd->jpy drops exponent", 10000, usd, jpy, "150.5", 15050},
		{"jpy->usd adds exponent", 15050, jpy, usd, "0.0066", 9933},
		{"usd->kwd adds exponent", 10000, usd, kwd, "0.3075", 30750},
		{"dust rounds to zero", 1, usd, jpy, "0.5", 0},
	}
	for _, tc := range cases {
		got, err := Convert(Amount{tc.minor, tc.from}, tc.to, d(tc.rate))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got.Minor != tc.want || got.Currency != tc.to {
			t.Errorf("%s: got %d %s, want %d %s", tc.name, got.Minor, got.Currency.Code, tc.want, tc.to.Code)
		}
	}
}

func TestConvertErrors(t *testing.T) {
	a := Amount{100, usd}
	if _, err := Convert(a, eur, decimal.Zero); !errors.Is(err, ErrInvalidRate) {
		t.Errorf("zero rate: %v", err)
	}
	if _, err := Convert(a, eur, decimal.NewFromInt(-1)); !errors.Is(err, ErrInvalidRate) {
		t.Errorf("negative rate: %v", err)
	}
	big := Amount{math.MaxInt64, usd}
	if _, err := Convert(big, eur, decimal.NewFromInt(10)); !errors.Is(err, ErrOverflow) {
		t.Errorf("overflow: %v", err)
	}
}

func FuzzParseStringRoundTrip(f *testing.F) {
	for _, s := range []string{"0", "1.23", "-4.50", "1e3", "01", "92233720368547758.07", ".", "-", "1.", "９"} {
		f.Add(s, uint8(2))
	}
	f.Fuzz(func(t *testing.T, s string, exp uint8) {
		c, err := NewCurrency("XXX", exp%5)
		if err != nil {
			t.Skip()
		}
		a, err := Parse(s, c)
		if err != nil {
			return
		}
		if a.Minor == math.MinInt64 {
			t.Fatalf("Parse(%q) produced MinInt64", s)
		}
		out := a.String()
		b, err := Parse(out, c)
		if err != nil {
			t.Fatalf("String() output %q does not re-parse: %v", out, err)
		}
		if a != b {
			t.Fatalf("round trip %q -> %d -> %q -> %d", s, a.Minor, out, b.Minor)
		}
	})
}
