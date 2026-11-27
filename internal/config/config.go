// Package config loads service configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

// Config is the runtime configuration of the API service.
type Config struct {
	HTTPAddr        string
	DatabaseURL     string
	LogLevel        slog.Level
	MigrateOnStart  bool
	ShutdownTimeout time.Duration

	// Exchange rates. Without FXProviderURL, cross-currency transfers fail with 503.
	FXProviderURL string
	FXCacheTTL    time.Duration // how long a fetched rate table is reused
	FXMaxRateAge  time.Duration // a rate table older than this is refused

	// EnabledCurrencies are switched on at startup (USD is always on). Codes must already be
	// defined in the currencies table.
	EnabledCurrencies []string

	// ReconcileInterval runs the ledger invariant checks in the background and exports the
	// result as metrics. 0 disables it.
	ReconcileInterval time.Duration
}

// Load reads configuration using getenv (typically os.Getenv).
func Load(getenv func(string) string) (Config, error) {
	c := Config{
		HTTPAddr:        valueOr(getenv("HTTP_ADDR"), ":8080"),
		DatabaseURL:     getenv("DATABASE_URL"),
		MigrateOnStart:  true,
		ShutdownTimeout: 15 * time.Second,
		FXProviderURL:   getenv("FX_PROVIDER_URL"),
		FXCacheTTL:      30 * time.Second,
		FXMaxRateAge:    24 * time.Hour,
	}
	for _, code := range strings.Split(getenv("ENABLED_CURRENCIES"), ",") {
		if code = strings.ToUpper(strings.TrimSpace(code)); code != "" {
			if len(code) != 3 {
				return Config{}, fmt.Errorf("ENABLED_CURRENCIES: invalid code %q", code)
			}
			c.EnabledCurrencies = append(c.EnabledCurrencies, code)
		}
	}
	if c.DatabaseURL == "" {
		return Config{}, errors.New("DATABASE_URL is required")
	}
	if err := c.LogLevel.UnmarshalText([]byte(valueOr(getenv("LOG_LEVEL"), "info"))); err != nil {
		return Config{}, fmt.Errorf("LOG_LEVEL: %w", err)
	}
	if v := getenv("MIGRATE_ON_START"); v != "" {
		b, err := strconv.ParseBool(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("MIGRATE_ON_START: %w", err)
		}
		c.MigrateOnStart = b
	}
	for name, dst := range map[string]*time.Duration{
		"SHUTDOWN_TIMEOUT":   &c.ShutdownTimeout,
		"FX_CACHE_TTL":       &c.FXCacheTTL,
		"FX_MAX_RATE_AGE":    &c.FXMaxRateAge,
		"RECONCILE_INTERVAL": &c.ReconcileInterval,
	} {
		if v := getenv(name); v != "" {
			d, err := time.ParseDuration(v)
			if err != nil || d <= 0 {
				return Config{}, fmt.Errorf("%s: invalid duration %q", name, v)
			}
			*dst = d
		}
	}
	return c, nil
}

func valueOr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
