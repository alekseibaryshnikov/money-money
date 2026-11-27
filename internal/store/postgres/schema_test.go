package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/alekseibaryshnikov/money-money/internal/store/postgres"
	"github.com/alekseibaryshnikov/money-money/internal/testutil"
	"github.com/alekseibaryshnikov/money-money/migrations"
)

// migrated returns a fresh database with all migrations applied.
func migrated(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := testutil.NewDatabase(t)
	db := &postgres.DB{Pool: pool}
	if err := db.Migrate(context.Background(), migrations.FS); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return pool
}

func sqlState(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

func mustExec(t *testing.T, q interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, sql string, args ...any) {
	t.Helper()
	if _, err := q.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

const (
	userA = "00000000-0000-7000-8000-00000000000a"
	userB = "00000000-0000-7000-8000-00000000000b"
	userE = "00000000-0000-7000-8000-00000000000e" // EUR
	tx1   = "00000000-0000-7000-8000-000000000001"
)

func seedAccounts(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	mustExec(t, pool, `UPDATE currencies SET enabled = true WHERE code = 'EUR'`)
	mustExec(t, pool, `INSERT INTO accounts (id, kind, currency, balance) VALUES
		($1,'customer','USD',1000), ($2,'customer','USD',0), ($3,'customer','EUR',0)`, userA, userB, userE)
}

func TestMigrationUpDownUp(t *testing.T) {
	pool := testutil.NewDatabase(t)
	ctx := context.Background()
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer func() { _ = sqlDB.Close() }()

	goose.SetBaseFS(migrations.FS)
	defer goose.SetBaseFS(nil)
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatal(err)
	}
	if err := goose.UpContext(ctx, sqlDB, "."); err != nil {
		t.Fatalf("up: %v", err)
	}
	if err := goose.DownToContext(ctx, sqlDB, ".", 0); err != nil {
		t.Fatalf("down: %v", err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables
		WHERE table_schema='public' AND table_name IN ('accounts','entries','transfers')`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("tables remain after down: n=%d err=%v", n, err)
	}
	if err := goose.UpContext(ctx, sqlDB, "."); err != nil {
		t.Fatalf("re-up: %v", err)
	}
}

func TestSeedData(t *testing.T) {
	pool := migrated(t)
	ctx := context.Background()
	var enabled, systemAccts int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM currencies WHERE enabled`).Scan(&enabled); err != nil || enabled != 1 {
		t.Fatalf("enabled currencies = %d, err %v", enabled, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM accounts WHERE kind <> 'customer'`).Scan(&systemAccts); err != nil || systemAccts != 10 {
		t.Fatalf("system accounts = %d (want 2 per currency x 5), err %v", systemAccts, err)
	}
}

func TestAccountConstraints(t *testing.T) {
	pool := migrated(t)
	ctx := context.Background()
	seedAccounts(t, pool)

	cases := map[string]string{
		"negative customer balance": `UPDATE accounts SET balance = -1 WHERE id = '` + userA + `'`,
		"close with balance":        `UPDATE accounts SET status='closed', closed_at=now() WHERE id = '` + userA + `'`,
		"closed without timestamp":  `UPDATE accounts SET status='closed', balance=0 WHERE id = '` + userB + `'`,
		"unknown currency":          `INSERT INTO accounts (id, kind, currency) VALUES (gen_random_uuid(),'customer','XXX')`,
		"second external for USD":   `INSERT INTO accounts (id, kind, currency) VALUES (gen_random_uuid(),'system_external','USD')`,
	}
	for name, q := range cases {
		if _, err := pool.Exec(ctx, q); err == nil {
			t.Errorf("%s: expected failure", name)
		}
	}
	// A system account may go negative.
	mustExec(t, pool, `UPDATE accounts SET balance = -500 WHERE kind='system_external' AND currency='USD'`)
}

// insertTransfer inserts a USD A->B transfer of 100 (one tx, caller supplies the entries).
func insertTransfer(t *testing.T, q interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}) {
	t.Helper()
	mustExec(t, q, `INSERT INTO transfers
		(id, type, source_account, dest_account, source_amount, source_currency, dest_amount, dest_currency, idempotency_key)
		VALUES ($1,'transfer',$2,$3,100,'USD',100,'USD','k1')`, tx1, userA, userB)
}

func TestBalancedEntriesCommit(t *testing.T) {
	pool := migrated(t)
	ctx := context.Background()
	seedAccounts(t, pool)

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	insertTransfer(t, tx)
	// insert credit before debit: order must not matter
	mustExec(t, tx, `INSERT INTO entries (transfer_id, account_id, currency, amount) VALUES ($1,$2,'USD',100)`, tx1, userB)
	mustExec(t, tx, `INSERT INTO entries (transfer_id, account_id, currency, amount) VALUES ($1,$2,'USD',-100)`, tx1, userA)
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("balanced transfer should commit: %v", err)
	}
}

func TestUnbalancedEntriesRejectedAtCommit(t *testing.T) {
	pool := migrated(t)
	ctx := context.Background()
	seedAccounts(t, pool)

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	insertTransfer(t, tx)
	mustExec(t, tx, `INSERT INTO entries (transfer_id, account_id, currency, amount) VALUES ($1,$2,'USD',-100)`, tx1, userA)
	mustExec(t, tx, `INSERT INTO entries (transfer_id, account_id, currency, amount) VALUES ($1,$2,'USD',90)`, tx1, userB)
	err = tx.Commit(ctx)
	if sqlState(err) != "23514" { // check_violation
		t.Fatalf("commit err = %v, want check_violation", err)
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM transfers`).Scan(&n)
	if n != 0 {
		t.Fatal("unbalanced transfer was persisted")
	}
}

func TestEntryCurrencyMustMatchAccount(t *testing.T) {
	pool := migrated(t)
	ctx := context.Background()
	seedAccounts(t, pool)
	tx, _ := pool.Begin(ctx)
	defer func() { _ = tx.Rollback(ctx) }()
	insertTransfer(t, tx)
	_, err := tx.Exec(ctx, `INSERT INTO entries (transfer_id, account_id, currency, amount) VALUES ($1,$2,'EUR',100)`, tx1, userB)
	if sqlState(err) != "23503" { // foreign_key_violation
		t.Fatalf("err = %v, want foreign_key_violation", err)
	}
}

func TestLedgerIsImmutable(t *testing.T) {
	pool := migrated(t)
	ctx := context.Background()
	seedAccounts(t, pool)
	tx, _ := pool.Begin(ctx)
	insertTransfer(t, tx)
	mustExec(t, tx, `INSERT INTO entries (transfer_id, account_id, currency, amount) VALUES ($1,$2,'USD',-100),($1,$3,'USD',100)`, tx1, userA, userB)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`UPDATE entries SET amount = 1`,
		`DELETE FROM entries`,
		`TRUNCATE entries`,
		`UPDATE transfers SET description = 'x'`,
		`DELETE FROM transfers`,
		`TRUNCATE transfers CASCADE`,
	} {
		_, err := pool.Exec(ctx, q)
		if sqlState(err) != "23001" { // restrict_violation
			t.Errorf("%s: err = %v, want restrict_violation", q, err)
		}
	}
}

func TestTransferShapeConstraints(t *testing.T) {
	pool := migrated(t)
	ctx := context.Background()
	seedAccounts(t, pool)
	ins := func(src, dst string, sa int, sc string, da int, dc string, rate any, key string) error {
		_, err := pool.Exec(ctx, `INSERT INTO transfers
			(id,type,source_account,dest_account,source_amount,source_currency,dest_amount,dest_currency,fx_rate,idempotency_key)
			VALUES (gen_random_uuid(),'transfer',$1,$2,$3,$4,$5,$6,$7,$8)`, src, dst, sa, sc, da, dc, rate, key)
		return err
	}
	if err := ins(userA, userA, 1, "USD", 1, "USD", nil, "a"); err == nil {
		t.Error("same account accepted")
	}
	if err := ins(userA, userB, 0, "USD", 0, "USD", nil, "b"); err == nil {
		t.Error("zero amount accepted")
	}
	if err := ins(userA, userE, 100, "USD", 92, "EUR", nil, "c"); err == nil {
		t.Error("cross-currency without rate accepted")
	}
	if err := ins(userA, userB, 100, "USD", 100, "USD", "0.9", "d"); err == nil {
		t.Error("same-currency with rate accepted")
	}
	if err := ins(userA, userB, 100, "USD", 99, "USD", nil, "e"); err == nil {
		t.Error("same-currency with differing amounts accepted")
	}
	if err := ins(userA, userB, 100, "EUR", 100, "EUR", nil, "f"); err == nil {
		t.Error("transfer currency not matching account currency accepted")
	}
	if err := ins(userA, userE, 100, "USD", 92, "EUR", "0.92", "g"); err != nil {
		t.Errorf("valid cross-currency transfer rejected: %v", err)
	}
	if err := ins(userA, userB, 5, "USD", 5, "USD", nil, "g"); err == nil {
		t.Error("duplicate idempotency key accepted")
	}
}
