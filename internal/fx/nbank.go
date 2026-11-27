package fx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// NationalBank is a FeedSource that reads a national-bank style JSON feed over HTTP:
//
//	GET {baseURL}/rates
//	{"source":"nbank-mock","reference":"EUR","as_of":"2026-11-27T09:00:00Z",
//	 "rates":{"USD":"1.0870","GBP":"0.8450","JPY":"163.20"}}
//
// Swapping in a real bank means writing another FeedSource; nothing else changes.
type NationalBank struct {
	baseURL string
	client  *http.Client
}

// NewNationalBank builds a client. timeout bounds each request (default 5s).
func NewNationalBank(baseURL string, timeout time.Duration) *NationalBank {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &NationalBank{baseURL: strings.TrimRight(baseURL, "/"), client: &http.Client{Timeout: timeout}}
}

type feedJSON struct {
	Source    string            `json:"source"`
	Reference string            `json:"reference"`
	AsOf      time.Time         `json:"as_of"`
	Rates     map[string]string `json:"rates"`
}

// Fetch implements FeedSource.
func (n *NationalBank) Fetch(ctx context.Context) (Feed, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, n.baseURL+"/rates", nil)
	if err != nil {
		return Feed{}, err
	}
	res, err := n.client.Do(req)
	if err != nil {
		return Feed{}, fmt.Errorf("fetch rates: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return Feed{}, fmt.Errorf("fetch rates: unexpected status %d", res.StatusCode)
	}
	var raw feedJSON
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&raw); err != nil {
		return Feed{}, fmt.Errorf("decode rates: %w", err)
	}
	return parseFeed(raw)
}

func parseFeed(raw feedJSON) (Feed, error) {
	if raw.Source == "" || len(raw.Source) > 64 {
		return Feed{}, errors.New("feed has no valid source name")
	}
	if len(raw.Reference) != 3 {
		return Feed{}, errors.New("feed has no valid reference currency")
	}
	if raw.AsOf.IsZero() {
		return Feed{}, errors.New("feed has no as_of timestamp")
	}
	f := Feed{Source: raw.Source, Reference: raw.Reference, AsOf: raw.AsOf.UTC(), Rates: make(map[string]decimal.Decimal, len(raw.Rates))}
	for code, s := range raw.Rates {
		v, err := decimal.NewFromString(s)
		if err != nil || !v.IsPositive() {
			return Feed{}, fmt.Errorf("feed has an invalid rate for %s: %q", code, s)
		}
		f.Rates[code] = v
	}
	return f, nil
}
