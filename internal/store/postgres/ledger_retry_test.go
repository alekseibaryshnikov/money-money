package postgres_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/alekseibaryshnikov/money-money/internal/metrics"
	tu "github.com/alekseibaryshnikov/money-money/internal/testutil"
)

// Lock ordering means real deadlocks never happen in the suite, so the retry path is forced
// here: PostgreSQL picks a transaction as the deadlock / serialization victim and rolls it back,
// and the whole transaction must run again from a clean slate.

func TestRetryAfterSerializationFailureMovesMoneyOnce(t *testing.T) {
	for _, code := range []string{"40001", "40P01"} {
		t.Run(code, func(t *testing.T) {
			e := newFaultEnv(t)
			var attempts atomic.Int32
			e.store.SetBeforeCommit(func(context.Context, pgx.Tx) error {
				if attempts.Add(1) == 1 { // only the first attempt is chosen as the victim
					return &pgconn.PgError{Code: code, Message: "injected"}
				}
				return nil
			})
			retriesBefore := testutil.ToFloat64(metrics.TxRetries)

			res, err := e.transferIn(e.faulty, "retry-"+code)
			if err != nil || res.Replayed {
				t.Fatalf("transfer after a retried transaction: %+v %v", res, err)
			}
			if attempts.Load() != 2 {
				t.Errorf("ran %d attempts, want 2", attempts.Load())
			}
			if got := testutil.ToFloat64(metrics.TxRetries) - retriesBefore; got != 1 {
				t.Errorf("money_tx_retries_total grew by %v, want 1", got)
			}
			// the rolled-back first attempt left nothing behind: exactly one transfer, one key
			if n := tu.Count(t, e.pool, `SELECT count(*) FROM transfers WHERE type = 'transfer'`); n != 1 {
				t.Errorf("%d transfers, want 1", n)
			}
			if n := tu.Count(t, e.pool, `SELECT count(*) FROM idempotency_keys WHERE key = $1`, "retry-"+code); n != 1 {
				t.Errorf("%d idempotency rows, want 1", n)
			}
			b, _ := e.accounts.Get(context.Background(), e.b)
			if b.Balance.Minor != 3000 {
				t.Errorf("b = %d, want 3000 (moved exactly once)", b.Balance.Minor)
			}
			tu.AssertLedgerConsistent(t, e.pool)
		})
	}
}

func TestRetriesAreBoundedAndLeaveNothingBehind(t *testing.T) {
	e := newFaultEnv(t)
	var attempts atomic.Int32
	e.store.SetBeforeCommit(func(context.Context, pgx.Tx) error {
		attempts.Add(1)
		return &pgconn.PgError{Code: "40P01", Message: "always the victim"}
	})

	_, err := e.transferIn(e.faulty, "doomed")
	var pe *pgconn.PgError
	if !errors.As(err, &pe) || pe.Code != "40P01" {
		t.Fatalf("err = %v, want the deadlock error after giving up", err)
	}
	if attempts.Load() != 3 {
		t.Errorf("ran %d attempts, want 3 (bounded)", attempts.Load())
	}
	e.assertUntouched(t)

	// the key was never recorded, so a later healthy attempt does the work
	if res, err := e.transferIn(e.healthy, "doomed"); err != nil || res.Replayed {
		t.Fatalf("after giving up: %+v %v", res, err)
	}
}

func TestNonRetryableErrorIsNotRetried(t *testing.T) {
	e := newFaultEnv(t)
	var attempts atomic.Int32
	e.store.SetBeforeCommit(func(context.Context, pgx.Tx) error {
		attempts.Add(1)
		return &pgconn.PgError{Code: "23505", Message: "unique violation"} // a bug, not contention
	})
	if _, err := e.transferIn(e.faulty, "no-retry"); err == nil {
		t.Fatal("expected the error")
	}
	if attempts.Load() != 1 {
		t.Errorf("a non-retryable error was retried (%d attempts)", attempts.Load())
	}
	e.assertUntouched(t)
}
