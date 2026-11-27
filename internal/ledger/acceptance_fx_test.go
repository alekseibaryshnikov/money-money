package ledger_test

// Phase 4 acceptance: automatic currency conversion. Expected amounts were computed
// independently with Python's decimal module (half-even rounding, rates at 12 dp).

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/alekseibaryshnikov/money-money/internal/account"
	"github.com/alekseibaryshnikov/money-money/internal/fx"
	"github.com/alekseibaryshnikov/money-money/internal/ledger"
	"github.com/alekseibaryshnikov/money-money/internal/money"
	"github.com/alekseibaryshnikov/money-money/internal/testutil"
)

func (f *fixture) depositIn(id uuid.UUID, amount, currency string) {
	f.t.Helper()
	_, err := f.ledger.Deposit(context.Background(), ledger.FundingInput{Account: id, Amount: amount, Currency: currency, IdempotencyKey: key()})
	if err != nil {
		f.t.Fatalf("deposit %s %s: %v", amount, currency, err)
	}
}

func (f *fixture) send(from, to uuid.UUID, amount, currency, k string) (ledger.Result, error) {
	return f.ledger.Transfer(context.Background(), ledger.TransferInput{Source: from, Dest: to, Amount: amount, Currency: currency, IdempotencyKey: k})
}

// systemBalance sums the entries of a per-currency system account.
func (f *fixture) systemBalance(kind, currency string) int64 {
	f.t.Helper()
	var n int64
	err := f.pool.QueryRow(context.Background(), `
		SELECT COALESCE(SUM(e.amount), 0) FROM entries e JOIN accounts a ON a.id = e.account_id
		WHERE a.kind = $1 AND a.currency = $2`, kind, currency).Scan(&n)
	if err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *fixture) enableAll() {
	for _, c := range []string{"EUR", "GBP", "JPY", "KWD"} {
		f.enable(c)
	}
}

// John (USD) sends 100.00 USD to Sara (EUR): the requirements' own example.
func TestJohnSendsUSDToSaraInEUR(t *testing.T) {
	f := newFixture(t)
	f.enableAll()
	john, sara := f.open("USD"), f.open("EUR")
	f.depositIn(john, "500.00", "USD")

	res, err := f.send(john, sara, "100.00", "USD", key())
	if err != nil {
		t.Fatal(err)
	}
	tr := res.Transfer
	if tr.Source.Amount.String() != "100.00" || tr.Source.Amount.Currency.Code != "USD" {
		t.Errorf("source leg %+v", tr.Source)
	}
	if tr.Destination.Amount.String() != "92.00" || tr.Destination.Amount.Currency.Code != "EUR" {
		t.Errorf("destination leg %s %s, want 92.00 EUR", tr.Destination.Amount, tr.Destination.Amount.Currency.Code)
	}
	if tr.FX == nil || tr.FX.Rate.String() != "0.919963201472" || tr.FX.Base != "USD" || tr.FX.Quote != "EUR" || tr.FX.Source != "fake-bank" {
		t.Fatalf("fx info %+v", tr.FX)
	}

	if f.balance(john) != 40000 || f.balance(sara) != 9200 {
		t.Errorf("john=%d sara=%d, want 40000 / 9200", f.balance(john), f.balance(sara))
	}
	// The FX desk now holds +100 USD and owes 92 EUR: the position a real bank would hedge.
	if got := f.systemBalance("system_fx", "USD"); got != 10000 {
		t.Errorf("fx/USD = %d, want +10000", got)
	}
	if got := f.systemBalance("system_fx", "EUR"); got != -9200 {
		t.Errorf("fx/EUR = %d, want -9200", got)
	}

	// The transfer row carries the exact rate that was applied, so history is reproducible.
	var rate, source string
	var destAmount int64
	err = f.pool.QueryRow(context.Background(),
		`SELECT fx_rate::text, fx_rate_source, dest_amount FROM transfers WHERE id = $1`, tr.ID).Scan(&rate, &source, &destAmount)
	if err != nil || rate != "0.919963201472" || source != "fake-bank" || destAmount != 9200 {
		t.Errorf("stored transfer: rate=%s source=%s dest=%d err=%v", rate, source, destAmount, err)
	}
	if n := testutil.Count(t, f.pool, `SELECT count(*) FROM entries WHERE transfer_id = $1`, tr.ID); n != 4 {
		t.Errorf("%d entries, want 4", n)
	}
	testutil.AssertLedgerConsistent(t, f.pool)
}

func TestConversionAcrossMinorUnitExponents(t *testing.T) {
	f := newFixture(t)
	f.enableAll()
	usd := f.open("USD")
	f.depositIn(usd, "1000.00", "USD")
	kwd := f.open("KWD")
	f.depositIn(kwd, "1.000", "KWD")

	cases := []struct {
		name               string
		from, to           uuid.UUID
		amount, currency   string
		wantDest, wantCode string
	}{
		{"to zero-decimal JPY", usd, f.open("JPY"), "10.00", "USD", "1501", "JPY"},
		{"to three-decimal KWD", usd, f.open("KWD"), "10.00", "USD", "3.077", "KWD"},
		{"to GBP", usd, f.open("GBP"), "10.00", "USD", "7.77", "GBP"},
		{"from three-decimal KWD to USD", kwd, f.open("USD"), "0.500", "KWD", "1.62", "USD"},
	}
	for _, c := range cases {
		res, err := f.send(c.from, c.to, c.amount, c.currency, key())
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		d := res.Transfer.Destination.Amount
		if d.String() != c.wantDest || d.Currency.Code != c.wantCode {
			t.Errorf("%s: got %s %s, want %s %s", c.name, d, d.Currency.Code, c.wantDest, c.wantCode)
		}
	}
	testutil.AssertLedgerConsistent(t, f.pool)
}

func TestDustIsRefused(t *testing.T) {
	f := newFixture(t)
	f.enableAll()
	kwd, jpy := f.open("KWD"), f.open("JPY")
	f.depositIn(kwd, "1.000", "KWD")

	// 0.001 KWD is worth 0.49 JPY: nothing to credit. Refuse rather than make money vanish.
	if _, err := f.send(kwd, jpy, "0.001", "KWD", key()); !errors.Is(err, ledger.ErrAmountTooSmall) {
		t.Fatalf("err = %v, want ErrAmountTooSmall", err)
	}
	if _, err := f.send(kwd, jpy, "0.002", "KWD", key()); err != nil { // 0.98 JPY rounds to 1
		t.Fatalf("0.002 KWD: %v", err)
	}
	testutil.AssertLedgerConsistent(t, f.pool)
}

func TestRateOutageAndStalenessFailClosed(t *testing.T) {
	f := newFixture(t)
	f.enableAll()
	john, sara := f.open("USD"), f.open("EUR")
	f.depositIn(john, "100.00", "USD")
	k := key()

	f.rates.Outage()
	if _, err := f.send(john, sara, "10.00", "USD", k); !errors.Is(err, fx.ErrUnavailable) {
		t.Fatalf("outage: %v", err)
	}
	// same-currency transfers do not need a rate and keep working during the outage
	if _, err := f.send(john, f.open("USD"), "1.00", "USD", key()); err != nil {
		t.Fatalf("same-currency during outage: %v", err)
	}
	f.rates.Restore()

	f.rates.MakeStale(25 * time.Hour)
	if _, err := f.send(john, sara, "10.00", "USD", k); !errors.Is(err, fx.ErrUnavailable) {
		t.Fatalf("stale rate: %v", err)
	}
	f.rates.MakeStale(-25 * time.Hour)

	// Nothing was recorded for the failed attempts, so the same key now does the work.
	res, err := f.send(john, sara, "10.00", "USD", k)
	if err != nil || res.Replayed {
		t.Fatalf("retry after outage: replayed=%v err=%v", res.Replayed, err)
	}
	if f.balance(sara) != 920 {
		t.Errorf("sara = %d, want 920", f.balance(sara))
	}
	testutil.AssertLedgerConsistent(t, f.pool)
}

// A replay returns the original conversion and does not even ask for a rate.
func TestReplayKeepsOriginalRateWithoutRefetching(t *testing.T) {
	f := newFixture(t)
	f.enableAll()
	john, sara := f.open("USD"), f.open("EUR")
	f.depositIn(john, "100.00", "USD")
	k := key()

	first, err := f.send(john, sara, "10.00", "USD", k)
	if err != nil {
		t.Fatal(err)
	}
	calls := f.rates.Calls.Load()
	f.rates.SetRate("USD", "2.0") // the market moves a lot

	again, err := f.send(john, sara, "10.00", "USD", k)
	if err != nil || !again.Replayed {
		t.Fatalf("replay: %+v %v", again, err)
	}
	if f.rates.Calls.Load() != calls {
		t.Errorf("replay fetched a rate %d time(s)", f.rates.Calls.Load()-calls)
	}
	if !again.Transfer.FX.Rate.Equal(first.Transfer.FX.Rate) || again.Transfer.Destination.Amount != first.Transfer.Destination.Amount {
		t.Errorf("replay changed the conversion: %v -> %v", first.Transfer.Destination.Amount, again.Transfer.Destination.Amount)
	}
	if f.balance(sara) != 920 {
		t.Errorf("sara = %d: money moved twice", f.balance(sara))
	}
}

func TestSameKeyConcurrentCrossCurrency(t *testing.T) {
	f := newFixture(t)
	f.enableAll()
	john, sara := f.open("USD"), f.open("EUR")
	f.depositIn(john, "100.00", "USD")
	k := key()

	var wg sync.WaitGroup
	ids := make([]uuid.UUID, 30)
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := f.send(john, sara, "10.00", "USD", k)
			if err != nil {
				t.Errorf("%v", err)
				return
			}
			ids[i] = res.Transfer.ID
		}()
	}
	wg.Wait()
	for _, id := range ids {
		if id != ids[0] {
			t.Fatalf("callers saw different transfers")
		}
	}
	if f.balance(john) != 9000 || f.balance(sara) != 920 {
		t.Errorf("john=%d sara=%d", f.balance(john), f.balance(sara))
	}
	testutil.AssertLedgerConsistent(t, f.pool)
}

// Many concurrent transfers between accounts in five currencies (0, 2 and 3 decimals).
// Every currency must still sum to zero across the whole ledger.
func TestConcurrentMultiCurrencyTransfers(t *testing.T) {
	f := newFixture(t)
	f.enableAll()
	type acct struct {
		id  uuid.UUID
		cur string
	}
	funding := map[string]string{"USD": "1000.00", "EUR": "1000.00", "GBP": "1000.00", "JPY": "150000", "KWD": "300.000"}
	var accts []acct
	for c, amt := range funding {
		for i := 0; i < 3; i++ {
			id := f.open(c)
			f.depositIn(id, amt, c)
			accts = append(accts, acct{id, c})
		}
	}
	amountIn := func(r *rand.Rand, cur string) string {
		switch cur {
		case "JPY":
			return fmt.Sprintf("%d", 1+r.IntN(20000))
		case "KWD":
			v := 1 + r.IntN(40000)
			return fmt.Sprintf("%d.%03d", v/1000, v%1000)
		}
		v := 1 + r.IntN(15000)
		return fmt.Sprintf("%d.%02d", v/100, v%100)
	}

	seed := uint64(rand.Int64())
	t.Logf("seed %d", seed)
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < 16; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				r := rand.New(rand.NewPCG(seed, uint64(i)))
				a := accts[r.IntN(len(accts))]
				b := accts[r.IntN(len(accts))]
				if a.id == b.id {
					continue
				}
				_, err := f.send(a.id, b.id, amountIn(r, a.cur), a.cur, key())
				var rej *ledger.Rejection
				if err != nil && !errors.As(err, &rej) && !errors.Is(err, ledger.ErrAmountTooSmall) {
					t.Errorf("transfer %d: %v", i, err)
				}
			}
		}()
	}
	for i := 0; i < 400; i++ {
		jobs <- i
	}
	close(jobs)
	wg.Wait()

	if n := testutil.Count(t, f.pool, `SELECT count(*) FROM transfers WHERE fx_rate IS NOT NULL`); n == 0 {
		t.Error("no cross-currency transfer happened")
	}
	testutil.AssertLedgerConsistent(t, f.pool)
}

func TestQuoteAndRate(t *testing.T) {
	f := newFixture(t)
	f.enableAll()
	ctx := context.Background()

	q, err := f.ledger.Quote(ctx, "USD", "EUR", "100.00")
	if err != nil || q.Dest.String() != "92.00" || q.Rate.String() != "0.919963201472" {
		t.Fatalf("quote %+v %v", q, err)
	}
	if q, err := f.ledger.Quote(ctx, "USD", "USD", "5.00"); err != nil || q.Dest.String() != "5.00" || !q.Rate.Equal(q.Rate.Truncate(0)) {
		t.Fatalf("identity quote %+v %v", q, err)
	}
	if _, err := f.ledger.Quote(ctx, "KWD", "JPY", "0.001"); !errors.Is(err, ledger.ErrAmountTooSmall) {
		t.Errorf("dust quote: %v", err)
	}
	if _, err := f.ledger.Quote(ctx, "USD", "EUR", "0"); !errors.Is(err, money.ErrInvalidAmount) {
		t.Errorf("zero quote: %v", err)
	}
	if r, err := f.ledger.Rate(ctx, "EUR", "USD"); err != nil || r.Value.String() != "1.087" {
		t.Fatalf("rate %+v %v", r, err)
	}

	// a currency that exists but is not enabled is refused before any rate lookup
	if _, err := f.pool.Exec(ctx, `UPDATE currencies SET enabled = false WHERE code = 'GBP'`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ledger.Rate(ctx, "USD", "GBP"); !errors.Is(err, account.ErrUnsupportedCurrency) {
		t.Errorf("disabled currency rate: %v", err)
	}
	if _, err := f.ledger.Quote(ctx, "GBP", "USD", "1.00"); !errors.Is(err, account.ErrUnsupportedCurrency) {
		t.Errorf("disabled currency quote: %v", err)
	}

	f.rates.Outage()
	if _, err := f.ledger.Quote(ctx, "USD", "EUR", "1.00"); !errors.Is(err, fx.ErrUnavailable) {
		t.Errorf("quote during outage: %v", err)
	}
}
