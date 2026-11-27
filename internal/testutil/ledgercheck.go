package testutil

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alekseibaryshnikov/money-money/internal/reconcile"
)

// AssertLedgerConsistent verifies the ledger invariants straight from the database, using the
// same checks as production reconciliation (package reconcile). Call it at the end of any test
// that moves money.
func AssertLedgerConsistent(t testing.TB, pool *pgxpool.Pool) {
	t.Helper()
	rep, err := reconcile.Run(context.Background(), pool)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	for _, v := range rep.Violations {
		t.Errorf("ledger invariant violated: %s (%d rows, e.g. %v)", v.Check, v.Count, v.Samples)
	}
}

// Count returns the result of a single-integer query, failing the test on error.
func Count(t testing.TB, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}
