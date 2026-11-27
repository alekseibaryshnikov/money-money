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
	"github.com/alekseibaryshnikov/money-money/internal/history"
	"github.com/alekseibaryshnikov/money-money/internal/httpapi"
	"github.com/alekseibaryshnikov/money-money/internal/ledger"
	"github.com/alekseibaryshnikov/money-money/internal/metrics"
	"github.com/alekseibaryshnikov/money-money/internal/reconcile"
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
		p := fx.New(fx.NewNationalBank(cfg.FXProviderURL, 5*time.Second), fx.Config{
			TTL:      cfg.FXCacheTTL,
			MaxAge:   cfg.FXMaxRateAge,
			Recorder: db.Ledger(),
			Log:      log,
		})
		rates = p
		metrics.RegisterRateAge(p.Age)
		log.Info("exchange rates enabled", "provider", cfg.FXProviderURL)
	} else {
		log.Warn("FX_PROVIDER_URL is not set: cross-currency transfers will fail")
	}

	if cfg.ReconcileInterval > 0 {
		go reconcileLoop(ctx, log, db, cfg.ReconcileInterval)
	}

	accounts := account.NewService(db.Accounts())
	srv := &http.Server{
		Addr: cfg.HTTPAddr,
		Handler: httpapi.NewHandler(httpapi.Deps{
			Log:      log,
			DB:       db,
			Accounts: accounts,
			Ledger:   ledger.NewService(db.Ledger(), db.Accounts(), rates),
			History:  history.NewService(db.History(), accounts),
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

// reconcileLoop checks the ledger invariants periodically and exports the outcome, so a
// violation becomes an alert (money_ledger_violations > 0) instead of a surprise.
func reconcileLoop(ctx context.Context, log *slog.Logger, db *postgres.DB, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		runCtx, cancel := context.WithTimeout(ctx, every)
		rep, err := reconcile.Run(runCtx, db.Pool)
		cancel()
		switch {
		case err != nil && ctx.Err() == nil:
			log.Error("reconciliation failed to run", "error", err)
		case err == nil:
			for _, c := range reconcile.Checks {
				metrics.LedgerViolations.WithLabelValues(c.Name).Set(0)
			}
			for _, v := range rep.Violations {
				metrics.LedgerViolations.WithLabelValues(v.Check).Set(float64(v.Count))
				log.Error("LEDGER INVARIANT VIOLATED", "check", v.Check, "rows", v.Count, "samples", v.Samples)
			}
			metrics.LastReconcile.SetToCurrentTime()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
