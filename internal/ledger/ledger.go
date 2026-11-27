// Package ledger moves money. Every movement is a transfer made of immutable entries
// that sum to zero per currency (double entry).
//
// The package is split so that the rules are pure and the mechanics are not:
//   - Decide (this file) applies every business rule to a snapshot of locked accounts.
//   - Service (service.go) validates input, fetches exchange rates and fingerprints requests.
//   - the Store implementation owns the database transaction: idempotency, locking,
//     retries and writing the entries.
package ledger

import (
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/alekseibaryshnikov/money-money/internal/account"
	"github.com/alekseibaryshnikov/money-money/internal/money"
)

// Errors that are not persisted by the idempotency layer: they depend only on the
// request (or on immutable account properties), not on balances.
var (
	ErrSameAccount      = errors.New("source and destination accounts are the same")
	ErrCurrencyMismatch = errors.New("currency mismatch")
	ErrAmountTooSmall   = errors.New("amount is too small to convert")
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

// FXInfo records the exchange rate a transfer was converted at: 1 Base = Rate Quote.
// Rate has at most fx.RateScale decimals and is exactly the rate that was applied.
type FXInfo struct {
	Rate   decimal.Decimal
	Base   string
	Quote  string
	Source string
	AsOf   time.Time
}

// Conversion is the outcome of converting a transfer's source amount at a rate.
type Conversion struct {
	FXInfo
	Dest money.Amount // what the destination account receives
}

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
	FX          *Conversion // set (by the service) exactly when the accounts' currencies differ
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
	FX          *FXInfo // nil for same-currency movements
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
	System   bool // a system account (outside world): unlimited, never locked, no cached balance
	Currency money.Currency
	Balance  int64
	Status   account.Status
}

// FXDesk names the two system accounts that carry a conversion: the desk takes in the
// source currency and pays out the destination currency.
type FXDesk struct {
	In  uuid.UUID // fx account of the source currency (credited)
	Out uuid.UUID // fx account of the destination currency (debited)
}

// Posting is one entry to write: a signed change to one account.
type Posting struct {
	AccountID uuid.UUID
	System    bool         // system accounts keep no cached balance
	Amount    money.Amount // negative = debit, positive = credit
}

// Decide applies the business rules to a command and the locked state of both accounts
// and returns the entries to write. It never touches a database.
//
// Same currency: two entries. Different currencies: four, so that every currency still sums
// to zero:
//
//	source customer   -A  (source currency)
//	fx desk (in)      +A  (source currency)
//	fx desk (out)     -D  (destination currency)
//	dest customer     +D  (destination currency)
//
// desk is only used (and may be nil) for same-currency commands.
//
// Errors: *Rejection (persist it); ErrCurrencyMismatch (do not).
func Decide(cmd Command, src, dst AccountState, desk *FXDesk) ([]Posting, error) {
	if src.Currency != cmd.Amount.Currency {
		return nil, fmt.Errorf("%w: request is in %s but the source account is %s",
			ErrCurrencyMismatch, cmd.Amount.Currency.Code, src.Currency.Code)
	}
	crossing := dst.Currency != src.Currency
	if crossing {
		switch {
		case cmd.Type != TypeTransfer:
			return nil, fmt.Errorf("%w: request is in %s but the account is %s",
				ErrCurrencyMismatch, cmd.Amount.Currency.Code, dst.Currency.Code)
		case cmd.FX == nil || desk == nil:
			return nil, errors.New("ledger: cross-currency command without a conversion") // a bug, not a client error
		case cmd.FX.Dest.Currency != dst.Currency || !cmd.FX.Dest.IsPositive():
			return nil, fmt.Errorf("%w: conversion is to %s but the destination is %s",
				ErrCurrencyMismatch, cmd.FX.Dest.Currency.Code, dst.Currency.Code)
		}
	}

	for _, a := range []AccountState{src, dst} {
		if !a.System && a.Status != account.StatusActive {
			return nil, &Rejection{RejectAccountNotActive, fmt.Sprintf("account %s is %s", a.ID, a.Status)}
		}
	}

	if !src.System && src.Balance < cmd.Amount.Minor {
		have := money.Amount{Minor: src.Balance, Currency: src.Currency}
		return nil, &Rejection{RejectInsufficientFunds, fmt.Sprintf("account %s has %s %s, needs %s %s",
			src.ID, have, src.Currency.Code, cmd.Amount, cmd.Amount.Currency.Code)}
	}

	if !crossing {
		return []Posting{
			{AccountID: src.ID, System: src.System, Amount: cmd.Amount.Neg()},
			{AccountID: dst.ID, System: dst.System, Amount: cmd.Amount},
		}, nil
	}
	return []Posting{
		{AccountID: src.ID, System: src.System, Amount: cmd.Amount.Neg()},
		{AccountID: desk.In, System: true, Amount: cmd.Amount},
		{AccountID: desk.Out, System: true, Amount: cmd.FX.Dest.Neg()},
		{AccountID: dst.ID, System: dst.System, Amount: cmd.FX.Dest},
	}, nil
}
