package postgres

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/alekseibaryshnikov/money-money/internal/idempotency"
)

// claimKey reserves key inside tx. It returns (nil, nil) when this transaction now owns
// the key, or the stored response body when the same request already completed.
//
// A concurrent request holding the same key makes the INSERT wait until that transaction
// commits or rolls back, so two identical requests can never both proceed.
func claimKey(ctx context.Context, tx pgx.Tx, k idempotency.Key) (replay []byte, err error) {
	tag, err := tx.Exec(ctx,
		`INSERT INTO idempotency_keys (key, request_hash) VALUES ($1, $2) ON CONFLICT (key) DO NOTHING`,
		k.Value, k.Hash)
	if err != nil {
		return nil, fmt.Errorf("claim idempotency key: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return nil, nil
	}

	var hash, body []byte
	err = tx.QueryRow(ctx,
		`SELECT request_hash, response_body FROM idempotency_keys WHERE key = $1`, k.Value).Scan(&hash, &body)
	if err != nil {
		return nil, fmt.Errorf("read idempotency key: %w", err)
	}
	if !bytes.Equal(hash, k.Hash) {
		return nil, idempotency.ErrKeyReused
	}
	if body == nil {
		return nil, errors.New("idempotency key exists without a stored response")
	}
	return body, nil
}

// finishKey records the response for a key claimed in tx.
func finishKey(ctx context.Context, tx pgx.Tx, key string, code int, body []byte) error {
	_, err := tx.Exec(ctx,
		`UPDATE idempotency_keys SET response_code = $2, response_body = $3 WHERE key = $1`,
		key, code, body)
	if err != nil {
		return fmt.Errorf("store idempotent response: %w", err)
	}
	return nil
}
