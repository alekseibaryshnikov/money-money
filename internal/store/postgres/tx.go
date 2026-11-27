package postgres

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alekseibaryshnikov/money-money/internal/metrics"
)

const (
	maxTxAttempts = 3

	sqlStateSerializationFailure = "40001"
	sqlStateDeadlockDetected     = "40P01"
)

// retryable reports whether err means "nothing was applied, trying the whole transaction
// again is safe": a deadlock or serialization failure chosen by PostgreSQL as the victim.
func retryable(err error) bool {
	var pe *pgconn.PgError
	if !errors.As(err, &pe) {
		return false
	}
	return pe.Code == sqlStateSerializationFailure || pe.Code == sqlStateDeadlockDetected
}

// runTx runs fn in a READ COMMITTED transaction and commits it. On a deadlock or
// serialization failure the whole transaction is rolled back and fn is run again (up to
// maxTxAttempts, with jittered backoff), so fn must be free of side effects outside tx.
//
// beforeCommit, when non-nil, runs after fn succeeds and before COMMIT. It exists so tests
// can inject faults at the worst possible moment.
func runTx(ctx context.Context, pool *pgxpool.Pool, beforeCommit func(context.Context, pgx.Tx) error, fn func(pgx.Tx) error) error {
	for attempt := 1; ; attempt++ {
		err := func() error {
			tx, err := pool.Begin(ctx)
			if err != nil {
				return err
			}
			defer func() { _ = tx.Rollback(ctx) }() // no-op after a successful commit
			if err := fn(tx); err != nil {
				return err
			}
			if beforeCommit != nil {
				if err := beforeCommit(ctx, tx); err != nil {
					return err
				}
			}
			return tx.Commit(ctx)
		}()
		if err == nil || !retryable(err) || attempt >= maxTxAttempts {
			return err
		}
		metrics.TxRetries.Inc()
		backoff := time.Duration(attempt)*10*time.Millisecond + time.Duration(rand.IntN(20))*time.Millisecond
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
