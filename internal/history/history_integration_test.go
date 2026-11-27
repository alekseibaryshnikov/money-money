package history_test

import (
	"context"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alekseibaryshnikov/money-money/internal/account"
	"github.com/alekseibaryshnikov/money-money/internal/history"
	"github.com/alekseibaryshnikov/money-money/internal/ledger"
	"github.com/alekseibaryshnikov/money-money/internal/reconcile"
	"github.com/alekseibaryshnikov/money-money/internal/store/postgres"
	"github.com/alekseibaryshnikov/money-money/internal/testutil"
	"github.com/alekseibaryshnikov/money-money/migrations"
)

type fixture struct {
	pool     *pgxpool.Pool
	accounts *account.Service
	ledger   *ledger.Service
	history  *history.Service
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool := testutil.NewDatabase(t)
	db := &postgres.DB{Pool: pool}
	if err := db.Migrate(context.Background(), migrations.FS); err != nil {
		t.Fatal(err)
	}
	accounts := account.NewService(db.Accounts())
	return &fixture{
		pool:     pool,
		accounts: accounts,
		ledger:   ledger.NewService(db.Ledger(), db.Accounts(), testutil.NewFakeRates()),
		history:  history.NewService(db.History(), accounts),
	}
}

func (f *fixture) open(t *testing.T) uuid.UUID {
	t.Helper()
	a, err := f.accounts.Create(context.Background(), account.CreateParams{Currency: "USD"})
	if err != nil {
		t.Fatal(err)
	}
	return a.ID
}

func (f *fixture) deposit(t *testing.T, id uuid.UUID) {
	t.Helper()
	if _, err := f.ledger.Deposit(context.Background(), ledger.FundingInput{
		Account: id, Amount: "1.00", Currency: "USD", IdempotencyKey: uuid.NewString(),
	}); err != nil {
		t.Error(err)
	}
}

// Paging through an account's history while new entries keep arriving must neither skip
// nor repeat anything: every entry that existed when paging began is returned exactly once.
func TestPaginationIsGapFreeUnderConcurrentWrites(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.open(t)
	for i := 0; i < 120; i++ {
		f.deposit(t, a)
	}
	var before []int64
	{
		p, err := f.history.Entries(ctx, a, history.EntryFilter{Limit: 200})
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range p.Items {
			before = append(before, e.ID)
		}
	}

	// Writers hammer the same account (and another one) while we page with tiny pages.
	stop := make(chan struct{})
	var wg sync.WaitGroup
	var written atomic.Int64
	other := f.open(t)
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				f.deposit(t, a)
				f.deposit(t, other)
				written.Add(2)
			}
		}()
	}

	seen := map[int64]int{}
	var cursor int64
	for {
		p, err := f.history.Entries(ctx, a, history.EntryFilter{Limit: 4, Before: cursor})
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range p.Items {
			seen[e.ID]++
		}
		if p.Next == 0 {
			break
		}
		cursor = p.Next
		time.Sleep(10 * time.Millisecond) // let the writers land entries between pages
	}
	close(stop)
	wg.Wait()
	t.Logf("%d entries written during pagination", written.Load())

	for id, n := range seen {
		if n > 1 {
			t.Errorf("entry %d returned %d times", id, n)
		}
	}
	for _, id := range before {
		if seen[id] != 1 {
			t.Errorf("entry %d existed before paging began but was not returned", id)
		}
	}
	if written.Load() < 50 {
		t.Errorf("only %d concurrent writes; the test proved little", written.Load())
	}
	testutil.AssertLedgerConsistent(t, f.pool)
}

func TestReconcileDetectsCorruption(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a, b := f.open(t), f.open(t)
	f.deposit(t, a)
	if _, err := f.ledger.Transfer(ctx, ledger.TransferInput{Source: a, Dest: b, Amount: "0.40", Currency: "USD", IdempotencyKey: "x"}); err != nil {
		t.Fatal(err)
	}

	rep, err := reconcile.Run(ctx, f.pool)
	if err != nil || !rep.OK() {
		t.Fatalf("clean ledger reported as broken: %v %v", rep, err)
	}
	if len(rep.Positions) != 1 || rep.Positions[0].Kind != "system_external" || rep.Positions[0].Minor != -100 {
		t.Errorf("positions: %+v (the outside world funded 1.00 USD)", rep.Positions)
	}
	if !strings.Contains(rep.String(), "ledger OK") {
		t.Errorf("report: %s", rep)
	}

	// Corrupt the database the way a bug or a manual edit would, bypassing the app (and, with
	// replication role, the triggers), and check that every kind of damage is caught.
	conn, err := f.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	for _, q := range []string{
		`SET session_replication_role = replica`,
		`UPDATE accounts SET balance = balance + 7 WHERE id = '` + a.String() + `'`,
		`INSERT INTO transfers (id, type, source_account, dest_account, source_amount, source_currency, dest_amount, dest_currency, idempotency_key)
		 VALUES ('00000000-0000-7000-8000-0000000000ff', 'transfer', '` + a.String() + `', '` + b.String() + `', 5, 'USD', 5, 'USD', 'corrupt')`,
		`INSERT INTO entries (transfer_id, account_id, currency, amount) VALUES ('00000000-0000-7000-8000-0000000000ff', '` + b.String() + `', 'USD', 5)`,
		`SET session_replication_role = DEFAULT`,
	} {
		if _, err := conn.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	rep, err = reconcile.Run(ctx, f.pool)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, v := range rep.Violations {
		found[v.Check] = true
	}
	for _, want := range []string{"cached_balance_mismatch", "unbalanced_transfer", "currency_not_conserved"} {
		if !found[want] {
			t.Errorf("corruption not detected by %s; report:\n%s", want, rep)
		}
	}
	if rep.OK() || !strings.Contains(rep.String(), "VIOLATION") {
		t.Errorf("report hides the problem: %s", rep)
	}
}

// The history query must stay an index range scan on a large table. Seeds 1M entries, so it
// only runs when LARGE_TESTS=1 (make test-large).
func TestHistoryQueryUsesIndexOnOneMillionEntries(t *testing.T) {
	if os.Getenv("LARGE_TESTS") != "1" {
		t.Skip("set LARGE_TESTS=1 to run (seeds 1,000,000 entries)")
	}
	f := newFixture(t)
	ctx := context.Background()
	conn, err := f.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()

	start := time.Now()
	for _, q := range []string{
		// bulk load directly; triggers (incl. the commit-time balance check) are off for speed,
		// the data is balanced by construction
		`SET session_replication_role = replica`,
		`INSERT INTO accounts (id, kind, currency)
		 SELECT ('00000000-0000-7000-8000-' || lpad(to_hex(g), 12, '0'))::uuid, 'customer', 'USD'
		 FROM generate_series(1, 1000) g`,
		`INSERT INTO transfers (id, type, source_account, dest_account, source_amount, source_currency, dest_amount, dest_currency, idempotency_key)
		 SELECT ('10000000-0000-7000-8000-' || lpad(to_hex(g), 12, '0'))::uuid, 'transfer',
		        ('00000000-0000-7000-8000-' || lpad(to_hex(1 + g % 1000), 12, '0'))::uuid,
		        ('00000000-0000-7000-8000-' || lpad(to_hex(1 + (g + 1) % 1000), 12, '0'))::uuid,
		        100, 'USD', 100, 'USD', 'seed-' || g
		 FROM generate_series(1, 500000) g`,
		`INSERT INTO entries (transfer_id, account_id, currency, amount)
		 SELECT id, source_account, 'USD', -100 FROM transfers WHERE idempotency_key LIKE 'seed-%'
		 UNION ALL
		 SELECT id, dest_account, 'USD', 100 FROM transfers WHERE idempotency_key LIKE 'seed-%'`,
		`SET session_replication_role = DEFAULT`,
		`ANALYZE entries`, `ANALYZE transfers`, `ANALYZE accounts`,
	} {
		if _, err := conn.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q[:40], err)
		}
	}
	t.Logf("seeded 1,000,000 entries in %s", time.Since(start).Round(time.Millisecond))
	if n := testutil.Count(t, f.pool, `SELECT count(*) FROM entries`); n != 1000000 {
		t.Fatalf("%d entries", n)
	}

	acct := uuid.MustParse("00000000-0000-7000-8000-0000000001f4") // account 500
	// EXPLAIN returns one row per plan line.
	rows, err := conn.Query(ctx, `EXPLAIN (ANALYZE, FORMAT TEXT)
		SELECT e.id FROM entries e JOIN transfers t ON t.id = e.transfer_id
		WHERE e.account_id = $1 ORDER BY e.id DESC LIMIT 51`, acct)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, l)
	}
	rows.Close()
	plan := strings.Join(lines, "\n")
	t.Logf("plan:\n%s", plan)
	if !strings.Contains(plan, "entries_account_history") {
		t.Error("history query does not use the entries_account_history index")
	}
	if strings.Contains(plan, "Seq Scan on entries") {
		t.Error("history query scans the whole entries table")
	}

	// and the real service call is fast
	start = time.Now()
	p, err := f.history.Entries(ctx, acct, history.EntryFilter{Limit: 50})
	if err != nil || len(p.Items) != 50 {
		t.Fatalf("entries: %d %v", len(p.Items), err)
	}
	if d := time.Since(start); d > 200*time.Millisecond {
		t.Errorf("first page took %s on 1M entries", d)
	}
	t.Logf("first page of history over 1M entries: %s", time.Since(start).Round(time.Microsecond))
}
