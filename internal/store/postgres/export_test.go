package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// SetBeforeCommit installs a fault-injection hook that runs after the ledger transaction
// body succeeds and immediately before COMMIT. Compiled into tests only.
func (s *LedgerStore) SetBeforeCommit(f func(context.Context, pgx.Tx) error) { s.beforeCommit = f }
