package fx_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/alekseibaryshnikov/money-money/internal/fx"
	"github.com/alekseibaryshnikov/money-money/internal/nbankmock"
)

// The real HTTP client against the real mock server: the same pair that runs in docker compose.
func newBank(t *testing.T) (*nbankmock.Server, *httptest.Server) {
	t.Helper()
	bank := nbankmock.New(nbankmock.Options{})
	srv := httptest.NewServer(bank.Handler())
	t.Cleanup(srv.Close)
	return bank, srv
}

func post(t *testing.T, url, body string) {
	t.Helper()
	res, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("POST %s: %d", url, res.StatusCode)
	}
}

func TestNationalBankFetch(t *testing.T) {
	_, srv := newBank(t)
	f, err := fx.NewNationalBank(srv.URL, time.Second).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if f.Source != "nbank-mock" || f.Reference != "EUR" || time.Since(f.AsOf) > time.Minute {
		t.Fatalf("feed metadata: %+v", f)
	}
	if !f.Rates["USD"].Equal(decimal.RequireFromString("1.087")) || len(f.Rates) != 4 {
		t.Fatalf("rates: %v", f.Rates)
	}
}

func TestProviderOverHTTPEndToEnd(t *testing.T) {
	_, srv := newBank(t)
	p := fx.New(fx.NewNationalBank(srv.URL, time.Second), fx.Config{TTL: time.Nanosecond, MaxAge: time.Hour})
	ctx := context.Background()

	r, err := p.Rate(ctx, "USD", "EUR")
	if err != nil || r.Value.String() != "0.919963201472" {
		t.Fatalf("rate %v err %v", r.Value, err)
	}

	// The bank changes a rate: picked up on the next refresh.
	post(t, srv.URL+"/admin/rates", `{"USD":"1.25"}`)
	time.Sleep(time.Millisecond)
	if r, _ := p.Rate(ctx, "USD", "EUR"); r.Value.String() != "0.8" {
		t.Fatalf("after rate change: %v", r.Value)
	}

	// The bank publishes stale data: refused.
	post(t, srv.URL+"/admin/stale", `{"offset":"-2h"}`)
	time.Sleep(time.Millisecond)
	if _, err := p.Rate(ctx, "USD", "EUR"); !errors.Is(err, fx.ErrUnavailable) {
		t.Fatalf("stale feed accepted: %v", err)
	}
}

func TestNationalBankErrors(t *testing.T) {
	bank, srv := newBank(t)
	_ = bank
	c := fx.NewNationalBank(srv.URL, time.Second)

	post(t, srv.URL+"/admin/outage", `{"on":true}`)
	if _, err := c.Fetch(context.Background()); err == nil {
		t.Fatal("outage not reported")
	}

	for name, body := range map[string]string{
		"not json":      `{oops`,
		"no source":     `{"reference":"EUR","as_of":"2026-11-27T00:00:00Z","rates":{}}`,
		"no as_of":      `{"source":"x","reference":"EUR","rates":{}}`,
		"negative rate": `{"source":"x","reference":"EUR","as_of":"2026-11-27T00:00:00Z","rates":{"USD":"-1"}}`,
		"non-numeric":   `{"source":"x","reference":"EUR","as_of":"2026-11-27T00:00:00Z","rates":{"USD":"abc"}}`,
		"bad reference": `{"source":"x","reference":"EURO","as_of":"2026-11-27T00:00:00Z","rates":{}}`,
	} {
		bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
		if _, err := fx.NewNationalBank(bad.URL, time.Second).Fetch(context.Background()); err == nil {
			t.Errorf("%s: accepted", name)
		}
		bad.Close()
	}

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer slow.Close()
	if _, err := fx.NewNationalBank(slow.URL, 100*time.Millisecond).Fetch(context.Background()); err == nil {
		t.Error("timeout not enforced")
	}
}

func TestMockAdminValidation(t *testing.T) {
	_, srv := newBank(t)
	for path, body := range map[string]string{
		"/admin/rates": `{"USD":"zero"}`,
		"/admin/stale": `{"offset":"yesterday"}`,
	} {
		res, err := http.Post(srv.URL+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s accepted %s: %d", path, body, res.StatusCode)
		}
	}
}
