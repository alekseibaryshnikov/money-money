package ledger

import (
	"context"
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/alekseibaryshnikov/money-money/internal/account"
	"github.com/alekseibaryshnikov/money-money/internal/idempotency"
	"github.com/alekseibaryshnikov/money-money/internal/money"
)

// MaxDescriptionLength bounds the free-text description (in characters).
const MaxDescriptionLength = 255

// Store executes a command atomically and idempotently.
//
// Contract: all of the following happen in ONE database transaction, or none do:
// claim the idempotency key, lock the customer accounts in id order, apply Decide,
// write the transfer, its entries and the new balances, and record the response.
// A *Rejection is recorded and returned as the error. Any other error rolls everything
// back and records nothing, so retrying with the same key is always safe.
type Store interface {
	Execute(ctx context.Context, cmd Command, key idempotency.Key) (Result, error)
}

// Currencies resolves an enabled currency by code (account.ErrUnsupportedCurrency otherwise).
type Currencies interface {
	Currency(ctx context.Context, code string) (money.Currency, error)
}

// Service validates requests and delegates execution to the Store.
type Service struct {
	store      Store
	currencies Currencies
}

// NewService builds a Service.
func NewService(store Store, currencies Currencies) *Service {
	return &Service{store: store, currencies: currencies}
}

// TransferInput is a request to move money between two customer accounts.
type TransferInput struct {
	Source         uuid.UUID
	Dest           uuid.UUID
	Amount         string // decimal string, major units, in Currency
	Currency       string // must be the source account's currency
	Description    *string
	IdempotencyKey string
}

// FundingInput is a deposit or withdrawal against the outside world.
type FundingInput struct {
	Account        uuid.UUID
	Amount         string
	Currency       string
	Description    *string
	IdempotencyKey string
}

// Transfer moves money from one customer account to another.
func (s *Service) Transfer(ctx context.Context, in TransferInput) (Result, error) {
	if in.Source == in.Dest {
		return Result{}, ErrSameAccount
	}
	amount, desc, key, err := s.prepare(ctx, in.Amount, in.Currency, in.Description, in.IdempotencyKey,
		"/v1/transfers", in.Source.String(), in.Dest.String())
	if err != nil {
		return Result{}, err
	}
	return s.run(ctx, Command{Type: TypeTransfer, Source: in.Source, Dest: in.Dest, Amount: amount, Description: desc}, key)
}

// Deposit adds money to an account from outside the system.
func (s *Service) Deposit(ctx context.Context, in FundingInput) (Result, error) {
	amount, desc, key, err := s.prepare(ctx, in.Amount, in.Currency, in.Description, in.IdempotencyKey,
		"/v1/deposits", in.Account.String())
	if err != nil {
		return Result{}, err
	}
	return s.run(ctx, Command{Type: TypeDeposit, Source: uuid.Nil, Dest: in.Account, Amount: amount, Description: desc}, key)
}

// Withdraw removes money from an account to outside the system.
func (s *Service) Withdraw(ctx context.Context, in FundingInput) (Result, error) {
	amount, desc, key, err := s.prepare(ctx, in.Amount, in.Currency, in.Description, in.IdempotencyKey,
		"/v1/withdrawals", in.Account.String())
	if err != nil {
		return Result{}, err
	}
	return s.run(ctx, Command{Type: TypeWithdrawal, Source: in.Account, Dest: uuid.Nil, Amount: amount, Description: desc}, key)
}

func (s *Service) run(ctx context.Context, cmd Command, key idempotency.Key) (Result, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return Result{}, fmt.Errorf("generate transfer id: %w", err)
	}
	cmd.ID = id
	return s.store.Execute(ctx, cmd, key)
}

// prepare validates the stateless parts of a request and fingerprints it. The fingerprint
// covers the route, the identifying fields (parts), the parsed amount and the description,
// so the same key with any different value is rejected as a reuse.
func (s *Service) prepare(ctx context.Context, amountStr, currencyCode string, description *string,
	keyValue, route string, parts ...string) (money.Amount, *string, idempotency.Key, error) {

	if keyValue == "" || len(keyValue) > idempotency.MaxKeyLength {
		return money.Amount{}, nil, idempotency.Key{}, account.Invalid("Idempotency-Key must be 1 to 255 characters")
	}
	if description != nil && utf8.RuneCountInString(*description) > MaxDescriptionLength {
		return money.Amount{}, nil, idempotency.Key{}, account.Invalid("description is longer than 255 characters")
	}
	if description != nil && *description == "" {
		description = nil
	}
	cur, err := s.currencies.Currency(ctx, currencyCode)
	if err != nil {
		return money.Amount{}, nil, idempotency.Key{}, err
	}
	amount, err := money.Parse(amountStr, cur)
	if err != nil {
		return money.Amount{}, nil, idempotency.Key{}, err
	}
	if !amount.IsPositive() {
		return money.Amount{}, nil, idempotency.Key{}, fmt.Errorf("%w: amount must be greater than zero", money.ErrInvalidAmount)
	}

	fp, _ := json.Marshal(struct {
		Parts       []string
		Minor       int64
		Currency    string
		Description *string
	}{parts, amount.Minor, cur.Code, description})
	return amount, description, idempotency.Key{Value: keyValue, Hash: idempotency.Hash("POST", route, string(fp))}, nil
}
