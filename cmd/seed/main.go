// Command seed fills a running service with demo data through the public API.
//
//	seed [-api http://localhost:8080]
//
// Every request carries a fixed Idempotency-Key, so running it again changes nothing: the
// service replays the original responses. (That is the idempotency guarantee, demonstrated.)
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

type client struct {
	ctx  context.Context
	base string
	http *http.Client
}

func (c *client) post(path, key string, body any) (map[string]any, error) {
	b, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(c.ctx, http.MethodPost, c.base+path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	return c.do(req)
}

func (c *client) patch(path string, version float64, body any) (map[string]any, error) {
	b, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(c.ctx, http.MethodPatch, c.base+path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("If-Match", fmt.Sprintf(`"%d"`, int64(version)))
	return c.do(req)
}

func (c *client) get(path string) (map[string]any, error) {
	req, _ := http.NewRequestWithContext(c.ctx, http.MethodGet, c.base+path, nil)
	return c.do(req)
}

func (c *client) do(req *http.Request) (map[string]any, error) {
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if res.StatusCode >= 300 {
		return out, fmt.Errorf("%s %s: %d %s", req.Method, req.URL.Path, res.StatusCode, bytes.TrimSpace(raw))
	}
	return out, nil
}

func (c *client) waitReady(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		req, _ := http.NewRequestWithContext(c.ctx, http.MethodGet, c.base+"/readyz", nil)
		if res, err := c.http.Do(req); err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(time.Second)
	}
	return errors.New("the API did not become ready in time")
}

func main() {
	api := flag.String("api", envOr("SEED_API", "http://localhost:8080"), "API base URL")
	flag.Parse()
	if err := seed(*api); err != nil {
		fmt.Fprintln(os.Stderr, "seed:", err)
		os.Exit(1)
	}
}

func seed(api string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	return run(&client{ctx: ctx, base: api, http: &http.Client{Timeout: 10 * time.Second}})
}

func run(c *client) error {
	if err := c.waitReady(90 * time.Second); err != nil {
		return err
	}

	type acct struct{ key, currency, label, owner, deposit string }
	accounts := []acct{
		{"john", "USD", "John - main", "usr_john", "2500.00"},
		{"sara", "EUR", "Sara - Berlin", "usr_sara", "800.00"},
		{"akira", "JPY", "Akira - Tokyo", "usr_akira", "150000"},
		{"emma", "GBP", "Emma - London", "usr_emma", "600.00"},
		{"fatima", "KWD", "Fatima - Kuwait City", "usr_fatima", "250.000"},
		{"acme", "USD", "Acme Corp - payroll", "org_acme", "10000.00"},
		{"john-savings", "USD", "John - savings", "usr_john", ""},
	}
	ids := map[string]string{}
	replays := 0
	for _, a := range accounts {
		body := map[string]any{"currency": a.currency, "label": a.label, "owner_ref": a.owner}
		res, err := c.post("/v1/accounts", "seed-account-"+a.key, body)
		if err != nil {
			return err
		}
		ids[a.key] = res["id"].(string)
		if a.deposit != "" {
			if _, err := c.post("/v1/deposits", "seed-deposit-"+a.key, map[string]any{
				"account_id": ids[a.key], "amount": a.deposit, "currency": a.currency, "description": "Opening deposit",
			}); err != nil {
				return err
			}
		}
	}

	type tr struct{ key, from, to, amount, currency, desc string }
	transfers := []tr{
		{"payroll-john", "acme", "john", "3200.00", "USD", "November salary"},
		{"john-sara", "john", "sara", "100.00", "USD", "Dinner in Berlin"},
		{"sara-akira", "sara", "akira", "50.00", "EUR", "Concert tickets"},
		{"akira-emma", "akira", "emma", "12000", "JPY", "Book order"},
		{"emma-fatima", "emma", "fatima", "75.50", "GBP", "Rent share"},
		{"fatima-john", "fatima", "john", "10.000", "KWD", "Coffee beans"},
		{"john-savings", "john", "john-savings", "1000.00", "USD", "Monthly savings"},
		{"sara-john", "sara", "john", "25.00", "EUR", "Taxi split"},
	}
	for _, t := range transfers {
		res, err := c.post("/v1/transfers", "seed-transfer-"+t.key, map[string]any{
			"source_account_id": ids[t.from], "dest_account_id": ids[t.to],
			"amount": t.amount, "currency": t.currency, "description": t.desc,
		})
		if err != nil {
			return err
		}
		if fx, ok := res["fx"].(map[string]any); ok && fx != nil {
			dst := res["destination"].(map[string]any)
			fmt.Printf("  %-14s %10s %s -> %10s %s  (rate %s)\n", t.key, t.amount, t.currency, dst["amount"], dst["currency"], fx["rate"])
		} else {
			fmt.Printf("  %-14s %10s %s\n", t.key, t.amount, t.currency)
		}
	}
	if _, err := c.post("/v1/withdrawals", "seed-withdraw-john", map[string]any{
		"account_id": ids["john"], "amount": "200.00", "currency": "USD", "description": "ATM",
	}); err != nil {
		return err
	}

	// One frozen account, to show the lifecycle in the UI. Freezing is a PATCH, so it is only
	// done when the account is still active (idempotent by inspection).
	emma, err := c.get("/v1/accounts/" + ids["emma"])
	if err != nil {
		return err
	}
	if emma["status"] == "active" {
		if _, err := c.patch("/v1/accounts/"+ids["emma"], emma["version"].(float64), map[string]any{"status": "frozen"}); err != nil {
			return err
		}
	} else {
		replays++
	}

	fmt.Println()
	fmt.Println("Seeded accounts:")
	for _, a := range accounts {
		acc, err := c.get("/v1/accounts/" + ids[a.key])
		if err != nil {
			return err
		}
		fmt.Printf("  %-22s %-36s %14s %s  %s\n", a.label, ids[a.key], acc["balance"], acc["currency"], acc["status"])
	}
	if replays > 0 {
		fmt.Println("\n(Already seeded: every request was replayed from its idempotency key; nothing changed.)")
	}
	return nil
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
