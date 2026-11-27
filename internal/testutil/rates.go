package testutil

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shopspring/decimal"

	"github.com/alekseibaryshnikov/money-money/internal/fx"
)

// FakeRates is a controllable rate provider for tests. It derives cross rates from a feed with
// the same code as production (fx.CrossRate), counts lookups, and can be made to fail or go stale.
type FakeRates struct {
	Calls atomic.Int64

	mu   sync.Mutex
	feed fx.Feed
	err  error
}

// NewFakeRates returns rates quoted against EUR, as of now.
func NewFakeRates() *FakeRates {
	d := decimal.RequireFromString
	return &FakeRates{feed: fx.Feed{
		Source:    "fake-bank",
		Reference: "EUR",
		AsOf:      time.Now().UTC().Truncate(time.Second),
		Rates: map[string]decimal.Decimal{
			"USD": d("1.0870"), "GBP": d("0.8450"), "JPY": d("163.2"), "KWD": d("0.3345"),
		},
	}}
}

// Rate implements ledger.Rates.
func (f *FakeRates) Rate(_ context.Context, base, quote string) (fx.Rate, error) {
	f.Calls.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return fx.Rate{}, f.err
	}
	if age := time.Since(f.feed.AsOf); age > 24*time.Hour {
		return fx.Rate{}, errors.Join(fx.ErrUnavailable, errors.New("stale feed"))
	}
	return fx.CrossRate(f.feed, base, quote)
}

// SetRate changes the units of code per 1 reference currency.
func (f *FakeRates) SetRate(code, value string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.feed.Rates[code] = decimal.RequireFromString(value)
}

// FailWith makes every lookup return err (nil restores service).
func (f *FakeRates) FailWith(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

// Outage makes lookups fail with fx.ErrUnavailable until Restore.
func (f *FakeRates) Outage() {
	f.FailWith(errors.Join(fx.ErrUnavailable, errors.New("bank unreachable")))
}

// Restore ends an outage.
func (f *FakeRates) Restore() { f.FailWith(nil) }

// MakeStale ages the feed by d.
func (f *FakeRates) MakeStale(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.feed.AsOf = f.feed.AsOf.Add(-d)
}
