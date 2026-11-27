package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alekseibaryshnikov/money-money/internal/account"
	"github.com/alekseibaryshnikov/money-money/internal/ledger"
	"github.com/alekseibaryshnikov/money-money/internal/store/postgres"
	"github.com/alekseibaryshnikov/money-money/internal/testutil"
)

// Fault injection: kill the transaction after every statement has succeeded and just before
// COMMIT, the worst moment for atomicity. Nothing may remain: no transfer, no entries, no
// balance change, and no idempotency record (or a retry would be wrongly "replayed").

type faultEnv struct {
	pool     *pgxpool.Pool
	store    *postgres.LedgerStore
	faulty   *ledger.Service // uses the store with the hook installed
	healthy  *ledger.Service
	a, b     uuid.UUID
	accounts *account.Service
}

func newFaultEnv(t *testing.T) *faultEnv {
	t.Helper()
	pool := migrated(t)
	db := &postgres.DB{Pool: pool}
	acc := db.Accounts()
	store := postgres.NewLedgerStore(pool)
	e := &faultEnv{
		pool:     pool,
		store:    store,
		faulty:   ledger.NewService(store, acc, testutil.NewFakeRates()),
		healthy:  ledger.NewService(postgres.NewLedgerStore(pool), acc, testutil.NewFakeRates()),
		accounts: account.NewService(acc),
	}
	open := func() uuid.UUID {
		a, err := e.accounts.Create(context.Background(), account.CreateParams{Currency: "USD"})
		if err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	e.a, e.b = open(), open()
	_, err := e.healthy.Deposit(context.Background(), ledger.FundingInput{Account: e.a, Amount: "100.00", Currency: "USD", IdempotencyKey: "seed"})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *faultEnv) transferIn(svc *ledger.Service, key string) (ledger.Result, error) {
	return svc.Transfer(context.Background(), ledger.TransferInput{
		Source: e.a, Dest: e.b, Amount: "30.00", Currency: "USD", IdempotencyKey: key,
	})
}

// assertUntouched checks that only the seed deposit exists.
func (e *faultEnv) assertUntouched(t *testing.T) {
	t.Helper()
	if n := testutil.Count(t, e.pool, `SELECT count(*) FROM transfers WHERE type = 'transfer'`); n != 0 {
		t.Errorf("%d transfers survived the failed transaction", n)
	}
	if n := testutil.Count(t, e.pool, `SELECT count(*) FROM entries`); n != 2 {
		t.Errorf("%d entries, want only the 2 of the seed deposit", n)
	}
	if n := testutil.Count(t, e.pool, `SELECT count(*) FROM idempotency_keys WHERE key <> 'seed'`); n != 0 {
		t.Errorf("%d idempotency keys survived: a retry would be treated as a replay of nothing", n)
	}
	for id, want := range map[uuid.UUID]int64{e.a: 10000, e.b: 0} {
		got, err := e.accounts.Get(context.Background(), id)
		if err != nil || got.Balance.Minor != want {
			t.Errorf("balance of %s = %v (err %v), want %d", id, got.Balance.Minor, err, want)
		}
	}
	testutil.AssertLedgerConsistent(t, e.pool)
}

func TestFailureBeforeCommitLeavesNothingBehind(t *testing.T) {
	e := newFaultEnv(t)
	boom := errors.New("injected failure before commit")
	e.store.SetBeforeCommit(func(context.Context, pgx.Tx) error { return boom })

	if _, err := e.transferIn(e.faulty, "k1"); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the injected failure", err)
	}
	e.assertUntouched(t)

	// The client retries with the same key against a healthy server: it must do the work now.
	res, err := e.transferIn(e.healthy, "k1")
	if err != nil || res.Replayed {
		t.Fatalf("retry: res=%+v err=%v (must be a fresh success, not a replay)", res, err)
	}
	if again, err := e.transferIn(e.healthy, "k1"); err != nil || !again.Replayed || again.Transfer.ID != res.Transfer.ID {
		t.Fatalf("second retry: %+v %v", again, err)
	}
	if n := testutil.Count(t, e.pool, `SELECT count(*) FROM transfers WHERE type = 'transfer'`); n != 1 {
		t.Errorf("%d transfers, want exactly 1", n)
	}
	testutil.AssertLedgerConsistent(t, e.pool)
}

func TestKilledConnectionLeavesNothingBehind(t *testing.T) {
	e := newFaultEnv(t)
	ctx := context.Background()
	// Terminate the transaction's own database backend right before COMMIT.
	e.store.SetBeforeCommit(func(ctx context.Context, tx pgx.Tx) error {
		var pid int
		if err := tx.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
			return err
		}
		_, err := e.pool.Exec(ctx, `SELECT pg_terminate_backend($1)`, pid)
		return err
	})

	if _, err := e.transferIn(e.faulty, "k2"); err == nil {
		t.Fatal("transfer reported success although its connection was killed before commit")
	}
	e.assertUntouched(t)

	if res, err := e.transferIn(e.healthy, "k2"); err != nil || res.Replayed {
		t.Fatalf("retry after crash: %+v %v", res, err)
	}
	if got, _ := e.accounts.Get(ctx, e.b); got.Balance.Minor != 3000 {
		t.Errorf("b = %d, want 3000", got.Balance.Minor)
	}
	testutil.AssertLedgerConsistent(t, e.pool)
}

func TestCancelledContextLeavesNothingBehind(t *testing.T) {
	e := newFaultEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	e.store.SetBeforeCommit(func(context.Context, pgx.Tx) error { cancel(); return nil }) // client gives up mid-flight

	_, err := e.faulty.Transfer(ctx, ledger.TransferInput{Source: e.a, Dest: e.b, Amount: "30.00", Currency: "USD", IdempotencyKey: "k3"})
	if err == nil {
		t.Fatal("expected an error after cancellation")
	}
	// The outcome of a cancelled commit can be unknown to the caller, but the database must
	// be in one of exactly two states: fully applied or untouched. Both are consistent, and
	// a retry with the same key must converge to exactly one transfer.
	testutil.AssertLedgerConsistent(t, e.pool)
	if _, err := e.transferIn(e.healthy, "k3"); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if n := testutil.Count(t, e.pool, `SELECT count(*) FROM transfers WHERE type = 'transfer'`); n != 1 {
		t.Errorf("%d transfers after retry, want exactly 1", n)
	}
}
