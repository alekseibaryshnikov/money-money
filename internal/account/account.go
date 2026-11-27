// Package account is the account domain: what an account is, which changes are legal,
// and the service that applies them. Persistence lives behind the Store interface.
package account

import (
	"errors"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/alekseibaryshnikov/money-money/internal/money"
)

// Domain errors. Use errors.Is.
var (
	ErrNotFound            = errors.New("account not found")
	ErrVersionConflict     = errors.New("account was modified by someone else")
	ErrNotEmpty            = errors.New("account balance is not zero")
	ErrNotActive           = errors.New("account is closed")
	ErrUnsupportedCurrency = errors.New("unsupported currency")
	ErrValidation          = errors.New("validation failed")
)

// MaxTextLength bounds label and owner_ref (in characters).
const MaxTextLength = 128

// Status is the account lifecycle state: active <-> frozen -> closed (terminal).
type Status string

const (
	StatusActive Status = "active"
	StatusFrozen Status = "frozen"
	StatusClosed Status = "closed"
)

// Valid reports whether s is a known status.
func (s Status) Valid() bool {
	return s == StatusActive || s == StatusFrozen || s == StatusClosed
}

// Account is a customer account. Balance carries the currency.
type Account struct {
	ID        uuid.UUID
	Balance   money.Amount
	Status    Status
	Label     *string
	OwnerRef  *string // opaque reference owned by the caller, never personal data
	Version   int64
	CreatedAt time.Time
	UpdatedAt time.Time
	ClosedAt  *time.Time
}

// Currency returns the account's currency.
func (a Account) Currency() money.Currency { return a.Balance.Currency }

// Patch describes an update. A nil field leaves the value unchanged; for the text
// fields, a non-nil pointer to "" clears the value.
type Patch struct {
	Label    *string
	OwnerRef *string
	Status   *Status // only StatusActive or StatusFrozen
}

// Apply returns the account after patch, enforcing the lifecycle rules.
// Setting a status the account already has is a no-op, not an error.
func (a Account) Apply(p Patch) (Account, error) {
	if a.Status == StatusClosed {
		return Account{}, ErrNotActive
	}
	if p.Status != nil && *p.Status != StatusActive && *p.Status != StatusFrozen {
		return Account{}, validation("status must be active or frozen; use DELETE to close")
	}
	if err := checkText("label", p.Label); err != nil {
		return Account{}, err
	}
	if err := checkText("owner_ref", p.OwnerRef); err != nil {
		return Account{}, err
	}
	if p.Label != nil {
		a.Label = normalize(p.Label)
	}
	if p.OwnerRef != nil {
		a.OwnerRef = normalize(p.OwnerRef)
	}
	if p.Status != nil {
		a.Status = *p.Status
	}
	return a, nil
}

// Close returns the account closed at now. Closing a closed account is a no-op.
// A closed account must hold exactly zero.
func (a Account) Close(now time.Time) (Account, error) {
	if a.Status == StatusClosed {
		return a, nil
	}
	if !a.Balance.IsZero() {
		return Account{}, ErrNotEmpty
	}
	a.Status = StatusClosed
	a.ClosedAt = &now
	return a, nil
}

type validationError struct{ msg string }

func (e validationError) Error() string { return e.msg }
func (validationError) Unwrap() error   { return ErrValidation }

func validation(msg string) error { return validationError{msg} }

// Invalid builds an error that matches ErrValidation, for other packages' input checks.
func Invalid(msg string) error { return validationError{msg} }

func checkText(field string, s *string) error {
	if s != nil && utf8.RuneCountInString(*s) > MaxTextLength {
		return validation(field + " is longer than 128 characters")
	}
	return nil
}

// normalize turns an empty string into nil so "" and absent mean the same thing.
func normalize(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}
	return s
}
