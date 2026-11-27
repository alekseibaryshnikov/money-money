package fx

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func testFeed(asOf time.Time) Feed {
	d := decimal.RequireFromString
	return Feed{
		Source: "test-bank", Reference: "EUR", AsOf: asOf,
		Rates: map[string]decimal.Decimal{"USD": d("1.0870"), "GBP": d("0.8450"), "JPY": d("163.2"), "KWD": d("0.3345")},
	}
}

// Expected values computed independently with Python's decimal module (half-even, 12 dp).
func TestCrossRate(t *testing.T) {
	f := testFeed(time.Now())
	cases := []struct{ base, quote, want string }{
		{"USD", "EUR", "0.919963201472"},
		{"EUR", "USD", "1.087"},
		{"USD", "JPY", "150.137994480221"},
		{"USD", "KWD", "0.307727690892"},
		{"KWD", "JPY", "487.892376681614"},
		{"JPY", "USD", "0.006660539216"},
		{"EUR", "GBP", "0.845"},
	}
	for _, c := range cases {
		r, err := CrossRate(f, c.base, c.quote)
		if err != nil {
			t.Fatalf("%s/%s: %v", c.base, c.quote, err)
		}
		if !r.Value.Equal(decimal.RequireFromString(c.want)) {
			t.Errorf("%s/%s = %s, want %s", c.base, c.quote, r.Value, c.want)
		}
		if r.Base != c.base || r.Quote != c.quote || r.Source != "test-bank" || !r.AsOf.Equal(f.AsOf) {
			t.Errorf("%s/%s metadata: %+v", c.base, c.quote, r)
		}
	}
	if _, err := CrossRate(f, "USD", "CHF"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("unknown quote: %v", err)
	}
	if _, err := CrossRate(f, "CHF", "USD"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("unknown base: %v", err)
	}
}

// fakeSource is a FeedSource with a switchable error and a call counter.
type fakeSource struct {
	mu    sync.Mutex
	feed  Feed
	err   error
	calls atomic.Int64
	delay time.Duration
}

func (s *fakeSource) Fetch(ctx context.Context) (Feed, error) {
	s.calls.Add(1)
	if s.delay > 0 {
		time.Sleep(s.delay)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.feed, s.err
}

func (s *fakeSource) set(f Feed, err error) {
	s.mu.Lock()
	s.feed, s.err = f, err
	s.mu.Unlock()
}

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

type recorder struct {
	mu    sync.Mutex
	feeds []Feed
	err   error
}

func (r *recorder) RecordFeed(_ context.Context, f Feed) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	r.feeds = append(r.feeds, f)
	return nil
}

func TestProviderCachesForTTL(t *testing.T) {
	clk := &clock{now: time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)}
	src := &fakeSource{feed: testFeed(clk.now)}
	p := New(src, Config{TTL: time.Minute, Now: clk.Now})
	ctx := context.Background()

	for i := 0; i < 5; i++ {
		if _, err := p.Rate(ctx, "USD", "EUR"); err != nil {
			t.Fatal(err)
		}
	}
	if n := src.calls.Load(); n != 1 {
		t.Fatalf("fetched %d times within the TTL, want 1", n)
	}
	clk.advance(61 * time.Second)
	if _, err := p.Rate(ctx, "USD", "EUR"); err != nil {
		t.Fatal(err)
	}
	if n := src.calls.Load(); n != 2 {
		t.Fatalf("fetched %d times after the TTL, want 2", n)
	}
}

func TestProviderRefusesStaleFeed(t *testing.T) {
	clk := &clock{now: time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)}
	src := &fakeSource{feed: testFeed(clk.now.Add(-25 * time.Hour))} // published yesterday-ish
	p := New(src, Config{MaxAge: 24 * time.Hour, Now: clk.Now})

	if _, err := p.Rate(context.Background(), "USD", "EUR"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("stale feed accepted: %v", err)
	}
}

func TestProviderFirstFetchFails(t *testing.T) {
	src := &fakeSource{err: errors.New("connection refused")}
	p := New(src, Config{})
	if _, err := p.Rate(context.Background(), "USD", "EUR"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
}

func TestProviderServesLastGoodFeedDuringOutage(t *testing.T) {
	clk := &clock{now: time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)}
	src := &fakeSource{feed: testFeed(clk.now)}
	p := New(src, Config{TTL: time.Minute, MaxAge: time.Hour, Now: clk.Now})
	ctx := context.Background()
	if _, err := p.Rate(ctx, "USD", "EUR"); err != nil {
		t.Fatal(err)
	}

	src.set(Feed{}, errors.New("bank down"))
	clk.advance(2 * time.Minute) // TTL expired, refresh fails
	if _, err := p.Rate(ctx, "USD", "EUR"); err != nil {
		t.Fatalf("a feed younger than MaxAge must keep being served during an outage: %v", err)
	}
	calls := src.calls.Load()
	for i := 0; i < 10; i++ { // within the retry window: no hammering of the failing source
		_, _ = p.Rate(ctx, "USD", "EUR")
	}
	if src.calls.Load() != calls {
		t.Errorf("source called %d more times during the retry window", src.calls.Load()-calls)
	}

	clk.advance(time.Hour) // now the last good feed is older than MaxAge
	if _, err := p.Rate(ctx, "USD", "EUR"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("feed older than MaxAge served: %v", err)
	}

	src.set(testFeed(clk.Now()), nil) // bank recovers
	clk.advance(10 * time.Second)     // past the retry window
	if _, err := p.Rate(ctx, "USD", "EUR"); err != nil {
		t.Fatalf("after recovery: %v", err)
	}
}

func TestProviderRecordsEachDistinctFeedOnce(t *testing.T) {
	clk := &clock{now: time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)}
	asOf := clk.now
	src := &fakeSource{feed: testFeed(asOf)}
	rec := &recorder{}
	p := New(src, Config{TTL: time.Second, Recorder: rec, Now: clk.Now})
	ctx := context.Background()

	for i := 0; i < 3; i++ { // three refreshes of the same publication
		_, _ = p.Rate(ctx, "USD", "EUR")
		clk.advance(2 * time.Second)
	}
	src.set(testFeed(asOf.Add(time.Hour)), nil) // a new publication
	_, _ = p.Rate(ctx, "USD", "EUR")

	if len(rec.feeds) != 2 {
		t.Fatalf("recorded %d feeds, want 2 (one per distinct publication)", len(rec.feeds))
	}
}

func TestProviderRecorderFailureDoesNotFailRates(t *testing.T) {
	src := &fakeSource{feed: testFeed(time.Now())}
	p := New(src, Config{Recorder: &recorder{err: errors.New("db down")}})
	if _, err := p.Rate(context.Background(), "USD", "EUR"); err != nil {
		t.Fatalf("audit failure must not block conversions: %v", err)
	}
}

func TestProviderColdCacheStampedeFetchesOnce(t *testing.T) {
	src := &fakeSource{feed: testFeed(time.Now()), delay: 50 * time.Millisecond}
	p := New(src, Config{TTL: time.Minute})
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := p.Rate(context.Background(), "USD", "JPY"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n := src.calls.Load(); n != 1 {
		t.Fatalf("50 concurrent cold lookups fetched %d times, want 1", n)
	}
}

func TestAge(t *testing.T) {
	clk := &clock{now: time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)}
	p := New(&fakeSource{feed: testFeed(clk.now.Add(-time.Hour))}, Config{Now: clk.Now})
	if _, ok := p.Age(); ok {
		t.Fatal("age reported before the first fetch")
	}
	_, _ = p.Rate(context.Background(), "USD", "EUR")
	if age, ok := p.Age(); !ok || age != time.Hour {
		t.Fatalf("age = %v, %v", age, ok)
	}
}

func TestUnavailable(t *testing.T) {
	if _, err := (Unavailable{}).Rate(context.Background(), "USD", "EUR"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}
