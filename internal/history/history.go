// Package history is the read side of the ledger: an account's transaction history and the
// global transfer feed. It only reads; every write goes through package ledger.
package history

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/alekseibaryshnikov/money-money/internal/account"
	"github.com/alekseibaryshnikov/money-money/internal/ledger"
	"github.com/alekseibaryshnikov/money-money/internal/money"
)

// ErrTransferNotFound is returned by Transfer for an unknown id.
var ErrTransferNotFound = errors.New("transfer not found")

// Direction says whether an entry took money out of (debit) or put money into (credit) an account.
type Direction string

const (
	Debit  Direction = "debit"
	Credit Direction = "credit"
)

// Entry is one line of an account's history.
type Entry struct {
	ID           int64
	TransferID   uuid.UUID
	Type         ledger.Type
	Direction    Direction
	Amount       money.Amount // positive; Direction gives the sign
	BalanceAfter money.Amount
	Counterparty *uuid.UUID // the other customer account; nil for deposits and withdrawals
	FX           *EntryFX   // nil unless the transfer converted currency
	Description  *string
	CreatedAt    time.Time
}

// EntryFX describes the conversion from the point of view of one side: Converted is the other
// side's amount (what the recipient got, on a debit; what the sender sent, on a credit).
type EntryFX struct {
	Rate      decimal.Decimal // the transfer's rate, source -> destination
	Converted money.Amount
}

// EntryFilter selects entries. Zero values mean "no filter".
type EntryFilter struct {
	From, To  *time.Time // From inclusive, To exclusive
	Type      ledger.Type
	Direction Direction
	Before    int64 // exclusive entry-id cursor; 0 = from the newest
	Limit     int
}

// TransferFilter selects transfers for the global feed.
type TransferFilter struct {
	Account  uuid.UUID // either side; uuid.Nil = all
	Type     ledger.Type
	From, To *time.Time
	Before   uuid.UUID // exclusive id cursor; uuid.Nil = from the newest
	Limit    int
}

// Store reads history.
type Store interface {
	Entries(ctx context.Context, accountID uuid.UUID, f EntryFilter) ([]Entry, error)
	Transfers(ctx context.Context, f TransferFilter) ([]ledger.Transfer, error)
	Transfer(ctx context.Context, id uuid.UUID) (ledger.Transfer, error)
}

// Accounts confirms an account exists (and is a customer account).
type Accounts interface {
	Get(ctx context.Context, id uuid.UUID) (account.Account, error)
}

// Service validates history queries.
type Service struct {
	store    Store
	accounts Accounts
}

// NewService builds a Service.
func NewService(store Store, accounts Accounts) *Service {
	return &Service{store: store, accounts: accounts}
}

// EntryPage is a page of entries; Next is 0 on the last page.
type EntryPage struct {
	Items []Entry
	Next  int64
}

// TransferPage is a page of transfers; Next is uuid.Nil on the last page.
type TransferPage struct {
	Items []ledger.Transfer
	Next  uuid.UUID
}

// Entries returns an account's history, newest first.
//
// Pages are keyed on the entry id, which for one account increases in commit order (it is
// assigned while the account row is locked), so paging never skips or repeats an entry even
// while new ones arrive: new entries only ever appear before the first page.
func (s *Service) Entries(ctx context.Context, accountID uuid.UUID, f EntryFilter) (EntryPage, error) {
	if err := checkCommon(f.Limit, f.From, f.To); err != nil {
		return EntryPage{}, err
	}
	if f.Direction != "" && f.Direction != Debit && f.Direction != Credit {
		return EntryPage{}, account.Invalid("direction must be debit or credit")
	}
	if err := checkType(f.Type); err != nil {
		return EntryPage{}, err
	}
	if _, err := s.accounts.Get(ctx, accountID); err != nil {
		return EntryPage{}, err
	}
	probe := f
	probe.Limit = f.Limit + 1
	items, err := s.store.Entries(ctx, accountID, probe)
	if err != nil {
		return EntryPage{}, err
	}
	page := EntryPage{Items: items}
	if len(items) > f.Limit {
		page.Items = items[:f.Limit]
		page.Next = page.Items[f.Limit-1].ID
	}
	return page, nil
}

// Transfers returns the global feed, newest first.
//
// Ordering is by transfer id (UUIDv7, assigned when the request arrives). A transfer whose
// commit is still in flight when a page is read can appear later with an id below that page:
// the feed is complete on a fresh read, but a client paging across that moment may not see it.
// Per-account history (Entries) has no such gap.
func (s *Service) Transfers(ctx context.Context, f TransferFilter) (TransferPage, error) {
	if err := checkCommon(f.Limit, f.From, f.To); err != nil {
		return TransferPage{}, err
	}
	if err := checkType(f.Type); err != nil {
		return TransferPage{}, err
	}
	probe := f
	probe.Limit = f.Limit + 1
	items, err := s.store.Transfers(ctx, probe)
	if err != nil {
		return TransferPage{}, err
	}
	page := TransferPage{Items: items}
	if len(items) > f.Limit {
		page.Items = items[:f.Limit]
		page.Next = page.Items[f.Limit-1].ID
	}
	return page, nil
}

// Transfer returns one transfer.
func (s *Service) Transfer(ctx context.Context, id uuid.UUID) (ledger.Transfer, error) {
	return s.store.Transfer(ctx, id)
}

func checkCommon(limit int, from, to *time.Time) error {
	if limit < 1 || limit > 200 {
		return account.Invalid("limit must be between 1 and 200")
	}
	if from != nil && to != nil && !from.Before(*to) {
		return account.Invalid("from must be before to")
	}
	return nil
}

func checkType(t ledger.Type) error {
	switch t {
	case "", ledger.TypeTransfer, ledger.TypeDeposit, ledger.TypeWithdrawal:
		return nil
	}
	return account.Invalid("type must be transfer, deposit or withdrawal")
}
