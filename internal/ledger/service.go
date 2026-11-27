package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/alekseibaryshnikov/money-money/internal/account"
	"github.com/alekseibaryshnikov/money-money/internal/fx"
	"github.com/alekseibaryshnikov/money-money/internal/idempotency"
	"github.com/alekseibaryshnikov/money-money/internal/metrics"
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

	// Replay returns the stored outcome of an earlier request with this key without doing
	// any work: (result, true, nil) for a completed transfer, (zero, true, *Rejection) for a
	// stored refusal, (zero, false, nil) when the key is unknown, and
	// idempotency.ErrKeyReused when it was used for a different request.
	Replay(ctx context.Context, key idempotency.Key) (Result, bool, error)

	// AccountCurrencies reads (without locking) the currencies of customer accounts.
	// Missing accounts yield account.ErrNotFound.
	AccountCurrencies(ctx context.Context, ids ...uuid.UUID) (map[uuid.UUID]money.Currency, error)
}

// Currencies resolves an enabled currency by code (account.ErrUnsupportedCurrency otherwise).
type Currencies interface {
	Currency(ctx context.Context, code string) (money.Currency, error)
}

// Rates provides exchange rates. Errors wrap fx.ErrUnavailable.
type Rates interface {
	Rate(ctx context.Context, base, quote string) (fx.Rate, error)
}

// Service validates requests, converts currencies and delegates execution to the Store.
type Service struct {
	store      Store
	currencies Currencies
	rates      Rates
}

// NewService builds a Service.
func NewService(store Store, currencies Currencies, rates Rates) *Service {
	return &Service{store: store, currencies: currencies, rates: rates}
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

// Transfer moves money from one customer account to another. When the accounts have
// different currencies the amount is converted automatically at the current rate: the source
// is debited exactly Amount and the destination credited the converted amount.
func (s *Service) Transfer(ctx context.Context, in TransferInput) (res Result, err error) {
	defer observe(TypeTransfer, time.Now(), &res, &err)
	if in.Source == in.Dest {
		return Result{}, ErrSameAccount
	}
	amount, desc, key, err := s.prepare(ctx, in.Amount, in.Currency, in.Description, in.IdempotencyKey,
		"/v1/transfers", in.Source.String(), in.Dest.String())
	if err != nil {
		return Result{}, err
	}

	// A repeat of a finished request is answered from the stored outcome: no rate lookup,
	// no locks. (Concurrent first attempts both miss here; Execute makes exactly one win.)
	if res, found, err := s.store.Replay(ctx, key); found || err != nil {
		return res, err
	}

	// Learn the currencies without locking, so the rate can be fetched OUTSIDE the database
	// transaction: row locks are never held across network calls. An account's currency
	// never changes, so what we read here is still true under lock.
	cur, err := s.store.AccountCurrencies(ctx, in.Source, in.Dest)
	if err != nil {
		return Result{}, err
	}
	srcCur, dstCur := cur[in.Source], cur[in.Dest]
	cmd := Command{Type: TypeTransfer, Source: in.Source, Dest: in.Dest, Amount: amount, Description: desc}

	if srcCur != amount.Currency {
		return Result{}, fmt.Errorf("%w: request is in %s but the source account is %s",
			ErrCurrencyMismatch, amount.Currency.Code, srcCur.Code)
	}
	if dstCur != srcCur {
		conv, err := s.convert(ctx, amount, dstCur)
		if err != nil {
			return Result{}, err
		}
		cmd.FX = conv
	}
	return s.run(ctx, cmd, key)
}

// convert converts amount into dest at the current rate, rounding half-even.
func (s *Service) convert(ctx context.Context, amount money.Amount, dest money.Currency) (*Conversion, error) {
	rate, err := s.rates.Rate(ctx, amount.Currency.Code, dest.Code)
	if err != nil {
		return nil, err
	}
	converted, err := money.Convert(amount, dest, rate.Value)
	if err != nil {
		return nil, err
	}
	if !converted.IsPositive() {
		return nil, fmt.Errorf("%w: %s %s is worth less than the smallest unit of %s",
			ErrAmountTooSmall, amount, amount.Currency.Code, dest.Code)
	}
	return &Conversion{
		FXInfo: FXInfo{Rate: rate.Value, Base: rate.Base, Quote: rate.Quote, Source: rate.Source, AsOf: rate.AsOf},
		Dest:   converted,
	}, nil
}

// Quote is a non-binding conversion preview.
type Quote struct {
	Source money.Amount
	Dest   money.Amount
	FXInfo
}

// Quote previews what converting amount (a decimal string in sourceCode) into destCode
// would yield right now. It moves nothing and reserves nothing.
func (s *Service) Quote(ctx context.Context, sourceCode, destCode, amountStr string) (Quote, error) {
	src, err := s.currencies.Currency(ctx, sourceCode)
	if err != nil {
		return Quote{}, err
	}
	dst, err := s.currencies.Currency(ctx, destCode)
	if err != nil {
		return Quote{}, err
	}
	amount, err := money.Parse(amountStr, src)
	if err != nil {
		return Quote{}, err
	}
	if !amount.IsPositive() {
		return Quote{}, fmt.Errorf("%w: amount must be greater than zero", money.ErrInvalidAmount)
	}
	if src == dst {
		return Quote{Source: amount, Dest: amount, FXInfo: FXInfo{Rate: decimal.NewFromInt(1), Base: src.Code, Quote: dst.Code, Source: "identity"}}, nil
	}
	conv, err := s.convert(ctx, amount, dst)
	if err != nil {
		return Quote{}, err
	}
	return Quote{Source: amount, Dest: conv.Dest, FXInfo: conv.FXInfo}, nil
}

// Rate returns the current exchange rate for a pair of enabled currencies.
func (s *Service) Rate(ctx context.Context, base, quote string) (fx.Rate, error) {
	for _, c := range []string{base, quote} {
		if _, err := s.currencies.Currency(ctx, c); err != nil {
			return fx.Rate{}, err
		}
	}
	return s.rates.Rate(ctx, base, quote)
}

// Deposit adds money to an account from outside the system.
func (s *Service) Deposit(ctx context.Context, in FundingInput) (res Result, err error) {
	defer observe(TypeDeposit, time.Now(), &res, &err)
	amount, desc, key, err := s.prepare(ctx, in.Amount, in.Currency, in.Description, in.IdempotencyKey,
		"/v1/deposits", in.Account.String())
	if err != nil {
		return Result{}, err
	}
	return s.run(ctx, Command{Type: TypeDeposit, Source: uuid.Nil, Dest: in.Account, Amount: amount, Description: desc}, key)
}

// Withdraw removes money from an account to outside the system.
func (s *Service) Withdraw(ctx context.Context, in FundingInput) (res Result, err error) {
	defer observe(TypeWithdrawal, time.Now(), &res, &err)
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
// so the same key with any different value is rejected as a reuse. It deliberately does not
// cover the exchange rate: that is chosen by the server, not requested by the client.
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

// observe records the outcome and duration of a money-movement request.
func observe(t Type, start time.Time, res *Result, err *error) {
	metrics.TransferDuration.WithLabelValues(string(t)).Observe(time.Since(start).Seconds())
	metrics.Transfers.WithLabelValues(string(t), outcome(*res, *err)).Inc()
}

func outcome(res Result, err error) string {
	var rej *Rejection
	switch {
	case err == nil && res.Replayed:
		return "replayed"
	case err == nil:
		return "completed"
	case errors.As(err, &rej):
		return "rejected"
	case errors.Is(err, fx.ErrUnavailable):
		return "unavailable"
	case errors.Is(err, account.ErrValidation), errors.Is(err, account.ErrNotFound),
		errors.Is(err, account.ErrUnsupportedCurrency), errors.Is(err, idempotency.ErrKeyReused),
		errors.Is(err, money.ErrInvalidAmount), errors.Is(err, money.ErrOverflow),
		errors.Is(err, ErrSameAccount), errors.Is(err, ErrCurrencyMismatch), errors.Is(err, ErrAmountTooSmall):
		return "invalid"
	}
	return "error"
}
