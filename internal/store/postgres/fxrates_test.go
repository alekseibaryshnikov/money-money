package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/alekseibaryshnikov/money-money/internal/fx"
	"github.com/alekseibaryshnikov/money-money/internal/store/postgres"
	"github.com/alekseibaryshnikov/money-money/internal/testutil"
)

func TestRecordFeedKeepsAuditTrail(t *testing.T) {
	pool := migrated(t)
	store := postgres.NewLedgerStore(pool)
	asOf := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	feed := fx.Feed{
		Source: "nbank-mock", Reference: "EUR", AsOf: asOf,
		Rates: map[string]decimal.Decimal{
			"USD": decimal.RequireFromString("1.087"),
			"JPY": decimal.RequireFromString("163.2"),
			"CHF": decimal.RequireFromString("0.93"), // not a currency the service knows: skipped
			"EUR": decimal.NewFromInt(1),             // the reference itself: skipped
		},
	}
	if err := store.RecordFeed(context.Background(), feed); err != nil {
		t.Fatal(err)
	}
	if n := testutil.Count(t, pool, `SELECT count(*) FROM fx_rates`); n != 2 {
		t.Fatalf("%d rows recorded, want 2 (USD, JPY)", n)
	}
	var rate string
	if err := pool.QueryRow(context.Background(),
		`SELECT rate::text FROM fx_rates WHERE base = 'EUR' AND quote = 'USD' AND source = 'nbank-mock' AND as_of = $1`, asOf).Scan(&rate); err != nil || rate != "1.087000000000" {
		t.Fatalf("rate = %q, err %v", rate, err)
	}
}

func TestEnableCurrencies(t *testing.T) {
	pool := migrated(t)
	db := &postgres.DB{Pool: pool}
	ctx := context.Background()

	if err := db.EnableCurrencies(ctx, []string{"EUR", "JPY", "EUR"}); err != nil {
		t.Fatal(err)
	}
	if n := testutil.Count(t, pool, `SELECT count(*) FROM currencies WHERE enabled`); n != 3 {
		t.Fatalf("%d enabled, want USD+EUR+JPY", n)
	}
	if err := db.EnableCurrencies(ctx, []string{"GBP", "XYZ"}); err == nil {
		t.Fatal("unknown currency accepted")
	}
	if err := db.EnableCurrencies(ctx, nil); err != nil {
		t.Fatal(err)
	}
}
