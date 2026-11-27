// Command api runs the account service.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/alekseibaryshnikov/money-money/internal/account"
	"github.com/alekseibaryshnikov/money-money/internal/config"
	"github.com/alekseibaryshnikov/money-money/internal/fx"
	"github.com/alekseibaryshnikov/money-money/internal/httpapi"
	"github.com/alekseibaryshnikov/money-money/internal/ledger"
	"github.com/alekseibaryshnikov/money-money/internal/store/postgres"
	"github.com/alekseibaryshnikov/money-money/migrations"
)

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	dbCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	db, err := postgres.Open(dbCtx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()

	if cfg.MigrateOnStart {
		if err := db.Migrate(dbCtx, migrations.FS); err != nil {
			return err
		}
		log.Info("migrations applied")
	}
	if err := db.EnableCurrencies(dbCtx, cfg.EnabledCurrencies); err != nil {
		return err
	}

	var rates ledger.Rates = fx.Unavailable{}
	if cfg.FXProviderURL != "" {
		rates = fx.New(fx.NewNationalBank(cfg.FXProviderURL, 5*time.Second), fx.Config{
			TTL:      cfg.FXCacheTTL,
			MaxAge:   cfg.FXMaxRateAge,
			Recorder: db.Ledger(),
			Log:      log,
		})
		log.Info("exchange rates enabled", "provider", cfg.FXProviderURL)
	} else {
		log.Warn("FX_PROVIDER_URL is not set: cross-currency transfers will fail")
	}

	srv := &http.Server{
		Addr: cfg.HTTPAddr,
		Handler: httpapi.NewHandler(httpapi.Deps{
			Log:      log,
			DB:       db,
			Accounts: account.NewService(db.Accounts()),
			Ledger:   ledger.NewService(db.Ledger(), db.Accounts(), rates),
		}),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.HTTPAddr)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
		log.Info("shutting down")
		shutCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancel()
		return srv.Shutdown(shutCtx)
	}
}
