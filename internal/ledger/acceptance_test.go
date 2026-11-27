package ledger_test

// Acceptance tests for the ledger engine (docs/05-implementation-plan.md, phase 3).
// They run against a real PostgreSQL and use many goroutines, because concurrency is the
// point: a ledger that is only correct one request at a time is not correct.

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alekseibaryshnikov/money-money/internal/account"
	"github.com/alekseibaryshnikov/money-money/internal/idempotency"
	"github.com/alekseibaryshnikov/money-money/internal/ledger"
	"github.com/alekseibaryshnikov/money-money/internal/store/postgres"
	"github.com/alekseibaryshnikov/money-money/internal/testutil"
	"github.com/alekseibaryshnikov/money-money/migrations"
)

type fixture struct {
	t        *testing.T
	pool     *pgxpool.Pool
	accounts *account.Service
	ledger   *ledger.Service
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool := testutil.NewDatabase(t)
	db := &postgres.DB{Pool: pool}
	if err := db.Migrate(context.Background(), migrations.FS); err != nil {
		t.Fatal(err)
	}
	return &fixture{
		t:        t,
		pool:     pool,
		accounts: account.NewService(db.Accounts()),
		ledger:   ledger.NewService(db.Ledger(), db.Accounts()),
	}
}

func (f *fixture) open(currency string) uuid.UUID {
	f.t.Helper()
	a, err := f.accounts.Create(context.Background(), account.CreateParams{Currency: currency})
	if err != nil {
		f.t.Fatal(err)
	}
	return a.ID
}

func (f *fixture) enable(code string) {
	f.t.Helper()
	if _, err := f.pool.Exec(context.Background(), `UPDATE currencies SET enabled = true WHERE code = $1`, code); err != nil {
		f.t.Fatal(err)
	}
}

func key() string { return uuid.NewString() }

func (f *fixture) deposit(id uuid.UUID, amount string) {
	f.t.Helper()
	_, err := f.ledger.Deposit(context.Background(), ledger.FundingInput{Account: id, Amount: amount, Currency: "USD", IdempotencyKey: key()})
	if err != nil {
		f.t.Fatalf("deposit %s: %v", amount, err)
	}
}

func (f *fixture) transfer(from, to uuid.UUID, amount, idemKey string) (ledger.Result, error) {
	return f.ledger.Transfer(context.Background(), ledger.TransferInput{
		Source: from, Dest: to, Amount: amount, Currency: "USD", IdempotencyKey: idemKey,
	})
}

func (f *fixture) balance(id uuid.UUID) int64 {
	f.t.Helper()
	a, err := f.accounts.Get(context.Background(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	return a.Balance.Minor
}

func isInsufficient(err error) bool {
	var rej *ledger.Rejection
	return errors.As(err, &rej) && rej.Kind == ledger.RejectInsufficientFunds
}

// 1. Many concurrent random transfers across few accounts: nothing is lost, created or negative.
func TestConcurrentRandomTransfersKeepLedgerConsistent(t *testing.T) {
	f := newFixture(t)
	const (
		nAccounts  = 20
		nTransfers = 1000
		workers    = 32
		funding    = int64(100000) // 1000.00 each
	)
	ids := make([]uuid.UUID, nAccounts)
	for i := range ids {
		ids[i] = f.open("USD")
		f.deposit(ids[i], "1000.00")
	}

	seed := uint64(rand.Int64())
	t.Logf("seed %d", seed)
	var (
		ok, rejected, failed atomic.Int64
		jobs                 = make(chan int)
		wg                   sync.WaitGroup
	)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				r := rand.New(rand.NewPCG(seed, uint64(i)))
				from := r.IntN(nAccounts)
				to := (from + 1 + r.IntN(nAccounts-1)) % nAccounts
				cents := 1 + r.IntN(30000) // up to 300.00: some will be refused for lack of funds
				_, err := f.transfer(ids[from], ids[to], fmt.Sprintf("%d.%02d", cents/100, cents%100), key())
				switch {
				case err == nil:
					ok.Add(1)
				case isInsufficient(err):
					rejected.Add(1)
				default:
					failed.Add(1)
					t.Errorf("transfer %d failed with an error that must never reach a client: %v", i, err)
				}
			}
		}()
	}
	for i := 0; i < nTransfers; i++ {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	t.Logf("ok=%d rejected(insufficient funds)=%d", ok.Load(), rejected.Load())

	if failed.Load() != 0 {
		t.FailNow()
	}
	if ok.Load() == 0 || rejected.Load() == 0 {
		t.Errorf("test is not exercising both outcomes: ok=%d rejected=%d", ok.Load(), rejected.Load())
	}

	var total int64
	for _, id := range ids {
		total += f.balance(id)
	}
	if total != nAccounts*funding {
		t.Errorf("money not conserved: total %d, want %d", total, nAccounts*funding)
	}
	if n := testutil.Count(t, f.pool, `SELECT count(*) FROM transfers WHERE type = 'transfer'`); int64(n) != ok.Load() {
		t.Errorf("%d transfer rows for %d successful requests", n, ok.Load())
	}
	testutil.AssertLedgerConsistent(t, f.pool)
}

// 2. The same request sent 100 times at once moves money exactly once.
func TestSameKeyConcurrentMovesMoneyOnce(t *testing.T) {
	f := newFixture(t)
	a, b := f.open("USD"), f.open("USD")
	f.deposit(a, "500.00")

	const n = 100
	k := key()
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		ids      = map[uuid.UUID]int{}
		replayed atomic.Int64
	)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := f.transfer(a, b, "100.00", k)
			if err != nil {
				t.Errorf("request failed: %v", err)
				return
			}
			if res.Replayed {
				replayed.Add(1)
			}
			mu.Lock()
			ids[res.Transfer.ID]++
			mu.Unlock()
		}()
	}
	wg.Wait()

	if len(ids) != 1 {
		t.Fatalf("callers saw %d different transfers: %v", len(ids), ids)
	}
	if replayed.Load() != n-1 {
		t.Errorf("replayed = %d, want %d (exactly one request does the work)", replayed.Load(), n-1)
	}
	if got := testutil.Count(t, f.pool, `SELECT count(*) FROM transfers WHERE type = 'transfer'`); got != 1 {
		t.Errorf("%d transfers created, want 1", got)
	}
	if f.balance(a) != 40000 || f.balance(b) != 10000 {
		t.Errorf("balances a=%d b=%d, want 40000 / 10000", f.balance(a), f.balance(b))
	}
	testutil.AssertLedgerConsistent(t, f.pool)
}

// 3. A key identifies one request: reusing it for anything else is refused.
func TestKeyReuseWithDifferentRequestIsRefused(t *testing.T) {
	f := newFixture(t)
	a, b, c := f.open("USD"), f.open("USD"), f.open("USD")
	f.deposit(a, "500.00")
	k := key()
	if _, err := f.transfer(a, b, "10.00", k); err != nil {
		t.Fatal(err)
	}

	for name, call := range map[string]func() error{
		"other amount":      func() error { _, err := f.transfer(a, b, "10.01", k); return err },
		"other destination": func() error { _, err := f.transfer(a, c, "10.00", k); return err },
		"other source":      func() error { _, err := f.transfer(b, a, "10.00", k); return err },
		"as a deposit": func() error {
			_, err := f.ledger.Deposit(context.Background(), ledger.FundingInput{Account: a, Amount: "10.00", Currency: "USD", IdempotencyKey: k})
			return err
		},
		"other description": func() error {
			d := "different"
			_, err := f.ledger.Transfer(context.Background(), ledger.TransferInput{Source: a, Dest: b, Amount: "10.00", Currency: "USD", Description: &d, IdempotencyKey: k})
			return err
		},
	} {
		if err := call(); !errors.Is(err, idempotency.ErrKeyReused) {
			t.Errorf("%s: err = %v, want ErrKeyReused", name, err)
		}
	}
	// "10.0" and "10.00" are the same request
	if res, err := f.transfer(a, b, "10.0", k); err != nil || !res.Replayed {
		t.Errorf("equivalent amount spelling: res=%+v err=%v", res, err)
	}
	if got := testutil.Count(t, f.pool, `SELECT count(*) FROM transfers WHERE type = 'transfer'`); got != 1 {
		t.Errorf("%d transfers, want 1", got)
	}
}

// 4. Opposite-direction transfers between the same two accounts are the classic deadlock.
func TestOppositeDirectionTransfersNeverFail(t *testing.T) {
	f := newFixture(t)
	a, b := f.open("USD"), f.open("USD")
	f.deposit(a, "10000.00")
	f.deposit(b, "10000.00")

	const perDirection = 150
	var wg sync.WaitGroup
	for dir := 0; dir < 2; dir++ {
		from, to := a, b
		if dir == 1 {
			from, to = b, a
		}
		for w := 0; w < 4; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < perDirection/4+1; i++ {
					if _, err := f.transfer(from, to, "1.00", key()); err != nil {
						t.Errorf("transfer failed: %v", err)
						return
					}
				}
			}()
		}
	}
	wg.Wait()

	if f.balance(a) != f.balance(b) || f.balance(a)+f.balance(b) != 2000000 {
		t.Errorf("a=%d b=%d: equal opposite flows must cancel", f.balance(a), f.balance(b))
	}
	testutil.AssertLedgerConsistent(t, f.pool)
}

// 6. When funds cover only some of the concurrent requests, exactly that many succeed.
func TestInsufficientFundsUnderConcurrency(t *testing.T) {
	f := newFixture(t)
	a, b := f.open("USD"), f.open("USD")
	f.deposit(a, "1000.00")

	const n = 50 // 50 x 100.00 against a balance of 1000.00
	var ok, rejected atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.transfer(a, b, "100.00", key())
			switch {
			case err == nil:
				ok.Add(1)
			case isInsufficient(err):
				rejected.Add(1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()

	if ok.Load() != 10 || rejected.Load() != n-10 {
		t.Errorf("ok=%d rejected=%d, want 10 / %d", ok.Load(), rejected.Load(), n-10)
	}
	if f.balance(a) != 0 || f.balance(b) != 100000 {
		t.Errorf("a=%d b=%d, want 0 / 100000", f.balance(a), f.balance(b))
	}
	testutil.AssertLedgerConsistent(t, f.pool)
}

// Concurrent withdrawals and deposits on one account (the external account is shared by all).
func TestConcurrentFundingOperations(t *testing.T) {
	f := newFixture(t)
	a := f.open("USD")
	f.deposit(a, "100.00")

	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			f.deposit(a, "5.00")
		}()
		go func() {
			defer wg.Done()
			_, err := f.ledger.Withdraw(context.Background(), ledger.FundingInput{Account: a, Amount: "5.00", Currency: "USD", IdempotencyKey: key()})
			if err != nil && !isInsufficient(err) {
				t.Errorf("withdraw: %v", err)
			}
		}()
	}
	wg.Wait()
	testutil.AssertLedgerConsistent(t, f.pool)
}

// A refusal is remembered: same key, same answer, even if the balance has changed since.
func TestRejectionIsReplayedForTheSameKey(t *testing.T) {
	f := newFixture(t)
	a, b := f.open("USD"), f.open("USD")
	k := key()

	_, err := f.transfer(a, b, "50.00", k)
	if !isInsufficient(err) {
		t.Fatalf("first attempt: %v", err)
	}
	f.deposit(a, "500.00")

	_, err = f.transfer(a, b, "50.00", k)
	if !isInsufficient(err) {
		t.Fatalf("same key after funding must replay the refusal, got %v", err)
	}
	if got := testutil.Count(t, f.pool, `SELECT count(*) FROM transfers WHERE type = 'transfer'`); got != 0 {
		t.Fatalf("a refused request created %d transfers", got)
	}
	if _, err := f.transfer(a, b, "50.00", key()); err != nil { // a new key is a new request
		t.Fatalf("new key: %v", err)
	}
}

func TestRejectionsForInactiveAndMissingAccounts(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a, b := f.open("USD"), f.open("USD")
	f.deposit(a, "100.00")

	freeze := func(id uuid.UUID) {
		st := account.StatusFrozen
		if _, err := f.accounts.Update(ctx, id, 1, account.Patch{Status: &st}); err != nil {
			t.Fatal(err)
		}
	}
	freeze(b)

	var rej *ledger.Rejection
	if _, err := f.transfer(a, b, "1.00", key()); !errors.As(err, &rej) || rej.Kind != ledger.RejectAccountNotActive {
		t.Errorf("frozen destination: %v", err)
	}
	if _, err := f.transfer(b, a, "1.00", key()); !errors.As(err, &rej) || rej.Kind != ledger.RejectAccountNotActive {
		t.Errorf("frozen source: %v", err)
	}
	_, err := f.ledger.Deposit(ctx, ledger.FundingInput{Account: b, Amount: "1.00", Currency: "USD", IdempotencyKey: key()})
	if !errors.As(err, &rej) || rej.Kind != ledger.RejectAccountNotActive {
		t.Errorf("deposit to frozen: %v", err)
	}

	if _, err := f.transfer(a, uuid.New(), "1.00", key()); !errors.Is(err, account.ErrNotFound) {
		t.Errorf("unknown destination: %v", err)
	}
	if _, err := f.transfer(uuid.New(), a, "1.00", key()); !errors.Is(err, account.ErrNotFound) {
		t.Errorf("unknown source: %v", err)
	}

	// system accounts are not reachable through the public operations
	var sys uuid.UUID
	if err := f.pool.QueryRow(ctx, `SELECT id FROM accounts WHERE kind = 'system_external' AND currency = 'USD'`).Scan(&sys); err != nil {
		t.Fatal(err)
	}
	if _, err := f.transfer(sys, a, "1.00", key()); !errors.Is(err, account.ErrNotFound) {
		t.Errorf("system account as source must look like a missing account: %v", err)
	}
	if got := f.balance(a); got != 10000 {
		t.Errorf("balance changed to %d by refused requests", got)
	}
	testutil.AssertLedgerConsistent(t, f.pool)
}

func TestValidationErrors(t *testing.T) {
	f := newFixture(t)
	f.enable("EUR")
	usdA, usdB, eurA := f.open("USD"), f.open("USD"), f.open("EUR")
	f.deposit(usdA, "100.00")
	ctx := context.Background()

	for name, in := range map[string]ledger.TransferInput{
		"zero":             {Source: usdA, Dest: usdB, Amount: "0.00", Currency: "USD"},
		"negative":         {Source: usdA, Dest: usdB, Amount: "-1.00", Currency: "USD"},
		"too many decimal": {Source: usdA, Dest: usdB, Amount: "1.001", Currency: "USD"},
		"not a number":     {Source: usdA, Dest: usdB, Amount: "abc", Currency: "USD"},
		"exponent":         {Source: usdA, Dest: usdB, Amount: "1e2", Currency: "USD"},
		"overflow":         {Source: usdA, Dest: usdB, Amount: "99999999999999999999.00", Currency: "USD"},
	} {
		in.IdempotencyKey = key()
		if _, err := f.ledger.Transfer(ctx, in); err == nil || errors.Is(err, account.ErrNotFound) {
			t.Errorf("%s: err = %v, want an invalid-amount error", name, err)
		}
	}

	in := ledger.TransferInput{Source: usdA, Dest: usdB, Amount: "1.00", Currency: "USD"}
	if _, err := f.ledger.Transfer(ctx, in); err == nil { // no key
		t.Error("missing idempotency key accepted")
	}
	in.IdempotencyKey = key()
	in.Dest = usdA
	if _, err := f.ledger.Transfer(ctx, in); !errors.Is(err, ledger.ErrSameAccount) {
		t.Errorf("same account: %v", err)
	}
	in.Dest, in.Currency = usdB, "XXX"
	if _, err := f.ledger.Transfer(ctx, in); !errors.Is(err, account.ErrUnsupportedCurrency) {
		t.Errorf("unsupported currency: %v", err)
	}
	long := string(make([]byte, 256))
	in.Currency, in.Description = "USD", &long
	if _, err := f.ledger.Transfer(ctx, in); !errors.Is(err, account.ErrValidation) {
		t.Errorf("long description: %v", err)
	}

	// request currency must be the source account's currency
	in = ledger.TransferInput{Source: usdA, Dest: usdB, Amount: "1.00", Currency: "EUR", IdempotencyKey: key()}
	if _, err := f.ledger.Transfer(ctx, in); !errors.Is(err, ledger.ErrCurrencyMismatch) {
		t.Errorf("wrong currency: %v", err)
	}
	if _, err := f.ledger.Deposit(ctx, ledger.FundingInput{Account: eurA, Amount: "1.00", Currency: "USD", IdempotencyKey: key()}); !errors.Is(err, ledger.ErrCurrencyMismatch) {
		t.Errorf("deposit in the wrong currency: %v", err)
	}
	// cross-currency arrives with phase 4
	in = ledger.TransferInput{Source: usdA, Dest: eurA, Amount: "1.00", Currency: "USD", IdempotencyKey: key()}
	if _, err := f.ledger.Transfer(ctx, in); !errors.Is(err, ledger.ErrCrossCurrency) {
		t.Errorf("cross-currency: %v", err)
	}

	// none of the above may have moved money or consumed an idempotency key
	if got := testutil.Count(t, f.pool, `SELECT count(*) FROM transfers WHERE type = 'transfer'`); got != 0 {
		t.Errorf("%d transfers created by invalid requests", got)
	}
	if got := testutil.Count(t, f.pool, `SELECT count(*) FROM idempotency_keys WHERE key = $1`, in.IdempotencyKey); got != 0 {
		t.Error("a request that was not processed stored its idempotency key")
	}
	testutil.AssertLedgerConsistent(t, f.pool)
}

// A failed request must leave its key reusable (nothing was decided, so nothing is remembered).
func TestKeyIsReusableAfterUnprocessedFailure(t *testing.T) {
	f := newFixture(t)
	a, b := f.open("USD"), f.open("USD")
	f.deposit(a, "100.00")
	k := key()

	if _, err := f.transfer(a, uuid.New(), "1.00", k); !errors.Is(err, account.ErrNotFound) {
		t.Fatalf("first: %v", err)
	}
	// same key, now a valid (different) request: must not be "key reused"
	if _, err := f.transfer(a, b, "1.00", k); err != nil {
		t.Fatalf("key was consumed by a failed request: %v", err)
	}
}

func TestEntriesForDepositTransferWithdrawal(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a, b := f.open("USD"), f.open("USD")

	f.deposit(a, "100.50")
	if _, err := f.transfer(a, b, "40.25", key()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ledger.Withdraw(ctx, ledger.FundingInput{Account: b, Amount: "10.00", Currency: "USD", IdempotencyKey: key()}); err != nil {
		t.Fatal(err)
	}

	rows, err := f.pool.Query(ctx, `
		SELECT t.type, a.kind, e.amount, e.balance_after
		FROM entries e JOIN transfers t ON t.id = e.transfer_id JOIN accounts a ON a.id = e.account_id
		ORDER BY e.id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type row struct {
		typ, kind string
		amount    int64
		after     *int64
	}
	var got []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.typ, &r.kind, &r.amount, &r.after); err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	i := func(v int64) *int64 { return &v }
	want := []row{
		{"deposit", "system_external", -10050, nil}, {"deposit", "customer", 10050, i(10050)},
		{"transfer", "customer", -4025, i(6025)}, {"transfer", "customer", 4025, i(4025)},
		{"withdrawal", "customer", -1000, i(3025)}, {"withdrawal", "system_external", 1000, nil},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d entries, want %d: %+v", len(got), len(want), got)
	}
	for n := range want {
		g, w := got[n], want[n]
		sameAfter := (g.after == nil) == (w.after == nil) && (g.after == nil || *g.after == *w.after)
		if g.typ != w.typ || g.kind != w.kind || g.amount != w.amount || !sameAfter {
			t.Errorf("entry %d: got %+v, want %+v", n, g, w)
		}
	}
	testutil.AssertLedgerConsistent(t, f.pool)
}
