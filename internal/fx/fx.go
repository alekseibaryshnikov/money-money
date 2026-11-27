// Package fx provides exchange rates.
//
// A national bank publishes one table: how many units of each currency equal one unit of a
// single reference currency. Provider caches that table and derives the rate for any pair
// from it (a "cross rate"). It fails closed: a missing, stale or unreachable feed is an
// error, never a guessed rate.
package fx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/shopspring/decimal"
)

// ErrUnavailable means no trustworthy rate can be given right now.
var ErrUnavailable = errors.New("exchange rate unavailable")

// RateScale is the number of decimal places a rate is stored and applied with. The rate that
// is persisted on a transfer is exactly the rate that was used to convert, so history is
// always reproducible.
const RateScale = 12

// Rate says: 1 unit of Base equals Value units of Quote.
type Rate struct {
	Base, Quote string
	Value       decimal.Decimal
	Source      string
	AsOf        time.Time
}

// Feed is one published rate table: 1 unit of Reference = Rates[code] units of code.
type Feed struct {
	Source    string
	Reference string
	AsOf      time.Time
	Rates     map[string]decimal.Decimal
}

// FeedSource fetches the current feed.
type FeedSource interface {
	Fetch(ctx context.Context) (Feed, error)
}

// Recorder persists every distinct feed seen, as an audit trail.
type Recorder interface {
	RecordFeed(ctx context.Context, f Feed) error
}

// Config tunes a Provider.
type Config struct {
	TTL      time.Duration // how long a fetched feed is reused before refetching (default 30s)
	MaxAge   time.Duration // a feed whose AsOf is older than this is refused (default 24h)
	Recorder Recorder      // optional
	Log      *slog.Logger  // optional
	Now      func() time.Time
}

const retryAfterFailure = 5 * time.Second

// Provider is a caching rate provider.
type Provider struct {
	src FeedSource
	cfg Config

	mu         sync.Mutex
	feed       *Feed
	fetchedAt  time.Time
	retryAt    time.Time // after a failed fetch, do not hammer the source before this
	recordedAt time.Time // AsOf of the last feed handed to the recorder
}

// New builds a Provider.
func New(src FeedSource, cfg Config) *Provider {
	if cfg.TTL <= 0 {
		cfg.TTL = 30 * time.Second
	}
	if cfg.MaxAge <= 0 {
		cfg.MaxAge = 24 * time.Hour
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	return &Provider{src: src, cfg: cfg}
}

// Rate returns the rate for converting base into quote.
func (p *Provider) Rate(ctx context.Context, base, quote string) (Rate, error) {
	feed, err := p.current(ctx)
	if err != nil {
		return Rate{}, err
	}
	if age := p.cfg.Now().Sub(feed.AsOf); age > p.cfg.MaxAge {
		return Rate{}, fmt.Errorf("%w: the latest feed is %s old (limit %s)", ErrUnavailable, age.Round(time.Second), p.cfg.MaxAge)
	}
	return CrossRate(feed, base, quote)
}

// Age reports how old the cached feed is, for monitoring. ok is false before the first fetch.
func (p *Provider) Age() (age time.Duration, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.feed == nil {
		return 0, false
	}
	return p.cfg.Now().Sub(p.feed.AsOf), true
}

// current returns the cached feed, refreshing it when the TTL has expired. If the refresh
// fails, the previous feed keeps being served for as long as it is younger than MaxAge.
func (p *Provider) current(ctx context.Context) (Feed, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.cfg.Now()

	if p.feed != nil && now.Sub(p.fetchedAt) < p.cfg.TTL {
		return *p.feed, nil
	}
	if p.feed != nil && now.Before(p.retryAt) {
		return *p.feed, nil // recently failed: serve what we have rather than retry on every request
	}

	f, err := p.src.Fetch(ctx)
	if err != nil {
		p.retryAt = now.Add(retryAfterFailure)
		if p.feed != nil && now.Sub(p.feed.AsOf) <= p.cfg.MaxAge {
			p.cfg.Log.WarnContext(ctx, "rate feed refresh failed; serving the previous feed", "error", err)
			return *p.feed, nil
		}
		return Feed{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	p.feed, p.fetchedAt, p.retryAt = &f, now, time.Time{}

	if p.cfg.Recorder != nil && !f.AsOf.Equal(p.recordedAt) {
		if err := p.cfg.Recorder.RecordFeed(ctx, f); err != nil {
			// The audit copy is best effort; the rate itself is stored on each transfer.
			p.cfg.Log.ErrorContext(ctx, "recording rate feed failed", "error", err)
		} else {
			p.recordedAt = f.AsOf
		}
	}
	return f, nil
}

// CrossRate derives the base->quote rate from a feed: quote/base, both against the reference.
func CrossRate(f Feed, base, quote string) (Rate, error) {
	b, okB := f.lookup(base)
	q, okQ := f.lookup(quote)
	if !okB || !okQ {
		missing := base
		if okB {
			missing = quote
		}
		return Rate{}, fmt.Errorf("%w: the feed has no rate for %s", ErrUnavailable, missing)
	}
	v := q.DivRound(b, RateScale+12).Round(RateScale)
	if !v.IsPositive() {
		return Rate{}, fmt.Errorf("%w: %s to %s rounds to zero", ErrUnavailable, base, quote)
	}
	return Rate{Base: base, Quote: quote, Value: v, Source: f.Source, AsOf: f.AsOf}, nil
}

func (f Feed) lookup(code string) (decimal.Decimal, bool) {
	if code == f.Reference {
		return decimal.NewFromInt(1), true
	}
	v, ok := f.Rates[code]
	if !ok || !v.IsPositive() {
		return decimal.Decimal{}, false
	}
	return v, true
}

// Unavailable is the Provider used when no rate source is configured.
type Unavailable struct{}

// Rate always fails with ErrUnavailable.
func (Unavailable) Rate(context.Context, string, string) (Rate, error) {
	return Rate{}, fmt.Errorf("%w: no rate source is configured", ErrUnavailable)
}
