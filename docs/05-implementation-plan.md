# 05 — Implementation plan

Phases are ordered so each one ends with something that runs and is tested. Money correctness
(phases 2–4) comes before the UI.

## Phase 0: Foundations

- `go mod init`, repo layout (architecture §7), `Makefile` / task runner, linting (`golangci-lint`), CI skeleton.
- Docker Compose with Postgres. Config via env vars. `slog`, request-ID middleware, `/healthz`, `/readyz`.
- goose wired up, empty migration applies cleanly.

**Done when:** `docker compose up` starts the API, `/readyz` is green, and CI runs lint and tests.

## Phase 1: Contract and money primitives

- Write `api/openapi.yaml` from `03-api.md`. Set up `oapi-codegen`.
- `internal/money`: `Currency`, `Amount`, strict parse and format, checked arithmetic, rounding (half-even).
- Migration 001: `currencies`, `accounts`, `transfers`, `entries`, `idempotency_keys`, `fx_rates`, constraints, immutability triggers, seed data.

**Done when:** `money` has table-driven and fuzz tests (parse/format round-trip, overflow, 0/2/3-decimal currencies); the migration applies and rolls back.

## Phase 2: Accounts CRUD (done)

- `account.Service` and the Postgres store. Status transition rules. Optimistic locking with `version`.
- Handlers for `POST/GET/PATCH/DELETE /accounts`, `/currencies`.
- Integration tests on testcontainers Postgres.
- Also delivered here: idempotent `POST /accounts` via the shared `idempotency` package (reused by phase 3), and 501 stubs for the endpoints of later phases.

**Done when:** all CRUD rules in requirements §3.1 and §4 are covered by tests, including an invalid transition and closing a non-empty account.

## Phase 3: Ledger engine, same-currency (the core) (done)

- `ledger.Service.Transfer`, implementing architecture §5: idempotency row, ordered `FOR UPDATE` locks, entries, balance update, retry on 40P01/40001.
- Deposits and withdrawals through the `external` system account.
- Error mapping, handlers for `/transfers`, `/deposits`, `/withdrawals`.

**Done when** (these tests are the acceptance gate for the whole project):
1. 1,000 concurrent random transfers across 20 accounts: no negative balances, total money conserved, `balance = SUM(entries)` per account.
2. 100 concurrent requests with the **same** idempotency key: exactly one transfer, all callers get the same response.
3. Same key with a different body gives `409`.
4. Opposite-direction transfers (A→B and B→A) run in a loop: no deadlock errors reach the client.
5. Fault injection: kill the transaction before commit leaves no partial state.
6. Insufficient funds under concurrency: exactly the affordable number of transfers succeed.

## Phase 4: FX and cross-currency transfers (done)

- `fx.RateProvider`, `cmd/nbank-mock` (static table, jitter, latency and error injection), HTTP client, cache, `fx_rates` audit insert.
- Converter: cross rates, minor-unit scaling, half-even rounding, dust rejection, staleness check.
- 4-leg postings through the `fx` system accounts. `/fx/rates`, `/fx/quote`.
- Enable EUR/GBP/JPY (and KWD in tests) to prove the model is currency-agnostic.

**Done when:** John(USD)→Sara(EUR) works end to end. Per-currency ledger sums are 0. Tests cover 0-decimal (JPY) and 3-decimal (KWD) currencies, a stale rate (`503`), a provider outage (nothing persisted, retry succeeds) and a replay (the rate is not re-fetched).

## Phase 5: History and reconciliation (done)

- `GET /accounts/{id}/entries` (cursor pagination, filters), `GET /transfers`, `GET /transfers/{id}`.
- Reconciliation command and metrics (architecture §9).
- Index review with `EXPLAIN` on 1M entries.

**Done when:** pagination is stable under concurrent inserts (no duplicate or skipped rows), and reconciliation reports clean after the phase 3 and 4 stress tests.

## Phase 6: UI (done)

- Vite + React + TS app. Generated API client. Screens from `04-ui.md`.
- Conversion preview and idempotency-key handling on the send form.
- Component tests plus 3 Playwright flows against Compose.

**Done when:** a user can create accounts, fund them, send same-currency and cross-currency transfers and browse the history, entirely from the UI.

## Phase 7: Hardening (post-MVP backlog)

- AuthN/Z (API keys or OIDC at a gateway), per-client idempotency key scoping, rate limiting.
- Binding FX quotes (lock a rate for N seconds), "recipient gets exactly X" transfers.
- Fees and spread as extra legs. Real national-bank feed(s) behind `RateProvider`.
- Idempotency key cleanup job, partitioning `entries` by time, read replicas for history.
- Load test (k6) and a published throughput baseline. Backup and restore runbook.

## Risks and mitigations

| Risk | Mitigation |
|------|------------|
| Rounding or FX bugs create or destroy money | Integer minor units, a single rounding function, per-currency zero-sum checks in every test, reconciliation job |
| Hot-account contention | System accounts are lock-free by design (arch §5.3). The customer hot-account strategy is documented but deferred |
| Idempotency window gaps (crash between steps) | Idempotency row written in the same DB transaction as the money movement |
| Rate provider outage | Fail closed (`503`). Nothing persisted, so the client can retry safely with the same key |
| Scope creep into PII or auth | Explicit out-of-scope list in requirements; `owner_ref` is opaque |
| Spec and code drift | Spec-first OpenAPI, generated server stubs and TS client, CI check that regenerates and diffs |

## Suggested order of work and sizing

| Phase | Rough size |
|-------|-----------|
| 0 Foundations | 0.5–1 day |
| 1 Contract and money | 1–2 days |
| 2 Accounts CRUD | 1–2 days |
| 3 Ledger (same-currency) | 3–4 days |
| 4 FX | 2–3 days |
| 5 History and reconciliation | 1–2 days |
| 6 UI | 4–5 days |
| **MVP total** | **about 3 weeks for one engineer** |
