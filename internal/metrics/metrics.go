// Package metrics defines the service's Prometheus metrics in one place.
package metrics

import (
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	// Transfers counts money-movement requests by type and outcome:
	// completed, replayed, rejected (business refusal), invalid (client error),
	// unavailable (no exchange rate) or error (unexpected).
	Transfers = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "money_transfers_total",
		Help: "Money-movement requests by type and outcome.",
	}, []string{"type", "outcome"})

	// TransferDuration measures money-movement requests end to end (service layer).
	TransferDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "money_transfer_duration_seconds",
		Help:    "Duration of money-movement requests.",
		Buckets: []float64{.002, .005, .01, .025, .05, .1, .25, .5, 1, 2.5},
	}, []string{"type"})

	// TxRetries counts database transactions retried after a deadlock or serialization failure.
	TxRetries = promauto.NewCounter(prometheus.CounterOpts{
		Name: "money_tx_retries_total",
		Help: "Ledger transactions retried after a deadlock or serialization failure.",
	})

	// LedgerViolations is the number of violations per invariant at the last reconciliation.
	LedgerViolations = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "money_ledger_violations",
		Help: "Rows violating each ledger invariant at the last reconciliation (alert if > 0).",
	}, []string{"check"})

	// LastReconcile is the time of the last successful reconciliation run.
	LastReconcile = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "money_reconcile_last_success_timestamp_seconds",
		Help: "Unix time of the last successful reconciliation.",
	})

	// HTTPRequests counts HTTP requests by route pattern and status code.
	HTTPRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "money_http_requests_total",
		Help: "HTTP requests by route and status.",
	}, []string{"method", "route", "status"})

	// HTTPDuration measures HTTP requests by route pattern.
	HTTPDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "money_http_request_duration_seconds",
		Help:    "HTTP request duration by route.",
		Buckets: prometheus.DefBuckets,
	}, []string{"method", "route"})
)

// RegisterRateAge exposes the age of the cached exchange-rate feed.
func RegisterRateAge(age func() (time.Duration, bool)) {
	promauto.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "money_fx_rate_age_seconds",
		Help: "Age of the exchange-rate feed in use (-1 before the first fetch).",
	}, func() float64 {
		d, ok := age()
		if !ok {
			return -1
		}
		return d.Seconds()
	})
}

// Handler serves /metrics.
func Handler() http.Handler { return promhttp.Handler() }
