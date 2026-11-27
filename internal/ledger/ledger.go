// Package ledger moves money. Every movement is a transfer made of immutable entries
// that sum to zero per currency (double entry).
//
// The package is split so that the rules are pure and the mechanics are not:
//   - Decide (this file) applies every business rule to a snapshot of locked accounts.
//   - Service (service.go) validates input and fingerprints requests.
//   - the Store implementation owns the database transaction: idempotency, locking,
//     retries and writing the entries.
package ledger

import (
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/alekseibaryshnikov/money-money/internal/account"
	"github.com/alekseibaryshnikov/money-money/internal/money"
)

// Errors that are not persisted by the idempotency layer: they depend only on the
// request (or on immutable account properties), not on balances.
var (
	ErrSameAccount      = errors.New("source and destination accounts are the same")
	ErrCurrencyMismatch = errors.New("currency mismatch")
	ErrCrossCurrency    = errors.New("cross-currency transfers are not available yet")
)

// Type is the kind of money movement.
type Type string

const (
	TypeTransfer   Type = "transfer"
	TypeDeposit    Type = "deposit"
	TypeWithdrawal Type = "withdrawal"
)

// RejectKind names a business rule that refused a request.
type RejectKind string

const (
	RejectInsufficientFunds RejectKind = "insufficient_funds"
	RejectAccountNotActive  RejectKind = "account_not_active"
)

// Rejection is a deterministic business refusal. Unlike transient failures it IS stored
// against the idempotency key, so a retry with the same key gets the same answer. A client
// that wants to try again under different conditions (say, after a deposit) uses a new key.
type Rejection struct {
	Kind   RejectKind `json:"kind"`
	Detail string     `json:"detail"`
}

func (r *Rejection) Error() string { return string(r.Kind) + ": " + r.Detail }

// Command is a validated request to move money.
//
// Source or Dest equal to uuid.Nil means "the outside world": the system external account
// of Amount's currency. Deposits have Source == Nil, withdrawals have Dest == Nil.
type Command struct {
	ID          uuid.UUID
	Type        Type
	Source      uuid.UUID
	Dest        uuid.UUID
	Amount      money.Amount // positive, in the source currency
	Description *string
}

// Leg is one side of a transfer.
type Leg struct {
	AccountID uuid.UUID
	Amount    money.Amount
}

// Transfer is a completed money movement.
type Transfer struct {
	ID          uuid.UUID
	Type        Type
	Source      Leg
	Destination Leg
	Description *string
	CreatedAt   time.Time
}

// Result is what executing a command returns.
type Result struct {
	Transfer Transfer
	Replayed bool // true when an earlier identical request had already completed
}

// AccountState is a locked snapshot of an account, as read inside the transaction.
type AccountState struct {
	ID       uuid.UUID
	External bool // the outside-world system account: unlimited, never locked, no cached balance
	Currency money.Currency
	Balance  int64
	Status   account.Status
}

// Posting is one entry to write: a signed change to one account.
type Posting struct {
	AccountID uuid.UUID
	External  bool
	Amount    money.Amount // negative = debit, positive = credit
}

// Decide applies the business rules to a command and the locked state of both accounts
// and returns the entries to write. It never touches a database.
//
// Errors: *Rejection (persist it), ErrCurrencyMismatch / ErrCrossCurrency (do not).
func Decide(cmd Command, src, dst AccountState) ([]Posting, error) {
	if src.Currency != cmd.Amount.Currency {
		return nil, fmt.Errorf("%w: request is in %s but the source account is %s",
			ErrCurrencyMismatch, cmd.Amount.Currency.Code, src.Currency.Code)
	}
	if dst.Currency != src.Currency {
		if cmd.Type != TypeTransfer {
			return nil, fmt.Errorf("%w: request is in %s but the account is %s",
				ErrCurrencyMismatch, cmd.Amount.Currency.Code, dst.Currency.Code)
		}
		return nil, ErrCrossCurrency
	}

	for _, a := range []AccountState{src, dst} {
		if !a.External && a.Status != account.StatusActive {
			return nil, &Rejection{RejectAccountNotActive, fmt.Sprintf("account %s is %s", a.ID, a.Status)}
		}
	}

	if !src.External && src.Balance < cmd.Amount.Minor {
		have := money.Amount{Minor: src.Balance, Currency: src.Currency}
		return nil, &Rejection{RejectInsufficientFunds, fmt.Sprintf("account %s has %s %s, needs %s %s",
			src.ID, have, src.Currency.Code, cmd.Amount, cmd.Amount.Currency.Code)}
	}

	return []Posting{
		{AccountID: src.ID, External: src.External, Amount: cmd.Amount.Neg()},
		{AccountID: dst.ID, External: dst.External, Amount: cmd.Amount},
	}, nil
}
