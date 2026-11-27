package ledger

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/alekseibaryshnikov/money-money/internal/account"
	"github.com/alekseibaryshnikov/money-money/internal/money"
)

var jpy = money.Currency{Code: "JPY", MinorUnits: 0}

func fxCmd(minor int64, from money.Currency, destMinor int64, to money.Currency) Command {
	c := cmd(TypeTransfer, minor, from)
	c.FX = &Conversion{
		FXInfo: FXInfo{Rate: decimal.RequireFromString("0.92"), Base: from.Code, Quote: to.Code, Source: "test"},
		Dest:   money.Amount{Minor: destMinor, Currency: to},
	}
	return c
}

func TestDecideCrossCurrencyFourLegs(t *testing.T) {
	john, sara := acct(10000, account.StatusActive, usd), acct(0, account.StatusActive, eur)
	desk := &FXDesk{In: uuid.New(), Out: uuid.New()}

	ps, err := Decide(fxCmd(10000, usd, 9200, eur), john, sara, desk)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		id     uuid.UUID
		system bool
		minor  int64
		cur    string
	}{
		{john.ID, false, -10000, "USD"},
		{desk.In, true, 10000, "USD"},
		{desk.Out, true, -9200, "EUR"},
		{sara.ID, false, 9200, "EUR"},
	}
	if len(ps) != len(want) {
		t.Fatalf("got %d postings: %+v", len(ps), ps)
	}
	sums := map[string]int64{}
	for i, w := range want {
		p := ps[i]
		if p.AccountID != w.id || p.System != w.system || p.Amount.Minor != w.minor || p.Amount.Currency.Code != w.cur {
			t.Errorf("posting %d = %+v, want %+v", i, p, w)
		}
		sums[p.Amount.Currency.Code] += p.Amount.Minor
	}
	for c, s := range sums {
		if s != 0 {
			t.Errorf("%s does not sum to zero: %d", c, s)
		}
	}
}

func TestDecideCrossCurrencyRules(t *testing.T) {
	desk := &FXDesk{In: uuid.New(), Out: uuid.New()}
	john, sara := acct(10000, account.StatusActive, usd), acct(0, account.StatusActive, eur)

	// funds are checked in the source currency
	var rej *Rejection
	if _, err := Decide(fxCmd(10001, usd, 9201, eur), john, sara, desk); !errors.As(err, &rej) || rej.Kind != RejectInsufficientFunds {
		t.Errorf("insufficient: %v", err)
	}
	// the conversion must target the destination account's currency
	if _, err := Decide(fxCmd(100, usd, 15000, jpy), john, sara, desk); !errors.Is(err, ErrCurrencyMismatch) {
		t.Errorf("conversion to the wrong currency: %v", err)
	}
	// a zero conversion never reaches the ledger
	if _, err := Decide(fxCmd(100, usd, 0, eur), john, sara, desk); !errors.Is(err, ErrCurrencyMismatch) {
		t.Errorf("zero conversion: %v", err)
	}
	// deposits are never converted
	dep := fxCmd(100, usd, 92, eur)
	dep.Type = TypeDeposit
	if _, err := Decide(dep, system(usd), sara, desk); !errors.Is(err, ErrCurrencyMismatch) {
		t.Errorf("converted deposit: %v", err)
	}
	// frozen destination is refused before anything else happens
	frozen := acct(0, account.StatusFrozen, eur)
	if _, err := Decide(fxCmd(100, usd, 92, eur), john, frozen, desk); !errors.As(err, &rej) || rej.Kind != RejectAccountNotActive {
		t.Errorf("frozen destination: %v", err)
	}
}
