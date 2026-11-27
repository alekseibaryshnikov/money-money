package ledger

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/alekseibaryshnikov/money-money/internal/account"
	"github.com/alekseibaryshnikov/money-money/internal/money"
)

var (
	usd = money.Currency{Code: "USD", MinorUnits: 2}
	eur = money.Currency{Code: "EUR", MinorUnits: 2}
)

func acct(balance int64, status account.Status, c money.Currency) AccountState {
	return AccountState{ID: uuid.New(), Currency: c, Balance: balance, Status: status}
}

func system(c money.Currency) AccountState {
	return AccountState{ID: uuid.New(), System: true, Currency: c, Status: account.StatusActive}
}

func cmd(t Type, minor int64, c money.Currency) Command {
	return Command{Type: t, Amount: money.Amount{Minor: minor, Currency: c}}
}

func TestDecideTransfer(t *testing.T) {
	src, dst := acct(1000, account.StatusActive, usd), acct(0, account.StatusActive, usd)
	ps, err := decide(cmd(TypeTransfer, 400, usd), src, dst)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 2 ||
		ps[0].AccountID != src.ID || ps[0].Amount.Minor != -400 ||
		ps[1].AccountID != dst.ID || ps[1].Amount.Minor != 400 {
		t.Fatalf("postings: %+v", ps)
	}
	if sum := ps[0].Amount.Minor + ps[1].Amount.Minor; sum != 0 {
		t.Fatalf("postings do not sum to zero: %d", sum)
	}
}

func TestDecideExactBalanceIsEnough(t *testing.T) {
	src, dst := acct(500, account.StatusActive, usd), acct(0, account.StatusActive, usd)
	if _, err := decide(cmd(TypeTransfer, 500, usd), src, dst); err != nil {
		t.Fatalf("spending the exact balance must work: %v", err)
	}
	var rej *Rejection
	if _, err := decide(cmd(TypeTransfer, 501, usd), src, dst); !errors.As(err, &rej) || rej.Kind != RejectInsufficientFunds {
		t.Fatalf("one cent too many: %v", err)
	}
}

func TestDecideRejectsInactiveAccounts(t *testing.T) {
	active := acct(1000, account.StatusActive, usd)
	for _, st := range []account.Status{account.StatusFrozen, account.StatusClosed} {
		bad := acct(1000, st, usd)
		for name, pair := range map[string][2]AccountState{"source": {bad, active}, "destination": {active, bad}} {
			var rej *Rejection
			_, err := decide(cmd(TypeTransfer, 1, usd), pair[0], pair[1])
			if !errors.As(err, &rej) || rej.Kind != RejectAccountNotActive {
				t.Errorf("%s %s: %v", name, st, err)
			}
		}
	}
}

func TestDecideDeposit(t *testing.T) {
	ext, dst := system(usd), acct(0, account.StatusActive, usd)
	// the outside world has no balance and can always fund a deposit
	ps, err := decide(cmd(TypeDeposit, 12345, usd), ext, dst)
	if err != nil {
		t.Fatal(err)
	}
	if !ps[0].System || ps[0].Amount.Minor != -12345 || ps[1].System || ps[1].Amount.Minor != 12345 {
		t.Fatalf("postings: %+v", ps)
	}
	// a frozen account cannot receive a deposit
	var rej *Rejection
	if _, err := decide(cmd(TypeDeposit, 1, usd), ext, acct(0, account.StatusFrozen, usd)); !errors.As(err, &rej) {
		t.Fatalf("frozen deposit: %v", err)
	}
}

func TestDecideWithdrawal(t *testing.T) {
	src, ext := acct(1000, account.StatusActive, usd), system(usd)
	if _, err := decide(cmd(TypeWithdrawal, 1000, usd), src, ext); err != nil {
		t.Fatal(err)
	}
	var rej *Rejection
	if _, err := decide(cmd(TypeWithdrawal, 1001, usd), src, ext); !errors.As(err, &rej) || rej.Kind != RejectInsufficientFunds {
		t.Fatalf("overdraw: %v", err)
	}
}

func TestDecideCurrencyChecks(t *testing.T) {
	usdA, usdB, eurA := acct(1000, account.StatusActive, usd), acct(0, account.StatusActive, usd), acct(0, account.StatusActive, eur)

	// request currency differs from the source account's
	if _, err := decide(cmd(TypeTransfer, 1, eur), usdA, usdB); !errors.Is(err, ErrCurrencyMismatch) {
		t.Errorf("wrong request currency: %v", err)
	}
	// cross-currency transfer without a conversion is a programming error, not a client error
	if _, err := decide(cmd(TypeTransfer, 1, usd), usdA, eurA); err == nil || errors.Is(err, ErrCurrencyMismatch) {
		t.Errorf("cross-currency without conversion: %v", err)
	}
	// a deposit must be in the account's own currency
	if _, err := decide(cmd(TypeDeposit, 1, usd), system(usd), eurA); !errors.Is(err, ErrCurrencyMismatch) {
		t.Errorf("deposit into other currency: %v", err)
	}
	// currency problems win over balance problems (they are checked first)
	if _, err := decide(cmd(TypeTransfer, 99999, eur), usdA, usdB); !errors.Is(err, ErrCurrencyMismatch) {
		t.Errorf("order of checks: %v", err)
	}
}

// decide runs Decide for same-currency commands, which need no FX desk.
func decide(c Command, src, dst AccountState) ([]Posting, error) { return Decide(c, src, dst, nil) }

func TestRejectionIsAnError(t *testing.T) {
	var err error = &Rejection{RejectInsufficientFunds, "nope"}
	var rej *Rejection
	if !errors.As(err, &rej) || err.Error() != "insufficient_funds: nope" {
		t.Fatalf("got %q", err.Error())
	}
}
