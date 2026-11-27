package httpapi_test

import (
	"strings"
	"sync"
	"testing"
)

func (e *env) deposit(accountID, amount, key string) resp {
	e.t.Helper()
	return e.do("POST", "/v1/deposits", map[string]any{"account_id": accountID, "amount": amount, "currency": "USD"}, "Idempotency-Key", key)
}

func (e *env) send(from, to, amount, key string) resp {
	e.t.Helper()
	return e.do("POST", "/v1/transfers", map[string]any{
		"source_account_id": from, "dest_account_id": to, "amount": amount, "currency": "USD", "description": "dinner",
	}, "Idempotency-Key", key)
}

func (e *env) balanceOf(accountID string) string {
	e.t.Helper()
	return e.do("GET", "/v1/accounts/"+accountID, nil).body["balance"].(string)
}

func TestTransferEndToEnd(t *testing.T) {
	e := newEnv(t)
	john := id(e.create(map[string]any{"currency": "USD"}))
	sara := id(e.create(map[string]any{"currency": "USD"}))

	d := e.deposit(john, "500.00", "dep-1")
	d.wantStatus(t, 201)
	if d.body["type"] != "deposit" || d.body["status"] != "completed" || d.body["fx"] != nil {
		t.Fatalf("deposit: %s", d.raw)
	}
	if dest := d.body["destination"].(map[string]any); dest["account_id"] != john || dest["amount"] != "500.00" || dest["currency"] != "USD" {
		t.Fatalf("deposit destination: %s", d.raw)
	}

	r := e.send(john, sara, "125.50", "tx-1")
	r.wantStatus(t, 201)
	src, dst := r.body["source"].(map[string]any), r.body["destination"].(map[string]any)
	if r.body["type"] != "transfer" || src["account_id"] != john || dst["account_id"] != sara ||
		src["amount"] != "125.50" || dst["amount"] != "125.50" || r.body["description"] != "dinner" || r.body["id"] == "" {
		t.Fatalf("transfer: %s", r.raw)
	}
	if e.balanceOf(john) != "374.50" || e.balanceOf(sara) != "125.50" {
		t.Fatalf("balances john=%s sara=%s", e.balanceOf(john), e.balanceOf(sara))
	}

	w := e.do("POST", "/v1/withdrawals", map[string]any{"account_id": sara, "amount": "25.50", "currency": "USD"}, "Idempotency-Key", "wd-1")
	w.wantStatus(t, 201)
	if w.body["type"] != "withdrawal" || e.balanceOf(sara) != "100.00" {
		t.Fatalf("withdrawal: %s / sara=%s", w.raw, e.balanceOf(sara))
	}
}

func TestTransferReplay(t *testing.T) {
	e := newEnv(t)
	a, b := id(e.create(map[string]any{"currency": "USD"})), id(e.create(map[string]any{"currency": "USD"}))
	e.deposit(a, "100.00", "d").wantStatus(t, 201)

	first := e.send(a, b, "10.00", "same")
	first.wantStatus(t, 201)
	if first.header.Get("Idempotent-Replay") != "" {
		t.Error("the first response must not be marked as a replay")
	}
	again := e.send(a, b, "10.00", "same")
	again.wantStatus(t, 200)
	if again.header.Get("Idempotent-Replay") != "true" {
		t.Errorf("Idempotent-Replay = %q", again.header.Get("Idempotent-Replay"))
	}
	if again.body["id"] != first.body["id"] || again.body["created_at"] != first.body["created_at"] {
		t.Fatalf("replay differs:\n%s\n%s", first.raw, again.raw)
	}
	if e.balanceOf(a) != "90.00" || e.balanceOf(b) != "10.00" {
		t.Fatalf("money moved more than once: a=%s b=%s", e.balanceOf(a), e.balanceOf(b))
	}

	e.send(a, b, "11.00", "same").wantProblem(t, 409, "idempotency_key_reused")
	e.deposit(a, "10.00", "same").wantProblem(t, 409, "idempotency_key_reused")
}

func TestTransferConcurrentReplayOverHTTP(t *testing.T) {
	e := newEnv(t)
	a, b := id(e.create(map[string]any{"currency": "USD"})), id(e.create(map[string]any{"currency": "USD"}))
	e.deposit(a, "100.00", "d").wantStatus(t, 201)

	var wg sync.WaitGroup
	statuses := make([]int, 30)
	for i := range statuses {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses[i] = e.send(a, b, "10.00", "burst").status
		}()
	}
	wg.Wait()
	created, replays := 0, 0
	for _, s := range statuses {
		switch s {
		case 201:
			created++
		case 200:
			replays++
		default:
			t.Errorf("unexpected status %d", s)
		}
	}
	if created != 1 || replays != 29 {
		t.Errorf("created=%d replays=%d, want 1 / 29", created, replays)
	}
	if e.balanceOf(a) != "90.00" {
		t.Errorf("a = %s", e.balanceOf(a))
	}
}

func TestTransferErrors(t *testing.T) {
	e := newEnv(t)
	e.enable("EUR")
	a, b := id(e.create(map[string]any{"currency": "USD"})), id(e.create(map[string]any{"currency": "USD"}))
	eur := id(e.create(map[string]any{"currency": "EUR"}))
	e.do("POST", "/v1/deposits", map[string]any{"account_id": eur, "amount": "1.00", "currency": "USD"}, "Idempotency-Key", "k0").
		wantProblem(t, 422, "currency_mismatch")
	e.deposit(a, "50.00", "d").wantStatus(t, 201)
	missing := "00000000-0000-7000-8000-000000000000"

	e.send(a, b, "50.01", "k1").wantProblem(t, 422, "insufficient_funds")
	e.send(a, a, "1.00", "k2").wantProblem(t, 422, "same_account")
	e.send(a, missing, "1.00", "k3").wantProblem(t, 404, "account_not_found")
	e.send(missing, a, "1.00", "k4").wantProblem(t, 404, "account_not_found")
	e.send(a, b, "0.00", "k5").wantProblem(t, 400, "invalid_amount")
	e.send(a, b, "-5.00", "k6").wantProblem(t, 400, "invalid_amount")
	e.send(a, b, "1.001", "k7").wantProblem(t, 400, "invalid_amount")
	e.send(a, b, "ten", "k8").wantProblem(t, 400, "invalid_amount")

	r := e.do("POST", "/v1/transfers", map[string]any{"source_account_id": a, "dest_account_id": b, "amount": "1.00", "currency": "EUR"}, "Idempotency-Key", "k10")
	r.wantProblem(t, 422, "currency_mismatch")
	r = e.do("POST", "/v1/transfers", map[string]any{"source_account_id": a, "dest_account_id": b, "amount": "1.00", "currency": "XXX"}, "Idempotency-Key", "k11")
	r.wantProblem(t, 400, "unsupported_currency")

	// Idempotency-Key is mandatory and bounded
	e.do("POST", "/v1/transfers", map[string]any{"source_account_id": a, "dest_account_id": b, "amount": "1.00", "currency": "USD"}).
		wantProblem(t, 400, "validation_failed")
	e.send(a, b, "1.00", strings.Repeat("k", 256)).wantProblem(t, 400, "validation_failed")
	e.do("POST", "/v1/transfers", `{broken`, "Idempotency-Key", "k12").wantProblem(t, 400, "validation_failed")
	e.do("POST", "/v1/transfers", map[string]any{"source_account_id": "nope", "dest_account_id": b, "amount": "1.00", "currency": "USD"}, "Idempotency-Key", "k13").
		wantProblem(t, 400, "validation_failed")

	// frozen accounts can neither send nor receive
	e.do("PATCH", "/v1/accounts/"+b, map[string]any{"status": "frozen"}, "If-Match", `"1"`).wantStatus(t, 200)
	e.send(a, b, "1.00", "k14").wantProblem(t, 422, "account_not_active")
	e.send(b, a, "1.00", "k15").wantProblem(t, 422, "account_not_active")
	e.deposit(b, "1.00", "k16").wantProblem(t, 422, "account_not_active")

	// withdrawals cannot overdraw
	e.do("POST", "/v1/withdrawals", map[string]any{"account_id": a, "amount": "50.01", "currency": "USD"}, "Idempotency-Key", "k17").
		wantProblem(t, 422, "insufficient_funds")

	if e.balanceOf(a) != "50.00" || e.balanceOf(b) != "0.00" {
		t.Fatalf("refused requests changed balances: a=%s b=%s", e.balanceOf(a), e.balanceOf(b))
	}
}

func TestRefusalIsReplayedOverHTTP(t *testing.T) {
	e := newEnv(t)
	a, b := id(e.create(map[string]any{"currency": "USD"})), id(e.create(map[string]any{"currency": "USD"}))
	e.send(a, b, "5.00", "same").wantProblem(t, 422, "insufficient_funds")
	e.deposit(a, "100.00", "d").wantStatus(t, 201)
	e.send(a, b, "5.00", "same").wantProblem(t, 422, "insufficient_funds") // same key, same answer
	e.send(a, b, "5.00", "fresh").wantStatus(t, 201)                       // new key, new request
}

func TestClosedAccountCannotBeFundedOrSpent(t *testing.T) {
	e := newEnv(t)
	a, b := id(e.create(map[string]any{"currency": "USD"})), id(e.create(map[string]any{"currency": "USD"}))
	e.do("DELETE", "/v1/accounts/"+b, nil).wantStatus(t, 204)
	e.deposit(b, "1.00", "x").wantProblem(t, 422, "account_not_active")
	e.deposit(a, "10.00", "y").wantStatus(t, 201)
	e.send(a, b, "1.00", "z").wantProblem(t, 422, "account_not_active")
}
