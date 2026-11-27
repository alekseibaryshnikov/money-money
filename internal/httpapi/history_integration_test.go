package httpapi_test

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

func items(t *testing.T, r resp) []map[string]any {
	t.Helper()
	r.wantStatus(t, 200)
	raw, ok := r.body["items"].([]any)
	if !ok {
		t.Fatalf("no items: %s", r.raw)
	}
	out := make([]map[string]any, len(raw))
	for i, it := range raw {
		out[i] = it.(map[string]any)
	}
	return out
}

func TestAccountHistory(t *testing.T) {
	e := newEnv(t)
	e.enableAll()
	john := id(e.create(map[string]any{"currency": "USD"}))
	sara := id(e.create(map[string]any{"currency": "EUR"}))
	bob := id(e.create(map[string]any{"currency": "USD"}))

	e.deposit(john, "500.00", "h1").wantStatus(t, 201)
	e.send(john, bob, "50.00", "h2").wantStatus(t, 201)
	e.send(john, sara, "100.00", "h3").wantStatus(t, 201) // 92.00 EUR
	e.do("POST", "/v1/withdrawals", map[string]any{"account_id": john, "amount": "10.00", "currency": "USD"}, "Idempotency-Key", "h4").wantStatus(t, 201)

	h := items(t, e.do("GET", "/v1/accounts/"+john+"/entries", nil))
	if len(h) != 4 {
		t.Fatalf("john has %d entries, want 4", len(h))
	}
	// newest first: withdrawal, fx transfer, transfer, deposit
	want := []struct{ typ, dir, amount, after string }{
		{"withdrawal", "debit", "10.00", "340.00"},
		{"transfer", "debit", "100.00", "350.00"},
		{"transfer", "debit", "50.00", "450.00"},
		{"deposit", "credit", "500.00", "500.00"},
	}
	for i, w := range want {
		g := h[i]
		if g["type"] != w.typ || g["direction"] != w.dir || g["amount"] != w.amount || g["balance_after"] != w.after || g["currency"] != "USD" {
			t.Errorf("entry %d = %v, want %+v", i, g, w)
		}
	}
	if h[0]["counterparty_account_id"] != nil || h[3]["counterparty_account_id"] != nil {
		t.Error("deposits and withdrawals have no counterparty (the outside world is not an account)")
	}
	if h[2]["counterparty_account_id"] != bob || h[2]["fx"] != nil {
		t.Errorf("same-currency transfer entry: %v", h[2])
	}
	fxDebit, _ := h[1]["fx"].(map[string]any)
	if h[1]["counterparty_account_id"] != sara || fxDebit == nil ||
		fxDebit["converted_amount"] != "92.00" || fxDebit["converted_currency"] != "EUR" || fxDebit["rate"] != "0.919963201472" {
		t.Errorf("sender's view of the conversion: %v", h[1])
	}

	// Sara sees the same transfer from the other side.
	sh := items(t, e.do("GET", "/v1/accounts/"+sara+"/entries", nil))
	if len(sh) != 1 {
		t.Fatalf("sara has %d entries", len(sh))
	}
	fxCredit, _ := sh[0]["fx"].(map[string]any)
	if sh[0]["direction"] != "credit" || sh[0]["amount"] != "92.00" || sh[0]["currency"] != "EUR" ||
		sh[0]["counterparty_account_id"] != john || fxCredit["converted_amount"] != "100.00" || fxCredit["converted_currency"] != "USD" {
		t.Errorf("recipient's view: %v", sh[0])
	}
	if sh[0]["transfer_id"] != h[1]["transfer_id"] {
		t.Error("both sides must reference the same transfer")
	}

	// filters
	if n := len(items(t, e.do("GET", "/v1/accounts/"+john+"/entries?direction=credit", nil))); n != 1 {
		t.Errorf("credits = %d", n)
	}
	if n := len(items(t, e.do("GET", "/v1/accounts/"+john+"/entries?direction=debit&type=transfer", nil))); n != 2 {
		t.Errorf("debit transfers = %d", n)
	}
	future := url.QueryEscape(time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	past := url.QueryEscape(time.Now().Add(-time.Hour).UTC().Format(time.RFC3339))
	if n := len(items(t, e.do("GET", "/v1/accounts/"+john+"/entries?from="+future, nil))); n != 0 {
		t.Errorf("from the future = %d", n)
	}
	if n := len(items(t, e.do("GET", "/v1/accounts/"+john+"/entries?from="+past+"&to="+future, nil))); n != 4 {
		t.Errorf("last hour = %d", n)
	}
}

func TestAccountHistoryPagination(t *testing.T) {
	e := newEnv(t)
	a := id(e.create(map[string]any{"currency": "USD"}))
	for i := 0; i < 7; i++ {
		e.deposit(a, "1.00", "p"+string(rune('a'+i))).wantStatus(t, 201)
	}
	seen := map[string]bool{}
	cursor, pages := "", 0
	for {
		path := "/v1/accounts/" + a + "/entries?limit=3"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		r := e.do("GET", path, nil)
		for _, it := range items(t, r) {
			if seen[it["entry_id"].(string)] {
				t.Fatalf("entry %v returned twice", it["entry_id"])
			}
			seen[it["entry_id"].(string)] = true
		}
		pages++
		next, _ := r.body["next_cursor"].(string)
		if next == "" {
			break
		}
		cursor = next
	}
	if len(seen) != 7 || pages != 3 {
		t.Fatalf("saw %d entries in %d pages, want 7 in 3", len(seen), pages)
	}
}

func TestAccountHistoryErrors(t *testing.T) {
	e := newEnv(t)
	a := id(e.create(map[string]any{"currency": "USD"}))
	e.do("GET", "/v1/accounts/00000000-0000-7000-8000-000000000000/entries", nil).wantProblem(t, 404, "account_not_found")
	e.do("GET", "/v1/accounts/"+a+"/entries?direction=sideways", nil).wantProblem(t, 400, "validation_failed")
	e.do("GET", "/v1/accounts/"+a+"/entries?type=gift", nil).wantProblem(t, 400, "validation_failed")
	e.do("GET", "/v1/accounts/"+a+"/entries?limit=0", nil).wantProblem(t, 400, "validation_failed")
	e.do("GET", "/v1/accounts/"+a+"/entries?cursor=bm9wZQ", nil).wantProblem(t, 400, "validation_failed") // "nope"
	now := url.QueryEscape(time.Now().UTC().Format(time.RFC3339))
	e.do("GET", "/v1/accounts/"+a+"/entries?from="+now+"&to="+now, nil).wantProblem(t, 400, "validation_failed")

	// closed accounts keep their history readable
	e.do("DELETE", "/v1/accounts/"+a, nil).wantStatus(t, 204)
	e.do("GET", "/v1/accounts/"+a+"/entries", nil).wantStatus(t, 200)
}

func TestTransferFeed(t *testing.T) {
	e := newEnv(t)
	e.enableAll()
	a := id(e.create(map[string]any{"currency": "USD"}))
	b := id(e.create(map[string]any{"currency": "JPY"}))
	c := id(e.create(map[string]any{"currency": "USD"}))
	e.deposit(a, "100.00", "f1").wantStatus(t, 201)
	fx := e.send(a, b, "10.00", "f2")
	fx.wantStatus(t, 201)
	e.deposit(c, "5.00", "f3").wantStatus(t, 201)

	all := items(t, e.do("GET", "/v1/transfers", nil))
	if len(all) != 3 || all[0]["type"] != "deposit" || all[1]["id"] != fx.body["id"] {
		t.Fatalf("feed order: %v", all)
	}
	if n := len(items(t, e.do("GET", "/v1/transfers?account_id="+a, nil))); n != 2 {
		t.Errorf("transfers touching a = %d, want 2", n)
	}
	if n := len(items(t, e.do("GET", "/v1/transfers?account_id="+b, nil))); n != 1 {
		t.Errorf("transfers touching b = %d, want 1", n)
	}
	if n := len(items(t, e.do("GET", "/v1/transfers?type=deposit", nil))); n != 2 {
		t.Errorf("deposits = %d", n)
	}

	// pagination
	p1 := e.do("GET", "/v1/transfers?limit=2", nil)
	if len(items(t, p1)) != 2 {
		t.Fatal("first page")
	}
	p2 := e.do("GET", "/v1/transfers?limit=2&cursor="+p1.body["next_cursor"].(string), nil)
	if got := items(t, p2); len(got) != 1 || p2.body["next_cursor"] != nil {
		t.Fatalf("second page: %s", p2.raw)
	}

	// one transfer, as created
	g := e.do("GET", "/v1/transfers/"+fx.body["id"].(string), nil)
	g.wantStatus(t, 200)
	gfx := g.body["fx"].(map[string]any)
	if g.body["destination"].(map[string]any)["amount"] != "1501" || gfx["rate"] != fx.body["fx"].(map[string]any)["rate"] ||
		gfx["source"] != "fake-bank" || g.body["created_at"] != fx.body["created_at"] {
		t.Errorf("GET transfer differs from the POST response:\n%s\n%s", fx.raw, g.raw)
	}
	e.do("GET", "/v1/transfers/00000000-0000-7000-8000-000000000000", nil).wantProblem(t, 404, "transfer_not_found")
}

func TestMetricsEndpoint(t *testing.T) {
	e := newEnv(t)
	a := id(e.create(map[string]any{"currency": "USD"}))
	e.deposit(a, "1.00", "m1").wantStatus(t, 201)
	e.deposit(a, "1.00", "m1").wantStatus(t, 200) // a replay
	e.do("GET", "/v1/accounts/"+a, nil).wantStatus(t, 200)

	r := e.do("GET", "/metrics", nil)
	r.wantStatus(t, 200)
	for _, want := range []string{
		`money_transfers_total{outcome="completed",type="deposit"}`,
		`money_transfers_total{outcome="replayed",type="deposit"}`,
		`money_http_requests_total{method="POST",route="/v1/deposits",status="201"}`,
		`route="/v1/accounts/{id}"`, // patterns, not raw ids
		"money_transfer_duration_seconds_bucket",
	} {
		if !strings.Contains(r.raw, want) {
			t.Errorf("/metrics lacks %s", want)
		}
	}
	if strings.Contains(r.raw, a) {
		t.Error("an account id leaked into a metric label")
	}
}
