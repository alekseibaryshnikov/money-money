package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alekseibaryshnikov/money-money/internal/account"
	"github.com/alekseibaryshnikov/money-money/internal/idempotency"
	"github.com/alekseibaryshnikov/money-money/internal/ledger"
	"github.com/alekseibaryshnikov/money-money/internal/money"
)

// LedgerStore implements ledger.Store on PostgreSQL.
type LedgerStore struct {
	pool         *pgxpool.Pool
	beforeCommit func(context.Context, pgx.Tx) error // test-only fault injection, see export_test.go
}

var _ ledger.Store = (*LedgerStore)(nil)

// Ledger returns the ledger store backed by this database.
func (d *DB) Ledger() *LedgerStore { return &LedgerStore{pool: d.Pool} }

// NewLedgerStore builds a store on an existing pool.
func NewLedgerStore(pool *pgxpool.Pool) *LedgerStore { return &LedgerStore{pool: pool} }

// stored is the JSON kept in idempotency_keys.response_body: exactly one field is set.
type stored struct {
	Transfer  *ledger.Transfer  `json:"transfer,omitempty"`
	Rejection *ledger.Rejection `json:"rejection,omitempty"`
}

// Execute implements ledger.Store. See the contract on that interface; the steps are
// numbered to match docs/02-architecture.md section 5.1.
func (s *LedgerStore) Execute(ctx context.Context, cmd ledger.Command, key idempotency.Key) (ledger.Result, error) {
	var out stored
	var replayed bool

	err := runTx(ctx, s.pool, s.beforeCommit, func(tx pgx.Tx) error {
		out, replayed = stored{}, false // a retry starts from scratch

		// 4. Claim the idempotency key. A concurrent request with the same key waits here
		// for us to finish, then replays our outcome.
		prev, err := claimKey(ctx, tx, key)
		if err != nil {
			return err
		}
		if prev != nil {
			replayed = true
			return json.Unmarshal(prev, &out)
		}

		// Resolve the outside-world account for deposits and withdrawals.
		src, dst := cmd.Source, cmd.Dest
		if src == uuid.Nil || dst == uuid.Nil {
			ext, err := externalAccount(ctx, tx, cmd.Amount.Currency.Code)
			if err != nil {
				return err
			}
			if src == uuid.Nil {
				src = ext
			} else {
				dst = ext
			}
		}

		// 5. Lock the customer accounts in ascending id order. Every transaction uses the
		// same global order, so two transfers can never wait on each other in a cycle.
		states, err := lockCustomerAccounts(ctx, tx, src, dst, cmd)
		if err != nil {
			return err
		}
		srcState := states.get(src, cmd)
		dstState := states.get(dst, cmd)

		// 6. Apply the rules to the locked state.
		postings, err := ledger.Decide(cmd, srcState, dstState)
		var rej *ledger.Rejection
		if errors.As(err, &rej) {
			// A deterministic refusal: remember it against the key and commit that
			// (and nothing else), so a retry gets the same answer.
			out.Rejection = rej
			return finishStored(ctx, tx, key.Value, 422, out)
		}
		if err != nil {
			return err // not persisted: the transaction rolls back
		}

		// 7. Apply: balances (customer accounts only), then the transfer, then its entries.
		balanceAfter := make(map[uuid.UUID]int64, 2)
		for _, p := range postings {
			if p.External {
				continue
			}
			var bal int64
			err := tx.QueryRow(ctx,
				`UPDATE accounts SET balance = balance + $2, updated_at = now() WHERE id = $1 RETURNING balance`,
				p.AccountID, p.Amount.Minor).Scan(&bal)
			if err != nil {
				return fmt.Errorf("update balance: %w", err)
			}
			balanceAfter[p.AccountID] = bal
		}

		t := ledger.Transfer{
			ID:          cmd.ID,
			Type:        cmd.Type,
			Source:      ledger.Leg{AccountID: src, Amount: cmd.Amount},
			Destination: ledger.Leg{AccountID: dst, Amount: cmd.Amount},
			Description: cmd.Description,
		}
		err = tx.QueryRow(ctx, `
			INSERT INTO transfers (id, type, source_account, dest_account, source_amount, source_currency,
			                       dest_amount, dest_currency, description, idempotency_key)
			VALUES ($1, $2, $3, $4, $5, $6, $5, $6, $7, $8)
			RETURNING created_at`,
			t.ID, string(t.Type), src, dst, cmd.Amount.Minor, cmd.Amount.Currency.Code, cmd.Description, key.Value,
		).Scan(&t.CreatedAt)
		if err != nil {
			return fmt.Errorf("insert transfer: %w", err)
		}
		if err := insertEntries(ctx, tx, t.ID, postings, balanceAfter); err != nil {
			return err
		}

		// 8. Record the response in the same transaction as the money movement.
		out.Transfer = &t
		return finishStored(ctx, tx, key.Value, 201, out)
	})
	if err != nil {
		return ledger.Result{}, err
	}
	if out.Rejection != nil {
		return ledger.Result{}, out.Rejection
	}
	return ledger.Result{Transfer: *out.Transfer, Replayed: replayed}, nil
}

func finishStored(ctx context.Context, tx pgx.Tx, key string, code int, v stored) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return finishKey(ctx, tx, key, code, body)
}

func externalAccount(ctx context.Context, tx pgx.Tx, currency string) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx,
		`SELECT id FROM accounts WHERE kind = 'system_external' AND currency = $1`, currency).Scan(&id)
	if err != nil {
		return uuid.Nil, fmt.Errorf("external account for %s: %w", currency, err)
	}
	return id, nil
}

// lockedAccounts holds the locked customer accounts of one transaction, plus the
// external account's identity (which is never locked).
type lockedAccounts map[uuid.UUID]ledger.AccountState

// get returns the state of id; ids that were not locked are the external account.
func (l lockedAccounts) get(id uuid.UUID, cmd ledger.Command) ledger.AccountState {
	if st, ok := l[id]; ok {
		return st
	}
	return ledger.AccountState{ID: id, External: true, Currency: cmd.Amount.Currency, Status: account.StatusActive}
}

// lockCustomerAccounts locks every customer account among ids, in ascending id order.
// An account that is missing, or is a system account, is account.ErrNotFound.
func lockCustomerAccounts(ctx context.Context, tx pgx.Tx, src, dst uuid.UUID, cmd ledger.Command) (lockedAccounts, error) {
	var ids []uuid.UUID
	if cmd.Source != uuid.Nil {
		ids = append(ids, src)
	}
	if cmd.Dest != uuid.Nil {
		ids = append(ids, dst)
	}
	sort.Slice(ids, func(i, j int) bool { return bytes.Compare(ids[i][:], ids[j][:]) < 0 })

	out := make(lockedAccounts, len(ids))
	for _, id := range ids {
		var (
			code    string
			exp     int16
			balance int64
			status  string
		)
		// One statement per account, in sorted order, so the lock order is exactly the
		// order of these statements (a multi-row SELECT ... FOR UPDATE gives no such guarantee).
		err := tx.QueryRow(ctx, `
			SELECT a.currency, c.minor_units, a.balance, a.status
			FROM accounts a JOIN currencies c ON c.code = a.currency
			WHERE a.id = $1 AND a.kind = 'customer'
			FOR UPDATE OF a`, id).Scan(&code, &exp, &balance, &status)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%w: %s", account.ErrNotFound, id)
		}
		if err != nil {
			return nil, fmt.Errorf("lock account: %w", err)
		}
		cur, err := money.NewCurrency(code, uint8(exp))
		if err != nil {
			return nil, err
		}
		out[id] = ledger.AccountState{ID: id, Currency: cur, Balance: balance, Status: account.Status(status)}
	}
	return out, nil
}

// insertEntries writes all postings of a transfer in one statement.
func insertEntries(ctx context.Context, tx pgx.Tx, transferID uuid.UUID, postings []ledger.Posting, balanceAfter map[uuid.UUID]int64) error {
	q := `INSERT INTO entries (transfer_id, account_id, currency, amount, balance_after) VALUES `
	args := []any{transferID}
	for i, p := range postings {
		if i > 0 {
			q += ", "
		}
		var after *int64
		if b, ok := balanceAfter[p.AccountID]; ok && !p.External {
			after = &b
		}
		n := len(args)
		args = append(args, p.AccountID, p.Amount.Currency.Code, p.Amount.Minor, after)
		q += "($1, $" + strconv.Itoa(n+1) + ", $" + strconv.Itoa(n+2) + ", $" + strconv.Itoa(n+3) + ", $" + strconv.Itoa(n+4) + ")"
	}
	if _, err := tx.Exec(ctx, q, args...); err != nil {
		return fmt.Errorf("insert entries: %w", err)
	}
	return nil
}
