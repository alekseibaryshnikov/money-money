package account

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/alekseibaryshnikov/money-money/internal/idempotency"
	"github.com/alekseibaryshnikov/money-money/internal/money"
)

// Store is the persistence the service needs.
type Store interface {
	// Currency returns an enabled currency, or ErrUnsupportedCurrency.
	Currency(ctx context.Context, code string) (money.Currency, error)
	// EnabledCurrencies lists enabled currencies ordered by code.
	EnabledCurrencies(ctx context.Context) ([]money.Currency, error)
	// Create inserts a. With a non-nil key the operation is idempotent: a repeat of the
	// same request returns the account created the first time, and a different request
	// under the same key fails with idempotency.ErrKeyReused.
	Create(ctx context.Context, a Account, key *idempotency.Key) (Account, error)
	// Get returns a customer account or ErrNotFound.
	Get(ctx context.Context, id uuid.UUID) (Account, error)
	// List returns up to f.Limit customer accounts, newest first, strictly after f.After.
	List(ctx context.Context, f ListFilter) ([]Account, error)
	// Update locks the account row, passes its current state to fn, and persists the
	// result (bumping version) unless fn returns it unchanged. ErrNotFound if missing.
	Update(ctx context.Context, id uuid.UUID, fn func(cur Account) (Account, error)) (Account, error)
}

// ListFilter selects accounts. Zero values mean "no filter".
type ListFilter struct {
	Currency string
	Status   Status
	OwnerRef string
	After    uuid.UUID // exclusive cursor; uuid.Nil = from the newest
	Limit    int
}

// Service implements the account use cases.
type Service struct {
	store Store
	now   func() time.Time
}

// NewService builds a Service.
func NewService(store Store) *Service {
	return &Service{store: store, now: time.Now}
}

// CreateParams are the inputs of Create.
type CreateParams struct {
	Currency       string
	Label          *string
	OwnerRef       *string
	IdempotencyKey string // optional
}

// Create opens a new account with a zero balance.
func (s *Service) Create(ctx context.Context, p CreateParams) (Account, error) {
	cur, err := s.store.Currency(ctx, p.Currency)
	if err != nil {
		return Account{}, err
	}
	if err := checkText("label", p.Label); err != nil {
		return Account{}, err
	}
	if err := checkText("owner_ref", p.OwnerRef); err != nil {
		return Account{}, err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return Account{}, fmt.Errorf("generate id: %w", err)
	}
	a := Account{
		ID:       id,
		Balance:  money.Amount{Currency: cur},
		Status:   StatusActive,
		Label:    normalize(p.Label),
		OwnerRef: normalize(p.OwnerRef),
		Version:  1,
	}

	var key *idempotency.Key
	if p.IdempotencyKey != "" {
		if len(p.IdempotencyKey) > idempotency.MaxKeyLength {
			return Account{}, validation("Idempotency-Key is longer than 255 characters")
		}
		fp, _ := json.Marshal([]*string{&p.Currency, a.Label, a.OwnerRef})
		key = &idempotency.Key{
			Value: p.IdempotencyKey,
			Hash:  idempotency.Hash("POST", "/v1/accounts", string(fp)),
		}
	}
	return s.store.Create(ctx, a, key)
}

// Get returns one account.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (Account, error) {
	return s.store.Get(ctx, id)
}

// Page is one page of accounts. Next is uuid.Nil on the last page.
type Page struct {
	Items []Account
	Next  uuid.UUID
}

// List returns a page of accounts, newest first. f.Limit must be 1..200.
func (s *Service) List(ctx context.Context, f ListFilter) (Page, error) {
	if f.Limit < 1 || f.Limit > 200 {
		return Page{}, validation("limit must be between 1 and 200")
	}
	if f.Status != "" && !f.Status.Valid() {
		return Page{}, validation("unknown status")
	}
	if f.Currency != "" && (len(f.Currency) != 3 || strings.ToUpper(f.Currency) != f.Currency) {
		return Page{}, validation("currency must be a three-letter uppercase code")
	}
	probe := f
	probe.Limit = f.Limit + 1 // one extra row tells us whether another page exists
	items, err := s.store.List(ctx, probe)
	if err != nil {
		return Page{}, err
	}
	page := Page{Items: items}
	if len(items) > f.Limit {
		page.Items = items[:f.Limit]
		page.Next = page.Items[f.Limit-1].ID
	}
	return page, nil
}

// Update applies patch if the stored version equals expectedVersion.
func (s *Service) Update(ctx context.Context, id uuid.UUID, expectedVersion int64, p Patch) (Account, error) {
	return s.store.Update(ctx, id, func(cur Account) (Account, error) {
		if cur.Version != expectedVersion {
			return Account{}, ErrVersionConflict
		}
		return cur.Apply(p)
	})
}

// Close closes the account. It is idempotent and only allowed at a zero balance.
func (s *Service) Close(ctx context.Context, id uuid.UUID) error {
	_, err := s.store.Update(ctx, id, func(cur Account) (Account, error) {
		return cur.Close(s.now().UTC())
	})
	return err
}

// Currencies lists enabled currencies.
func (s *Service) Currencies(ctx context.Context) ([]money.Currency, error) {
	return s.store.EnabledCurrencies(ctx)
}
