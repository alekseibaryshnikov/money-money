package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/alekseibaryshnikov/money-money/internal/history"
	"github.com/alekseibaryshnikov/money-money/internal/ledger"
	"github.com/alekseibaryshnikov/money-money/internal/money"
)

// HistoryStore implements history.Store.
type HistoryStore struct{ pool *pgxpool.Pool }

var _ history.Store = (*HistoryStore)(nil)

// History returns the history store backed by this database.
func (d *DB) History() *HistoryStore { return &HistoryStore{pool: d.Pool} }

// query builds "AND cond" clauses with positional arguments.
type query struct {
	sql  strings.Builder
	args []any
}

func (q *query) arg(v any) string {
	q.args = append(q.args, v)
	return "$" + strconv.Itoa(len(q.args))
}

func (q *query) and(cond string, v any) {
	q.sql.WriteString(" AND " + strings.Replace(cond, "?", q.arg(v), 1))
}

// The counterparty and the "other side" of a transfer depend on which side this entry is:
// a debit's other side is the destination, a credit's is the source.
const entrySelect = `
SELECT e.id, e.transfer_id, t.type, e.amount, e.currency, ec.minor_units, e.balance_after,
       t.description, e.created_at, t.fx_rate::text,
       o.id, o.kind, ot.amount, ot.currency, oc.minor_units
FROM entries e
JOIN transfers t   ON t.id = e.transfer_id
JOIN currencies ec ON ec.code = e.currency
CROSS JOIN LATERAL (
    SELECT CASE WHEN e.amount < 0 THEN t.dest_account  ELSE t.source_account  END AS account_id,
           CASE WHEN e.amount < 0 THEN t.dest_amount   ELSE t.source_amount   END AS amount,
           CASE WHEN e.amount < 0 THEN t.dest_currency ELSE t.source_currency END AS currency
) ot
JOIN accounts o    ON o.id = ot.account_id
JOIN currencies oc ON oc.code = ot.currency
WHERE e.account_id = `

// Entries implements history.Store.
func (s *HistoryStore) Entries(ctx context.Context, accountID uuid.UUID, f history.EntryFilter) ([]history.Entry, error) {
	var q query
	q.sql.WriteString(entrySelect + q.arg(accountID))
	if f.Before > 0 {
		q.and("e.id < ?", f.Before)
	}
	if f.From != nil {
		q.and("e.created_at >= ?", *f.From)
	}
	if f.To != nil {
		q.and("e.created_at < ?", *f.To)
	}
	if f.Type != "" {
		q.and("t.type = ?", string(f.Type))
	}
	switch f.Direction {
	case history.Debit:
		q.sql.WriteString(" AND e.amount < 0")
	case history.Credit:
		q.sql.WriteString(" AND e.amount > 0")
	}
	q.sql.WriteString(" ORDER BY e.id DESC LIMIT " + q.arg(f.Limit))

	rows, err := s.pool.Query(ctx, q.sql.String(), q.args...)
	if err != nil {
		return nil, fmt.Errorf("query entries: %w", err)
	}
	defer rows.Close()
	var out []history.Entry
	for rows.Next() {
		var (
			e                   history.Entry
			typ, code, oKind    string
			oCode               string
			amount, otherAmount int64
			exp, oExp           int16
			after               *int64
			rate                *string
			otherID             uuid.UUID
		)
		if err := rows.Scan(&e.ID, &e.TransferID, &typ, &amount, &code, &exp, &after,
			&e.Description, &e.CreatedAt, &rate, &otherID, &oKind, &otherAmount, &oCode, &oExp); err != nil {
			return nil, err
		}
		cur, err := money.NewCurrency(code, uint8(exp))
		if err != nil {
			return nil, err
		}
		e.Type = ledger.Type(typ)
		e.Direction = history.Credit
		if amount < 0 {
			e.Direction, amount = history.Debit, -amount
		}
		e.Amount = money.Amount{Minor: amount, Currency: cur}
		if after != nil {
			e.BalanceAfter = money.Amount{Minor: *after, Currency: cur}
		}
		if oKind == "customer" {
			id := otherID
			e.Counterparty = &id
		}
		if rate != nil {
			r, err := decimal.NewFromString(*rate)
			if err != nil {
				return nil, err
			}
			oCur, err := money.NewCurrency(oCode, uint8(oExp))
			if err != nil {
				return nil, err
			}
			e.FX = &history.EntryFX{Rate: r, Converted: money.Amount{Minor: otherAmount, Currency: oCur}}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

const transferSelect = `
SELECT t.id, t.type, t.source_account, t.dest_account,
       t.source_amount, t.source_currency, sc.minor_units,
       t.dest_amount, t.dest_currency, dc.minor_units,
       t.fx_rate::text, t.fx_rate_source, t.fx_rate_as_of, t.description, t.created_at
FROM transfers t
JOIN currencies sc ON sc.code = t.source_currency
JOIN currencies dc ON dc.code = t.dest_currency
WHERE true`

func scanTransfer(row pgx.Row) (ledger.Transfer, error) {
	var (
		t                 ledger.Transfer
		typ, sCode, dCode string
		sAmt, dAmt        int64
		sExp, dExp        int16
		rate, source      *string
		asOf              *time.Time
	)
	err := row.Scan(&t.ID, &typ, &t.Source.AccountID, &t.Destination.AccountID,
		&sAmt, &sCode, &sExp, &dAmt, &dCode, &dExp, &rate, &source, &asOf, &t.Description, &t.CreatedAt)
	if err != nil {
		return ledger.Transfer{}, err
	}
	sCur, err := money.NewCurrency(sCode, uint8(sExp))
	if err != nil {
		return ledger.Transfer{}, err
	}
	dCur, err := money.NewCurrency(dCode, uint8(dExp))
	if err != nil {
		return ledger.Transfer{}, err
	}
	t.Type = ledger.Type(typ)
	t.Source.Amount = money.Amount{Minor: sAmt, Currency: sCur}
	t.Destination.Amount = money.Amount{Minor: dAmt, Currency: dCur}
	if rate != nil {
		r, err := decimal.NewFromString(*rate)
		if err != nil {
			return ledger.Transfer{}, err
		}
		info := ledger.FXInfo{Rate: r, Base: sCode, Quote: dCode}
		if source != nil {
			info.Source = *source
		}
		if asOf != nil {
			info.AsOf = *asOf
		}
		t.FX = &info
	}
	return t, nil
}

// Transfers implements history.Store.
func (s *HistoryStore) Transfers(ctx context.Context, f history.TransferFilter) ([]ledger.Transfer, error) {
	var q query
	q.sql.WriteString(transferSelect)
	if f.Account != uuid.Nil {
		p := q.arg(f.Account)
		q.sql.WriteString(" AND (t.source_account = " + p + " OR t.dest_account = " + p + ")")
	}
	if f.Type != "" {
		q.and("t.type = ?", string(f.Type))
	}
	if f.From != nil {
		q.and("t.created_at >= ?", *f.From)
	}
	if f.To != nil {
		q.and("t.created_at < ?", *f.To)
	}
	if f.Before != uuid.Nil {
		q.and("t.id < ?", f.Before)
	}
	q.sql.WriteString(" ORDER BY t.id DESC LIMIT " + q.arg(f.Limit))

	rows, err := s.pool.Query(ctx, q.sql.String(), q.args...)
	if err != nil {
		return nil, fmt.Errorf("query transfers: %w", err)
	}
	defer rows.Close()
	var out []ledger.Transfer
	for rows.Next() {
		t, err := scanTransfer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Transfer implements history.Store.
func (s *HistoryStore) Transfer(ctx context.Context, id uuid.UUID) (ledger.Transfer, error) {
	t, err := scanTransfer(s.pool.QueryRow(ctx, transferSelect+` AND t.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return ledger.Transfer{}, history.ErrTransferNotFound
	}
	return t, err
}
