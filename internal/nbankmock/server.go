// Package nbankmock is a stand-in for a national bank's rate feed (see fx.NationalBank).
// It serves a fixed rate table and can be told to misbehave, so the failure paths of the
// real service can be exercised: jitter, latency, random errors, a full outage, stale data.
package nbankmock

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/shopspring/decimal"
)

// Options configure the mock.
type Options struct {
	Source    string                     // name reported in the feed
	Reference string                     // currency every rate is quoted against
	Rates     map[string]decimal.Decimal // 1 Reference = Rates[code] code
	Jitter    float64                    // each request moves every rate by up to +-Jitter (0.01 = 1%)
	Latency   time.Duration              // artificial delay on /rates
	ErrorRate float64                    // fraction of /rates requests answered with 500
	Now       func() time.Time
}

// Server is the mock bank. Its state can be changed at runtime through /admin endpoints.
type Server struct {
	mu       sync.Mutex
	opts     Options
	outage   bool
	asOfSkew time.Duration // added to as_of, to fake an old feed
}

// DefaultRates are plausible values against EUR.
func DefaultRates() map[string]decimal.Decimal {
	return map[string]decimal.Decimal{
		"USD": decimal.RequireFromString("1.0870"),
		"GBP": decimal.RequireFromString("0.8450"),
		"JPY": decimal.RequireFromString("163.2000"),
		"KWD": decimal.RequireFromString("0.3345"),
	}
}

// New builds a Server.
func New(o Options) *Server {
	if o.Source == "" {
		o.Source = "nbank-mock"
	}
	if o.Reference == "" {
		o.Reference = "EUR"
	}
	if o.Rates == nil {
		o.Rates = DefaultRates()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Server{opts: o}
}

// Handler returns the HTTP handler.
//
//	GET  /rates          the feed
//	GET  /healthz
//	POST /admin/rates    {"USD":"1.2"}      change rates
//	POST /admin/outage   {"on":true}        every /rates call fails with 503
//	POST /admin/stale    {"offset":"-48h"}  report an older as_of
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /rates", s.rates)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("POST /admin/rates", s.setRates)
	mux.HandleFunc("POST /admin/outage", s.setOutage)
	mux.HandleFunc("POST /admin/stale", s.setStale)
	return mux
}

func (s *Server) rates(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	o, outage, skew := s.opts, s.outage, s.asOfSkew
	rates := make(map[string]string, len(o.Rates))
	for code, v := range o.Rates {
		if o.Jitter > 0 {
			v = v.Mul(decimal.NewFromFloat(1 + (rand.Float64()*2-1)*o.Jitter))
		}
		rates[code] = v.Round(6).String()
	}
	fail := o.ErrorRate > 0 && rand.Float64() < o.ErrorRate
	s.mu.Unlock()

	if o.Latency > 0 {
		select {
		case <-time.After(o.Latency):
		case <-r.Context().Done():
			return
		}
	}
	if outage {
		http.Error(w, "the bank is down", http.StatusServiceUnavailable)
		return
	}
	if fail {
		http.Error(w, "random failure", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"source":    o.Source,
		"reference": o.Reference,
		"as_of":     o.Now().UTC().Add(skew).Truncate(time.Second),
		"rates":     rates,
	})
}

func (s *Server) setRates(w http.ResponseWriter, r *http.Request) {
	var in map[string]string
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	parsed := make(map[string]decimal.Decimal, len(in))
	for code, v := range in {
		d, err := decimal.NewFromString(v)
		if err != nil || !d.IsPositive() {
			http.Error(w, fmt.Sprintf("invalid rate for %s", code), http.StatusBadRequest)
			return
		}
		parsed[code] = d
	}
	s.mu.Lock()
	for code, d := range parsed {
		s.opts.Rates[code] = d
	}
	s.mu.Unlock()
	s.writeState(w)
}

func (s *Server) setOutage(w http.ResponseWriter, r *http.Request) {
	var in struct {
		On bool `json:"on"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.outage = in.On
	s.mu.Unlock()
	s.writeState(w)
}

func (s *Server) setStale(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Offset string `json:"offset"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	d, err := time.ParseDuration(in.Offset)
	if err != nil {
		http.Error(w, "offset must be a duration such as -48h", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.asOfSkew = d
	s.mu.Unlock()
	s.writeState(w)
}

func (s *Server) writeState(w http.ResponseWriter) {
	s.mu.Lock()
	codes := make([]string, 0, len(s.opts.Rates))
	rates := map[string]string{}
	for c, v := range s.opts.Rates {
		codes = append(codes, c)
		rates[c] = v.String()
	}
	state := map[string]any{"reference": s.opts.Reference, "rates": rates, "outage": s.outage, "as_of_offset": s.asOfSkew.String()}
	s.mu.Unlock()
	sort.Strings(codes)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(state)
}
