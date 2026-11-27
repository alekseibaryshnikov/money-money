package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/alekseibaryshnikov/money-money/internal/fx"
)

// RecordFeed implements fx.Recorder: it keeps the audit trail of every rate table the
// national bank published, as reference->currency rows. Currencies the service does not know
// are skipped (the table has foreign keys to currencies).
func (s *LedgerStore) RecordFeed(ctx context.Context, f fx.Feed) error {
	batch := &pgx.Batch{}
	for code, rate := range f.Rates {
		if code == f.Reference {
			continue
		}
		batch.Queue(`
			INSERT INTO fx_rates (base, quote, rate, source, as_of)
			SELECT b.code, q.code, $3::text::numeric, $4, $5
			FROM currencies b, currencies q WHERE b.code = $1 AND q.code = $2`,
			f.Reference, code, rate.Round(fx.RateScale).StringFixed(fx.RateScale), f.Source, f.AsOf)
	}
	res := s.pool.SendBatch(ctx, batch)
	defer func() { _ = res.Close() }()
	for i := 0; i < batch.Len(); i++ {
		if _, err := res.Exec(); err != nil {
			return fmt.Errorf("record rate: %w", err)
		}
	}
	return nil
}

// EnableCurrencies switches on currencies that are already defined in the currencies table.
// It never disables any, and fails if a code is unknown.
func (d *DB) EnableCurrencies(ctx context.Context, codes []string) error {
	if len(codes) == 0 {
		return nil
	}
	tag, err := d.Pool.Exec(ctx, `UPDATE currencies SET enabled = true WHERE code = ANY($1)`, codes)
	if err != nil {
		return err
	}
	want := make(map[string]struct{}, len(codes))
	for _, c := range codes {
		want[c] = struct{}{}
	}
	if int(tag.RowsAffected()) != len(want) {
		return fmt.Errorf("ENABLED_CURRENCIES contains a code that is not defined in the currencies table: %v", codes)
	}
	return nil
}
