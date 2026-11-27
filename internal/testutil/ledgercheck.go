package testutil

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// AssertLedgerConsistent verifies the ledger invariants straight from the database.
// Call it at the end of any test that moves money.
//
//  1. No customer account is negative.
//  2. Every customer's cached balance equals the sum of its entries.
//  3. Every entry's balance_after equals the running sum of that account's entries.
//  4. For every transfer, entries sum to zero per currency.
//  5. For every currency, all entries in the system sum to zero (money is conserved).
func AssertLedgerConsistent(t testing.TB, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()

	check := func(name, query string) {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM (`+query+`) AS violations`).Scan(&n); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if n != 0 {
			t.Errorf("ledger invariant violated: %s (%d rows)", name, n)
		}
	}

	check("customer balance is negative",
		`SELECT id FROM accounts WHERE kind = 'customer' AND balance < 0`)
	check("cached balance differs from sum of entries",
		`SELECT a.id FROM accounts a
		 WHERE a.kind = 'customer'
		   AND a.balance <> COALESCE((SELECT SUM(e.amount) FROM entries e WHERE e.account_id = a.id), 0)`)
	check("balance_after differs from running sum",
		`SELECT 1 FROM (
		   SELECT balance_after, SUM(amount) OVER (PARTITION BY account_id ORDER BY id) AS running
		   FROM entries) x
		 WHERE balance_after IS NOT NULL AND balance_after <> running`)
	check("transfer entries do not sum to zero per currency",
		`SELECT transfer_id FROM entries GROUP BY transfer_id, currency HAVING SUM(amount) <> 0`)
	check("currency does not sum to zero across the ledger",
		`SELECT currency FROM entries GROUP BY currency HAVING SUM(amount) <> 0`)
	check("transfer without entries",
		`SELECT t.id FROM transfers t WHERE NOT EXISTS (SELECT 1 FROM entries e WHERE e.transfer_id = t.id)`)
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
