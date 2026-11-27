// Package reconcile verifies the ledger's invariants directly from the database. The same
// checks run in the test suite (testutil.AssertLedgerConsistent), in `make reconcile`, and
// periodically inside the API (exported as a metric), so there is one definition of "correct".
package reconcile

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Check is one invariant: Query returns one row per violation (first column: an identifier).
type Check struct {
	Name  string
	Query string
}

// Checks are the ledger invariants.
var Checks = []Check{
	{"negative_customer_balance",
		`SELECT id::text FROM accounts WHERE kind = 'customer' AND balance < 0`},
	{"cached_balance_mismatch",
		`SELECT a.id::text FROM accounts a
		 WHERE a.kind = 'customer'
		   AND a.balance <> COALESCE((SELECT SUM(e.amount) FROM entries e WHERE e.account_id = a.id), 0)`},
	{"balance_after_mismatch",
		`SELECT id::text FROM (
		   SELECT id, balance_after, SUM(amount) OVER (PARTITION BY account_id ORDER BY id) AS running
		   FROM entries) x
		 WHERE balance_after IS NOT NULL AND balance_after <> running`},
	{"unbalanced_transfer",
		`SELECT transfer_id::text FROM entries GROUP BY transfer_id, currency HAVING SUM(amount) <> 0`},
	{"currency_not_conserved",
		`SELECT currency FROM entries GROUP BY currency HAVING SUM(amount) <> 0`},
	{"transfer_without_entries",
		`SELECT t.id::text FROM transfers t WHERE NOT EXISTS (SELECT 1 FROM entries e WHERE e.transfer_id = t.id)`},
}

// Violation is a failed check with up to 10 sample identifiers.
type Violation struct {
	Check   string
	Count   int
	Samples []string
}

// Position is the balance of a system account (derived from its entries).
type Position struct {
	Kind     string // system_external or system_fx
	Currency string
	Minor    int64
}

// Report is the outcome of a run.
type Report struct {
	Violations []Violation
	Positions  []Position
}

// OK reports whether every invariant holds.
func (r Report) OK() bool { return len(r.Violations) == 0 }

// String renders a human-readable report.
func (r Report) String() string {
	var b strings.Builder
	if r.OK() {
		fmt.Fprintf(&b, "ledger OK: %d checks passed\n", len(Checks))
	}
	for _, v := range r.Violations {
		fmt.Fprintf(&b, "VIOLATION %s: %d (e.g. %s)\n", v.Check, v.Count, strings.Join(v.Samples, ", "))
	}
	if len(r.Positions) > 0 {
		b.WriteString("system account positions (minor units):\n")
		for _, p := range r.Positions {
			fmt.Fprintf(&b, "  %-16s %s %d\n", p.Kind, p.Currency, p.Minor)
		}
	}
	return b.String()
}

// Run executes every check. It reads only and is safe to run against a live database.
func Run(ctx context.Context, pool *pgxpool.Pool) (Report, error) {
	var rep Report
	for _, c := range Checks {
		rows, err := pool.Query(ctx, c.Query)
		if err != nil {
			return Report{}, fmt.Errorf("%s: %w", c.Name, err)
		}
		v := Violation{Check: c.Name}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return Report{}, err
			}
			v.Count++
			if len(v.Samples) < 10 {
				v.Samples = append(v.Samples, id)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return Report{}, fmt.Errorf("%s: %w", c.Name, err)
		}
		if v.Count > 0 {
			rep.Violations = append(rep.Violations, v)
		}
	}

	rows, err := pool.Query(ctx, `
		SELECT a.kind, a.currency, COALESCE(SUM(e.amount), 0)
		FROM accounts a LEFT JOIN entries e ON e.account_id = a.id
		WHERE a.kind <> 'customer'
		GROUP BY a.kind, a.currency
		HAVING COALESCE(SUM(e.amount), 0) <> 0`)
	if err != nil {
		return Report{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var p Position
		if err := rows.Scan(&p.Kind, &p.Currency, &p.Minor); err != nil {
			return Report{}, err
		}
		rep.Positions = append(rep.Positions, p)
	}
	sort.Slice(rep.Positions, func(i, j int) bool {
		if rep.Positions[i].Kind != rep.Positions[j].Kind {
			return rep.Positions[i].Kind < rep.Positions[j].Kind
		}
		return rep.Positions[i].Currency < rep.Positions[j].Currency
	})
	return rep, rows.Err()
}
