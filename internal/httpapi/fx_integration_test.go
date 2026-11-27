package httpapi_test

import (
	"testing"
)

func (e *env) enableAll() {
	for _, c := range []string{"EUR", "GBP", "JPY", "KWD"} {
		e.enable(c)
	}
}

func TestCrossCurrencyTransferOverHTTP(t *testing.T) {
	e := newEnv(t)
	e.enableAll()
	john := id(e.create(map[string]any{"currency": "USD", "label": "John"}))
	sara := id(e.create(map[string]any{"currency": "EUR", "label": "Sara"}))
	e.deposit(john, "500.00", "d1").wantStatus(t, 201)

	r := e.send(john, sara, "100.00", "fx-1")
	r.wantStatus(t, 201)
	dst := r.body["destination"].(map[string]any)
	if dst["amount"] != "92.00" || dst["currency"] != "EUR" {
		t.Fatalf("destination: %s", r.raw)
	}
	fxb, ok := r.body["fx"].(map[string]any)
	if !ok || fxb["rate"] != "0.919963201472" || fxb["base"] != "USD" || fxb["quote"] != "EUR" ||
		fxb["source"] != "fake-bank" || fxb["as_of"] == nil {
		t.Fatalf("fx block: %s", r.raw)
	}
	if e.balanceOf(john) != "400.00" || e.balanceOf(sara) != "92.00" {
		t.Fatalf("john=%s sara=%s", e.balanceOf(john), e.balanceOf(sara))
	}

	// replay: same conversion, even after the market moved
	e.rates.SetRate("USD", "2")
	again := e.send(john, sara, "100.00", "fx-1")
	again.wantStatus(t, 200)
	if again.body["fx"].(map[string]any)["rate"] != "0.919963201472" {
		t.Fatalf("replay re-priced the transfer: %s", again.raw)
	}

	// same-currency transfers have no fx block
	other := id(e.create(map[string]any{"currency": "USD"}))
	if s := e.send(john, other, "1.00", "same-1"); s.status != 201 || s.body["fx"] != nil {
		t.Fatalf("same-currency fx block: %s", s.raw)
	}
}

func TestFXErrorsOverHTTP(t *testing.T) {
	e := newEnv(t)
	e.enableAll()
	usd := id(e.create(map[string]any{"currency": "USD"}))
	eur := id(e.create(map[string]any{"currency": "EUR"}))
	kwd := id(e.create(map[string]any{"currency": "KWD"}))
	jpy := id(e.create(map[string]any{"currency": "JPY"}))
	e.deposit(usd, "100.00", "d1").wantStatus(t, 201)
	e.do("POST", "/v1/deposits", map[string]any{"account_id": kwd, "amount": "1.000", "currency": "KWD"}, "Idempotency-Key", "d2").wantStatus(t, 201)

	e.do("POST", "/v1/transfers", map[string]any{"source_account_id": kwd, "dest_account_id": jpy, "amount": "0.001", "currency": "KWD"}, "Idempotency-Key", "k1").
		wantProblem(t, 422, "amount_too_small")

	e.rates.Outage()
	e.send(usd, eur, "1.00", "k2").wantProblem(t, 503, "fx_rate_unavailable")
	e.do("GET", "/v1/fx/rates?base=USD&quote=EUR", nil).wantProblem(t, 503, "fx_rate_unavailable")
	e.rates.Restore()
	e.send(usd, eur, "1.00", "k2").wantStatus(t, 201) // the failed attempt did not consume the key
}

func TestFXEndpoints(t *testing.T) {
	e := newEnv(t)
	e.enableAll()

	r := e.do("GET", "/v1/fx/rates?base=USD&quote=JPY", nil)
	r.wantStatus(t, 200)
	if r.body["rate"] != "150.137994480221" || r.body["base"] != "USD" || r.body["quote"] != "JPY" || r.body["source"] != "fake-bank" {
		t.Fatalf("rate: %s", r.raw)
	}

	q := e.do("GET", "/v1/fx/quote?source_currency=USD&dest_currency=KWD&amount=10.00", nil)
	q.wantStatus(t, 200)
	if q.body["source_amount"] != "10.00" || q.body["dest_amount"] != "3.077" || q.body["dest_currency"] != "KWD" ||
		q.body["rate"] != "0.307727690892" || q.body["source"] != "fake-bank" {
		t.Fatalf("quote: %s", q.raw)
	}

	e.do("GET", "/v1/fx/quote?source_currency=USD&dest_currency=EUR&amount=1.001", nil).wantProblem(t, 400, "invalid_amount")
	e.do("GET", "/v1/fx/quote?source_currency=USD&dest_currency=XXX&amount=1", nil).wantProblem(t, 400, "unsupported_currency")
	e.do("GET", "/v1/fx/rates?base=USD", nil).wantProblem(t, 400, "validation_failed")
}
