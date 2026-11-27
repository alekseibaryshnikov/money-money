-- +goose Up
-- Baseline: proves the migration pipeline works. Schema arrives in phase 1.
SELECT 1;

-- +goose Down
SELECT 1;
