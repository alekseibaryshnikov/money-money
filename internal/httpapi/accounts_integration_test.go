package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alekseibaryshnikov/money-money/internal/account"
	"github.com/alekseibaryshnikov/money-money/internal/httpapi"
	"github.com/alekseibaryshnikov/money-money/internal/ledger"
	"github.com/alekseibaryshnikov/money-money/internal/store/postgres"
	"github.com/alekseibaryshnikov/money-money/internal/testutil"
	"github.com/alekseibaryshnikov/money-money/migrations"
)

type env struct {
	t    *testing.T
	pool *pgxpool.Pool
	srv  *httptest.Server
}

func newEnv(t *testing.T) *env {
	t.Helper()
	pool := testutil.NewDatabase(t)
	db := &postgres.DB{Pool: pool}
	if err := db.Migrate(context.Background(), migrations.FS); err != nil {
		t.Fatal(err)
	}
	h := httpapi.NewHandler(httpapi.Deps{
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		DB:       db,
		Accounts: account.NewService(db.Accounts()),
		Ledger:   ledger.NewService(db.Ledger(), db.Accounts()),
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &env{t: t, pool: pool, srv: srv}
}

type resp struct {
	status int
	header http.Header
	body   map[string]any
	raw    string
}

func (e *env) do(method, path string, body any, hdr ...string) resp {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		var b []byte
		if s, ok := body.(string); ok {
			b = []byte(s)
		} else {
			b, _ = json.Marshal(body)
		}
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	out := resp{status: res.StatusCode, header: res.Header, raw: string(raw)}
	_ = json.Unmarshal(raw, &out.body)
	return out
}

func (e *env) create(body any) resp {
	e.t.Helper()
	r := e.do("POST", "/v1/accounts", body)
	if r.status != 201 {
		e.t.Fatalf("create: %d %s", r.status, r.raw)
	}
	return r
}

func id(r resp) string { return r.body["id"].(string) }

func (r resp) wantStatus(t *testing.T, want int) {
	t.Helper()
	if r.status != want {
		t.Fatalf("status = %d, want %d; body: %s", r.status, want, r.raw)
	}
}

func (r resp) wantProblem(t *testing.T, status int, code string) {
	t.Helper()
	r.wantStatus(t, status)
	if ct := r.header.Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("content-type = %q", ct)
	}
	if r.body["code"] != code {
		t.Errorf("code = %v, want %s; body: %s", r.body["code"], code, r.raw)
	}
	if r.body["request_id"] == nil || r.body["request_id"] == "" {
		t.Error("problem without request_id")
	}
}

func (e *env) setBalance(accountID string, minor int64) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), `UPDATE accounts SET balance = $2 WHERE id = $1`, accountID, minor); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) enable(code string) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), `UPDATE currencies SET enabled = true WHERE code = $1`, code); err != nil {
		e.t.Fatal(err)
	}
}

func TestCreateAndGet(t *testing.T) {
	e := newEnv(t)
	r := e.create(map[string]any{"currency": "USD", "label": "John", "owner_ref": "usr_1"})
	if r.body["balance"] != "0.00" || r.body["status"] != "active" || r.body["label"] != "John" ||
		r.body["owner_ref"] != "usr_1" || r.body["version"] != float64(1) || r.body["closed_at"] != nil {
		t.Fatalf("unexpected account: %s", r.raw)
	}
	if r.header.Get("ETag") != `"1"` {
		t.Fatalf("etag = %q", r.header.Get("ETag"))
	}

	g := e.do("GET", "/v1/accounts/"+id(r), nil)
	g.wantStatus(t, 200)
	if g.body["id"] != id(r) || g.header.Get("ETag") != `"1"` {
		t.Fatalf("get mismatch: %s", g.raw)
	}
}

func TestCreateWithoutOptionalFields(t *testing.T) {
	e := newEnv(t)
	r := e.create(map[string]any{"currency": "USD"})
	if r.body["label"] != nil || r.body["owner_ref"] != nil {
		t.Fatalf("expected null label/owner_ref: %s", r.raw)
	}
}

func TestCreateValidation(t *testing.T) {
	e := newEnv(t)
	e.do("POST", "/v1/accounts", map[string]any{"currency": "EUR"}).wantProblem(t, 400, "unsupported_currency") // seeded but disabled
	e.do("POST", "/v1/accounts", map[string]any{"currency": "XXX"}).wantProblem(t, 400, "unsupported_currency")
	e.do("POST", "/v1/accounts", map[string]any{"currency": "usd"}).wantProblem(t, 400, "unsupported_currency")
	e.do("POST", "/v1/accounts", `{not json`).wantProblem(t, 400, "validation_failed")
	e.do("POST", "/v1/accounts", map[string]any{"currency": "USD", "label": strings.Repeat("x", 129)}).wantProblem(t, 400, "validation_failed")

	e.enable("EUR")
	e.create(map[string]any{"currency": "EUR"})
}

func TestGetNotFound(t *testing.T) {
	e := newEnv(t)
	e.do("GET", "/v1/accounts/00000000-0000-7000-8000-000000000000", nil).wantProblem(t, 404, "account_not_found")
	e.do("GET", "/v1/accounts/not-a-uuid", nil).wantProblem(t, 400, "validation_failed")

	// System accounts are internal: never visible through the API.
	var sys string
	if err := e.pool.QueryRow(context.Background(), `SELECT id FROM accounts WHERE kind = 'system_external' LIMIT 1`).Scan(&sys); err != nil {
		t.Fatal(err)
	}
	e.do("GET", "/v1/accounts/"+sys, nil).wantProblem(t, 404, "account_not_found")
	e.do("PATCH", "/v1/accounts/"+sys, map[string]any{"label": "x"}, "If-Match", "1").wantProblem(t, 404, "account_not_found")
	e.do("DELETE", "/v1/accounts/"+sys, nil).wantProblem(t, 404, "account_not_found")
}

func TestListFiltersAndPagination(t *testing.T) {
	e := newEnv(t)
	e.enable("EUR")
	var want []string // creation order
	for i := 0; i < 5; i++ {
		cur := "USD"
		if i%2 == 1 {
			cur = "EUR"
		}
		r := e.create(map[string]any{"currency": cur, "owner_ref": "owner_" + strconv.Itoa(i%2)})
		want = append(want, id(r))
	}

	// Page through everything, two at a time: newest first, no gaps, no repeats.
	var got []string
	cursor := ""
	for pages := 0; pages < 10; pages++ {
		path := "/v1/accounts?limit=2"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		r := e.do("GET", path, nil)
		r.wantStatus(t, 200)
		for _, it := range r.body["items"].([]any) {
			got = append(got, it.(map[string]any)["id"].(string))
		}
		next, _ := r.body["next_cursor"].(string)
		if next == "" {
			break
		}
		cursor = next
	}
	if len(got) != 5 {
		t.Fatalf("got %d accounts, want 5: %v", len(got), got)
	}
	for i := range got {
		if got[i] != want[len(want)-1-i] {
			t.Fatalf("order mismatch at %d: got %v want reversed %v", i, got, want)
		}
	}

	count := func(q string) int {
		r := e.do("GET", "/v1/accounts?"+q, nil)
		r.wantStatus(t, 200)
		return len(r.body["items"].([]any))
	}
	if n := count("currency=EUR"); n != 2 {
		t.Errorf("EUR = %d", n)
	}
	if n := count("currency=USD"); n != 3 {
		t.Errorf("USD = %d", n)
	}
	if n := count("owner_ref=owner_1"); n != 2 {
		t.Errorf("owner_1 = %d", n)
	}
	if n := count("status=frozen"); n != 0 {
		t.Errorf("frozen = %d", n)
	}
	if n := count("currency=EUR&owner_ref=owner_0"); n != 0 {
		t.Errorf("EUR+owner_0 = %d", n)
	}

	e.do("GET", "/v1/accounts?limit=0", nil).wantProblem(t, 400, "validation_failed")
	e.do("GET", "/v1/accounts?limit=500", nil).wantProblem(t, 400, "validation_failed")
	e.do("GET", "/v1/accounts?cursor=abc", nil).wantProblem(t, 400, "validation_failed")
	e.do("GET", "/v1/accounts?status=bogus", nil).wantProblem(t, 400, "validation_failed")

	empty := e.do("GET", "/v1/accounts?owner_ref=nobody", nil)
	empty.wantStatus(t, 200)
	if items, ok := empty.body["items"].([]any); !ok || len(items) != 0 {
		t.Errorf("empty page should have items: [] — got %s", empty.raw)
	}
}

func TestUpdate(t *testing.T) {
	e := newEnv(t)
	acc := e.create(map[string]any{"currency": "USD", "label": "old", "owner_ref": "ref"})
	path := "/v1/accounts/" + id(acc)

	// change label -> version 2
	r := e.do("PATCH", path, map[string]any{"label": "new"}, "If-Match", `"1"`)
	r.wantStatus(t, 200)
	if r.body["label"] != "new" || r.body["version"] != float64(2) || r.header.Get("ETag") != `"2"` {
		t.Fatalf("after label change: %s", r.raw)
	}
	if r.body["owner_ref"] != "ref" {
		t.Errorf("untouched field changed: %s", r.raw)
	}

	// stale version -> 409, nothing changes
	e.do("PATCH", path, map[string]any{"label": "stale"}, "If-Match", `"1"`).wantProblem(t, 409, "version_conflict")

	// null clears
	r = e.do("PATCH", path, `{"label": null}`, "If-Match", "2") // unquoted form accepted too
	r.wantStatus(t, 200)
	if r.body["label"] != nil || r.body["version"] != float64(3) || r.body["owner_ref"] != "ref" {
		t.Fatalf("after clearing label: %s", r.raw)
	}

	// freeze / unfreeze
	r = e.do("PATCH", path, map[string]any{"status": "frozen"}, "If-Match", `W/"3"`)
	r.wantStatus(t, 200)
	if r.body["status"] != "frozen" || r.body["version"] != float64(4) {
		t.Fatalf("freeze: %s", r.raw)
	}
	// no-op does not bump the version
	r = e.do("PATCH", path, map[string]any{"status": "frozen"}, "If-Match", `"4"`)
	r.wantStatus(t, 200)
	if r.body["version"] != float64(4) {
		t.Fatalf("no-op bumped version: %s", r.raw)
	}
	r = e.do("PATCH", path, map[string]any{"status": "active"}, "If-Match", `"4"`)
	r.wantStatus(t, 200)
	if r.body["status"] != "active" || r.body["version"] != float64(5) {
		t.Fatalf("unfreeze: %s", r.raw)
	}

	// invalid requests
	e.do("PATCH", path, map[string]any{"status": "closed"}, "If-Match", `"5"`).wantProblem(t, 400, "validation_failed")
	e.do("PATCH", path, map[string]any{"status": "weird"}, "If-Match", `"5"`).wantProblem(t, 400, "validation_failed")
	e.do("PATCH", path, `{}`, "If-Match", `"5"`).wantProblem(t, 400, "validation_failed")
	e.do("PATCH", path, map[string]any{"label": "x"}).wantProblem(t, 400, "validation_failed") // no If-Match
	e.do("PATCH", path, map[string]any{"label": "x"}, "If-Match", "abc").wantProblem(t, 400, "validation_failed")
	e.do("PATCH", "/v1/accounts/00000000-0000-7000-8000-000000000000", map[string]any{"label": "x"}, "If-Match", "1").
		wantProblem(t, 404, "account_not_found")
}

func TestCloseAccount(t *testing.T) {
	e := newEnv(t)
	acc := e.create(map[string]any{"currency": "USD"})
	path := "/v1/accounts/" + id(acc)

	// non-empty account cannot be closed
	e.setBalance(id(acc), 1)
	e.do("DELETE", path, nil).wantProblem(t, 409, "account_not_empty")
	if g := e.do("GET", path, nil); g.body["status"] != "active" {
		t.Fatalf("account changed after rejected close: %s", g.raw)
	}

	e.setBalance(id(acc), 0)
	e.do("DELETE", path, nil).wantStatus(t, 204)

	g := e.do("GET", path, nil)
	g.wantStatus(t, 200) // closed accounts stay readable
	if g.body["status"] != "closed" || g.body["closed_at"] == nil {
		t.Fatalf("after close: %s", g.raw)
	}
	closedAt, version := g.body["closed_at"], g.body["version"]

	// idempotent: second close succeeds and changes nothing
	e.do("DELETE", path, nil).wantStatus(t, 204)
	g = e.do("GET", path, nil)
	if g.body["closed_at"] != closedAt || g.body["version"] != version {
		t.Fatalf("second close modified the account: %s", g.raw)
	}

	// closed is terminal
	e.do("PATCH", path, map[string]any{"status": "active"}, "If-Match", strconv.Itoa(int(version.(float64)))).
		wantProblem(t, 422, "account_not_active")

	e.do("DELETE", "/v1/accounts/00000000-0000-7000-8000-000000000000", nil).wantProblem(t, 404, "account_not_found")

	// closed accounts still show up in listings unless filtered
	if r := e.do("GET", "/v1/accounts?status=closed", nil); len(r.body["items"].([]any)) != 1 {
		t.Fatalf("status=closed filter: %s", r.raw)
	}
}

func TestCreateIdempotency(t *testing.T) {
	e := newEnv(t)
	body := map[string]any{"currency": "USD", "label": "once"}

	first := e.do("POST", "/v1/accounts", body, "Idempotency-Key", "key-1")
	first.wantStatus(t, 201)
	again := e.do("POST", "/v1/accounts", body, "Idempotency-Key", "key-1")
	again.wantStatus(t, 201)
	if id(first) != id(again) || first.body["created_at"] != again.body["created_at"] {
		t.Fatalf("replay returned a different account:\n%s\n%s", first.raw, again.raw)
	}

	// same key, different request
	e.do("POST", "/v1/accounts", map[string]any{"currency": "USD", "label": "other"}, "Idempotency-Key", "key-1").
		wantProblem(t, 409, "idempotency_key_reused")

	// the replay survives later changes to the account (original response is returned)
	e.do("PATCH", "/v1/accounts/"+id(first), map[string]any{"label": "changed"}, "If-Match", `"1"`).wantStatus(t, 200)
	if r := e.do("POST", "/v1/accounts", body, "Idempotency-Key", "key-1"); r.body["label"] != "once" || r.body["version"] != float64(1) {
		t.Fatalf("replay not the original response: %s", r.raw)
	}

	// key too long
	e.do("POST", "/v1/accounts", body, "Idempotency-Key", strings.Repeat("k", 256)).wantProblem(t, 400, "validation_failed")

	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM accounts WHERE kind = 'customer'`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d accounts exist, want 1", n)
	}
}

func TestCreateIdempotencyConcurrent(t *testing.T) {
	e := newEnv(t)
	const n = 20
	ids := make([]string, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := e.do("POST", "/v1/accounts", map[string]any{"currency": "USD"}, "Idempotency-Key", "same-key")
			if r.status != 201 {
				t.Errorf("status %d: %s", r.status, r.raw)
				return
			}
			ids[i] = id(r)
		}()
	}
	wg.Wait()

	for _, got := range ids {
		if got != ids[0] {
			t.Fatalf("concurrent requests created different accounts: %v", ids)
		}
	}
	var count int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM accounts WHERE kind = 'customer'`).Scan(&count)
	if count != 1 {
		t.Fatalf("%d accounts created, want 1", count)
	}
}

func TestConcurrentUpdatesOnlyOneWins(t *testing.T) {
	e := newEnv(t)
	acc := e.create(map[string]any{"currency": "USD"})
	const n = 10
	var wg sync.WaitGroup
	statuses := make([]int, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := e.do("PATCH", "/v1/accounts/"+id(acc), map[string]any{"label": "w" + strconv.Itoa(i)}, "If-Match", `"1"`)
			statuses[i] = r.status
		}()
	}
	wg.Wait()
	ok, conflict := 0, 0
	for _, s := range statuses {
		switch s {
		case 200:
			ok++
		case 409:
			conflict++
		}
	}
	if ok != 1 || conflict != n-1 {
		t.Fatalf("with the same If-Match exactly one update may win: ok=%d conflict=%d (%v)", ok, conflict, statuses)
	}
}

func TestCurrencies(t *testing.T) {
	e := newEnv(t)
	r := e.do("GET", "/v1/currencies", nil)
	r.wantStatus(t, 200)
	if items := r.body["items"].([]any); len(items) != 1 {
		t.Fatalf("only USD is enabled: %s", r.raw)
	}
	e.enable("JPY")
	r = e.do("GET", "/v1/currencies", nil)
	if items := r.body["items"].([]any); len(items) != 2 {
		t.Fatalf("JPY not listed: %s", r.raw)
	}
}

func TestLaterPhaseEndpointsReturn501(t *testing.T) {
	e := newEnv(t)
	e.do("GET", "/v1/fx/rates?base=USD&quote=EUR", nil).wantProblem(t, 501, "not_implemented")
	e.do("GET", "/v1/transfers", nil).wantProblem(t, 501, "not_implemented")
}
