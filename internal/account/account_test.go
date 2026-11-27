package account

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/alekseibaryshnikov/money-money/internal/money"
)

var usd = money.Currency{Code: "USD", MinorUnits: 2}

func str(s string) *string { return &s }
func st(s Status) *Status  { return &s }

func newAcct(balance int64) Account {
	return Account{Balance: money.Amount{Minor: balance, Currency: usd}, Status: StatusActive, Version: 1}
}

func TestApplyTransitions(t *testing.T) {
	a := newAcct(0)

	frozen, err := a.Apply(Patch{Status: st(StatusFrozen)})
	if err != nil || frozen.Status != StatusFrozen {
		t.Fatalf("freeze: %v %v", frozen.Status, err)
	}
	back, err := frozen.Apply(Patch{Status: st(StatusActive)})
	if err != nil || back.Status != StatusActive {
		t.Fatalf("unfreeze: %v %v", back.Status, err)
	}
	// same status is a no-op, not an error
	same, err := a.Apply(Patch{Status: st(StatusActive)})
	if err != nil || same.Status != StatusActive {
		t.Fatalf("no-op: %v %v", same.Status, err)
	}
	// closing through Patch is not allowed
	if _, err := a.Apply(Patch{Status: st(StatusClosed)}); !errors.Is(err, ErrValidation) {
		t.Fatalf("close via patch: %v", err)
	}
	if _, err := a.Apply(Patch{Status: st("bogus")}); !errors.Is(err, ErrValidation) {
		t.Fatalf("bogus status: %v", err)
	}
}

func TestApplyClosedIsTerminal(t *testing.T) {
	closed, err := newAcct(0).Close(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []Patch{{Label: str("x")}, {Status: st(StatusActive)}} {
		if _, err := closed.Apply(p); !errors.Is(err, ErrNotActive) {
			t.Fatalf("patch %+v on closed: %v", p, err)
		}
	}
}

func TestApplyText(t *testing.T) {
	a := newAcct(0)
	a.Label = str("old")

	got, _ := a.Apply(Patch{Label: str("new")})
	if *got.Label != "new" {
		t.Fatalf("label = %q", *got.Label)
	}
	got, _ = a.Apply(Patch{Label: str("")}) // "" clears
	if got.Label != nil {
		t.Fatalf("label not cleared: %q", *got.Label)
	}
	got, _ = a.Apply(Patch{}) // nil leaves unchanged
	if *got.Label != "old" {
		t.Fatalf("label changed: %q", *got.Label)
	}
	long := strings.Repeat("é", MaxTextLength+1) // counted in characters, not bytes
	if _, err := a.Apply(Patch{OwnerRef: &long}); !errors.Is(err, ErrValidation) {
		t.Fatalf("long owner_ref: %v", err)
	}
	ok := strings.Repeat("é", MaxTextLength)
	if _, err := a.Apply(Patch{OwnerRef: &ok}); err != nil {
		t.Fatalf("128 chars rejected: %v", err)
	}
}

func TestClose(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

	if _, err := newAcct(1).Close(now); !errors.Is(err, ErrNotEmpty) {
		t.Fatalf("non-empty: %v", err)
	}
	closed, err := newAcct(0).Close(now)
	if err != nil || closed.Status != StatusClosed || closed.ClosedAt == nil || !closed.ClosedAt.Equal(now) {
		t.Fatalf("close: %+v %v", closed, err)
	}
	again, err := closed.Close(now.Add(time.Hour)) // idempotent: keeps the original timestamp
	if err != nil || !again.ClosedAt.Equal(now) {
		t.Fatalf("second close: %+v %v", again, err)
	}
}
