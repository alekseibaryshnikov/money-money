package config

import (
	"log/slog"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(env(map[string]string{"DATABASE_URL": "postgres://x"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPAddr != ":8080" || !c.MigrateOnStart || c.LogLevel != slog.LevelInfo {
		t.Fatalf("unexpected defaults: %+v", c)
	}
}

func TestLoadErrors(t *testing.T) {
	cases := map[string]map[string]string{
		"missing db":    {},
		"bad log level": {"DATABASE_URL": "x", "LOG_LEVEL": "loud"},
		"bad migrate":   {"DATABASE_URL": "x", "MIGRATE_ON_START": "maybe"},
		"bad timeout":   {"DATABASE_URL": "x", "SHUTDOWN_TIMEOUT": "soon"},
		"bad fx ttl":    {"DATABASE_URL": "x", "FX_CACHE_TTL": "0s"},
		"bad currency":  {"DATABASE_URL": "x", "ENABLED_CURRENCIES": "USD,EURO"},
	}
	for name, m := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(env(m)); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}
