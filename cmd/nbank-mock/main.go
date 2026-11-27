// Command nbank-mock runs a mock national bank rate feed.
//
// Environment:
//
//	NBANK_ADDR        listen address (default :8090)
//	NBANK_REFERENCE   reference currency (default EUR)
//	NBANK_RATES       overrides, e.g. "USD=1.10,JPY=160" (units of currency per 1 reference)
//	NBANK_JITTER      random movement per request, e.g. 0.002 for 0.2% (default 0)
//	NBANK_LATENCY     artificial delay, e.g. 200ms (default 0)
//	NBANK_ERROR_RATE  fraction of requests failing, e.g. 0.1 (default 0)
//
// Control a running mock (used by `make bank-*`; NBANK_URL defaults to http://localhost:8090):
//
//	nbank-mock ctl outage on|off
//	nbank-mock ctl stale -48h
//	nbank-mock ctl rates USD=1.20,JPY=150
//	nbank-mock ctl restore            (outage off, fresh as_of)
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/alekseibaryshnikov/money-money/internal/nbankmock"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "ctl" {
		if err := ctl(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "nbank-mock ctl:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		slog.Error("fatal", "error", err)
		os.Exit(1)
	}
}

func run() error {
	o := nbankmock.Options{Reference: env("NBANK_REFERENCE", "EUR"), Rates: nbankmock.DefaultRates()}
	if v := os.Getenv("NBANK_RATES"); v != "" {
		for _, pair := range strings.Split(v, ",") {
			code, val, ok := strings.Cut(strings.TrimSpace(pair), "=")
			d, err := decimal.NewFromString(val)
			if !ok || err != nil || !d.IsPositive() {
				return fmt.Errorf("NBANK_RATES: bad entry %q", pair)
			}
			o.Rates[strings.ToUpper(code)] = d
		}
	}
	var err error
	if o.Jitter, err = floatEnv("NBANK_JITTER"); err != nil {
		return err
	}
	if o.ErrorRate, err = floatEnv("NBANK_ERROR_RATE"); err != nil {
		return err
	}
	if v := os.Getenv("NBANK_LATENCY"); v != "" {
		if o.Latency, err = time.ParseDuration(v); err != nil {
			return fmt.Errorf("NBANK_LATENCY: %w", err)
		}
	}

	addr := env("NBANK_ADDR", ":8090")
	slog.Info("nbank-mock listening", "addr", addr, "reference", o.Reference)
	srv := &http.Server{Addr: addr, Handler: nbankmock.New(o).Handler(), ReadHeaderTimeout: 5 * time.Second}
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// ctl sends one admin command to a running mock.
func ctl(args []string) error {
	base := strings.TrimRight(env("NBANK_URL", "http://localhost:8090"), "/")
	send := func(path string, body any) error {
		b, _ := json.Marshal(body)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, bytes.NewReader(b))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer func() { _ = res.Body.Close() }()
		out, _ := io.ReadAll(res.Body)
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("%s: %d %s", path, res.StatusCode, strings.TrimSpace(string(out)))
		}
		fmt.Print(string(out))
		return nil
	}
	if len(args) == 0 {
		return errors.New("usage: ctl outage on|off | stale <duration> | rates CODE=RATE,... | restore")
	}
	switch args[0] {
	case "outage":
		if len(args) != 2 || (args[1] != "on" && args[1] != "off") {
			return errors.New("usage: ctl outage on|off")
		}
		return send("/admin/outage", map[string]bool{"on": args[1] == "on"})
	case "stale":
		if len(args) != 2 {
			return errors.New("usage: ctl stale <duration, e.g. -48h>")
		}
		return send("/admin/stale", map[string]string{"offset": args[1]})
	case "rates":
		if len(args) != 2 {
			return errors.New("usage: ctl rates USD=1.20,JPY=150")
		}
		rates := map[string]string{}
		for _, pair := range strings.Split(args[1], ",") {
			code, val, ok := strings.Cut(strings.TrimSpace(pair), "=")
			if !ok {
				return fmt.Errorf("bad entry %q", pair)
			}
			rates[strings.ToUpper(code)] = val
		}
		return send("/admin/rates", rates)
	case "restore":
		if err := send("/admin/outage", map[string]bool{"on": false}); err != nil {
			return err
		}
		return send("/admin/stale", map[string]string{"offset": "0s"})
	}
	return fmt.Errorf("unknown command %q", args[0])
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func floatEnv(k string) (float64, error) {
	v := os.Getenv(k)
	if v == "" {
		return 0, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f < 0 {
		return 0, fmt.Errorf("%s: invalid value %q", k, v)
	}
	return f, nil
}
