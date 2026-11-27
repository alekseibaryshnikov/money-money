package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alekseibaryshnikov/money-money/internal/account"
	"github.com/alekseibaryshnikov/money-money/internal/idempotency"
	"github.com/alekseibaryshnikov/money-money/internal/money"
)

// AccountStore implements account.Store on PostgreSQL.
type AccountStore struct{ pool *pgxpool.Pool }

var _ account.Store = (*AccountStore)(nil)

// Accounts returns the account store backed by this database.
func (d *DB) Accounts() *AccountStore { return &AccountStore{pool: d.Pool} }

// NewAccountStore builds a store on an existing pool.
func NewAccountStore(pool *pgxpool.Pool) *AccountStore { return &AccountStore{pool: pool} }

const accountSelect = `
SELECT a.id, a.currency, c.minor_units, a.balance, a.status, a.label, a.owner_ref,
       a.version, a.created_at, a.updated_at, a.closed_at
FROM accounts a JOIN currencies c ON c.code = a.currency
WHERE a.kind = 'customer'`

func scanAccount(row pgx.Row) (account.Account, error) {
	var (
		a       account.Account
		code    string
		exp     int16
		balance int64
		status  string
	)
	err := row.Scan(&a.ID, &code, &exp, &balance, &status, &a.Label, &a.OwnerRef,
		&a.Version, &a.CreatedAt, &a.UpdatedAt, &a.ClosedAt)
	if err != nil {
		return account.Account{}, err
	}
	cur, err := money.NewCurrency(code, uint8(exp))
	if err != nil {
		return account.Account{}, err
	}
	if a.Balance, err = money.New(balance, cur); err != nil {
		return account.Account{}, err
	}
	a.Status = account.Status(status)
	return a, nil
}

// Currency implements account.Store.
func (s *AccountStore) Currency(ctx context.Context, code string) (money.Currency, error) {
	var (
		exp     int16
		enabled bool
	)
	err := s.pool.QueryRow(ctx, `SELECT minor_units, enabled FROM currencies WHERE code = $1`, code).Scan(&exp, &enabled)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !enabled) {
		return money.Currency{}, fmt.Errorf("%w: %q", account.ErrUnsupportedCurrency, code)
	}
	if err != nil {
		return money.Currency{}, err
	}
	return money.NewCurrency(code, uint8(exp))
}

// EnabledCurrencies implements account.Store.
func (s *AccountStore) EnabledCurrencies(ctx context.Context) ([]money.Currency, error) {
	rows, err := s.pool.Query(ctx, `SELECT code, minor_units FROM currencies WHERE enabled ORDER BY code`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []money.Currency
	for rows.Next() {
		var (
			code string
			exp  int16
		)
		if err := rows.Scan(&code, &exp); err != nil {
			return nil, err
		}
		c, err := money.NewCurrency(code, uint8(exp))
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Create implements account.Store.
func (s *AccountStore) Create(ctx context.Context, a account.Account, key *idempotency.Key) (account.Account, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return account.Account{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if key != nil {
		replay, err := claimKey(ctx, tx, *key)
		if err != nil {
			return account.Account{}, err
		}
		if replay != nil {
			var prev account.Account
			if err := json.Unmarshal(replay, &prev); err != nil {
				return account.Account{}, fmt.Errorf("decode stored response: %w", err)
			}
			return prev, nil
		}
	}

	err = tx.QueryRow(ctx, `
		INSERT INTO accounts (id, kind, currency, balance, status, label, owner_ref)
		VALUES ($1, 'customer', $2, 0, 'active', $3, $4)
		RETURNING version, created_at, updated_at`,
		a.ID, a.Balance.Currency.Code, a.Label, a.OwnerRef).Scan(&a.Version, &a.CreatedAt, &a.UpdatedAt)
	if err != nil {
		return account.Account{}, fmt.Errorf("insert account: %w", err)
	}

	if key != nil {
		body, err := json.Marshal(a)
		if err != nil {
			return account.Account{}, err
		}
		if err := finishKey(ctx, tx, key.Value, 201, body); err != nil {
			return account.Account{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return account.Account{}, err
	}
	return a, nil
}

// Get implements account.Store.
func (s *AccountStore) Get(ctx context.Context, id uuid.UUID) (account.Account, error) {
	a, err := scanAccount(s.pool.QueryRow(ctx, accountSelect+` AND a.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return account.Account{}, account.ErrNotFound
	}
	return a, err
}

// List implements account.Store. Ordering by id works as "newest first" because ids are UUIDv7.
func (s *AccountStore) List(ctx context.Context, f account.ListFilter) ([]account.Account, error) {
	q := accountSelect
	var args []any
	add := func(cond string, v any) {
		args = append(args, v)
		q += " AND " + strings.Replace(cond, "?", "$"+strconv.Itoa(len(args)), 1)
	}
	if f.Currency != "" {
		add("a.currency = ?", f.Currency)
	}
	if f.Status != "" {
		add("a.status = ?", string(f.Status))
	}
	if f.OwnerRef != "" {
		add("a.owner_ref = ?", f.OwnerRef)
	}
	if f.After != uuid.Nil {
		add("a.id < ?", f.After)
	}
	args = append(args, f.Limit)
	q += " ORDER BY a.id DESC LIMIT $" + strconv.Itoa(len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []account.Account
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Update implements account.Store.
func (s *AccountStore) Update(ctx context.Context, id uuid.UUID, fn func(account.Account) (account.Account, error)) (account.Account, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return account.Account{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	cur, err := scanAccount(tx.QueryRow(ctx, accountSelect+` AND a.id = $1 FOR UPDATE OF a`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return account.Account{}, account.ErrNotFound
	}
	if err != nil {
		return account.Account{}, err
	}

	next, err := fn(cur)
	if err != nil {
		return account.Account{}, err
	}
	if sameState(cur, next) {
		return cur, nil
	}

	err = tx.QueryRow(ctx, `
		UPDATE accounts
		SET label = $2, owner_ref = $3, status = $4, closed_at = $5,
		    version = version + 1, updated_at = now()
		WHERE id = $1
		RETURNING version, updated_at`,
		id, next.Label, next.OwnerRef, string(next.Status), next.ClosedAt).Scan(&next.Version, &next.UpdatedAt)
	if err != nil {
		return account.Account{}, fmt.Errorf("update account: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return account.Account{}, err
	}
	return next, nil
}

// sameState compares the mutable fields (pointers compared by value).
func sameState(a, b account.Account) bool {
	return a.Status == b.Status && eqStr(a.Label, b.Label) && eqStr(a.OwnerRef, b.OwnerRef) && eqTime(a.ClosedAt, b.ClosedAt)
}

func eqStr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func eqTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}
