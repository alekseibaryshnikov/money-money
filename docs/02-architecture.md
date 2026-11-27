# 02 — Architecture

## 1. Overview

```
┌──────────────┐  HTTPS/JSON   ┌───────────────────────────── account-service (Go) ──────────────────────────┐
│  React UI    │ ────────────▶ │ httpapi (chi, OpenAPI)                                                     │
│ (Vite + TS)  │               │   │                                                                         │
└──────────────┘               │   ├── account.Service    CRUD, status lifecycle                             │
                               │   ├── ledger.Service     transfers / deposits / withdrawals (posting engine)│
                               │   │      ├── idempotency  (same DB transaction)                             │
                               │   │      └── fx.Converter ── fx.RateProvider ──▶ National Bank (mock)       │
                               │   └── store/postgres     pgx + sqlc, tx helper with retry                   │
                               └───────────────────────────────────────────┬─────────────────────────────────┘
                                                                           ▼
                                                                    PostgreSQL 17
```

It's a single deployable Go binary (a modular monolith). Postgres is the only state, and the
source of truth for balances, ledger and idempotency. There is no cache in front of balances,
because correctness matters more than read latency here.

## 2. Tech choices

| Concern | Choice | Why |
|---------|--------|-----|
| Language | Go 1.26 | Requested |
| HTTP router | `go-chi/chi/v5` | Small, idiomatic, `net/http` compatible |
| API contract | OpenAPI 3.0.3 (`api/openapi.yaml`), spec-first | One contract for Go strict-server stubs (`oapi-codegen`, run via `go tool`) and the TS client (`openapi-typescript`). 3.0 rather than 3.1 because oapi-codegen's 3.1 support is incomplete. |
| DB driver | `jackc/pgx/v5` (pgxpool) | Fastest native driver. Good error codes for retry logic. |
| Queries | `sqlc` | Type-safe SQL, no ORM magic around money |
| Migrations | `pressly/goose` | Plain SQL files, embeddable |
| Decimal math | `shopspring/decimal` (FX only) | Exact decimal arithmetic for rates. Stored amounts stay `int64`. |
| Logging | `log/slog` (JSON) | stdlib |
| Metrics | `prometheus/client_golang` | `/metrics` |
| Tests | stdlib `testing`, `testcontainers-go` (Postgres) | Real DB for concurrency tests |
| UI | React 19 + TypeScript + Vite, TanStack Query, React Router, Mantine | Fast CRUD tables and forms |
| Local env | Docker Compose (postgres, api, nbank-mock, web) | One-command start |

## 3. Money model

### 3.1 Representation

- **Storage and domain:** `int64` **minor units** plus a currency code. `100.50 USD` → `10050`; `1500 JPY` → `1500`; `1.234 KWD` → `1234`.
- **Currency metadata** comes from a `currencies` table (ISO 4217 code, `minor_units` exponent, `enabled` flag). Adding a currency = inserting a row and enabling it. No code changes.
- **API:** amounts are **decimal strings** (`"100.50"`) plus a currency. Floats are never accepted. Too many decimal places is a validation error, not silent rounding.
- **Overflow:** the `money` package uses checked add/sub. The limit is about 9.2×10¹⁶ USD, which is enough. Overflow is a hard error.

```go
package money

type Currency struct { Code string; MinorUnits uint8 }
type Amount   struct { Minor int64; Currency Currency }   // immutable value type

func Parse(s string, c Currency) (Amount, error)          // "100.50" -> 10050, strict
func (a Amount) String() string                           // 10050 -> "100.50"
func (a Amount) Add(b Amount) (Amount, error)             // currency + overflow checked
```

### 3.2 Double-entry ledger

Every money movement is a **transfer** made of **entries** (postings). For each transfer and
**each currency**, the entries sum to zero. That's the core invariant of the system.

There are three kinds of account:

| Kind | Example | Balance may go negative? | Cached balance? |
|------|---------|--------------------------|-----------------|
| `customer` | John's USD account | **No** (DB `CHECK`) | Yes, `accounts.balance` |
| `system:external` | `external/USD`: the outside world (bank rail) | Yes | No (derived) |
| `system:fx` | `fx/USD`, `fx/EUR`: the FX desk's position per currency | Yes | No (derived) |

**Deposit 500.00 USD to John:**

| account | amount (minor) |
|---------|---------------:|
| external/USD | −50000 |
| John (USD) | +50000 |

**John (USD) sends 100.00 USD to Sara (EUR), rate USD→EUR = 0.920000:**

| account | currency | amount (minor) |
|---------|----------|---------------:|
| John | USD | −10000 |
| fx/USD | USD | +10000 |
| fx/EUR | EUR | −9200 |
| Sara | EUR | +9200 |

USD sums to 0 and EUR sums to 0. The FX desk now holds +100 USD and −92 EUR. That's exactly
the position a real bank would need to hedge, and it's visible from the ledger alone.

This structure makes fees, spreads and multi-hop conversions later just *more legs* in the
same transfer. No schema change is needed.

## 4. Data model (PostgreSQL)

```sql
CREATE TABLE currencies (
  code        CHAR(3)  PRIMARY KEY,           -- ISO 4217
  minor_units SMALLINT NOT NULL CHECK (minor_units BETWEEN 0 AND 4),
  enabled     BOOLEAN  NOT NULL DEFAULT false
);

CREATE TABLE accounts (
  id          UUID        PRIMARY KEY,         -- UUIDv7 (time-ordered), generated in Go
  kind        TEXT        NOT NULL CHECK (kind IN ('customer','system_external','system_fx')),
  currency    CHAR(3)     NOT NULL REFERENCES currencies(code),
  balance     BIGINT      NOT NULL DEFAULT 0,  -- minor units; cached for customer accounts
  status      TEXT        NOT NULL DEFAULT 'active' CHECK (status IN ('active','frozen','closed')),
  owner_ref   TEXT,                            -- opaque external reference, NOT personal data
  label       TEXT,
  version     BIGINT      NOT NULL DEFAULT 1,  -- optimistic concurrency for PATCH
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  closed_at   TIMESTAMPTZ,
  CONSTRAINT customer_non_negative CHECK (kind <> 'customer' OR balance >= 0),
  CONSTRAINT closed_is_zero        CHECK (status <> 'closed' OR balance = 0)
);
CREATE UNIQUE INDEX one_system_account_per_currency ON accounts (kind, currency) WHERE kind <> 'customer';
CREATE INDEX accounts_owner_ref ON accounts (owner_ref) WHERE owner_ref IS NOT NULL;

CREATE TABLE transfers (
  id               UUID        PRIMARY KEY,    -- UUIDv7
  type             TEXT        NOT NULL CHECK (type IN ('transfer','deposit','withdrawal')),
  source_account   UUID        NOT NULL REFERENCES accounts(id),
  dest_account     UUID        NOT NULL REFERENCES accounts(id),
  source_amount    BIGINT      NOT NULL CHECK (source_amount > 0),
  source_currency  CHAR(3)     NOT NULL REFERENCES currencies(code),
  dest_amount      BIGINT      NOT NULL CHECK (dest_amount > 0),
  dest_currency    CHAR(3)     NOT NULL REFERENCES currencies(code),
  fx_rate          NUMERIC(24,12),             -- NULL when same currency
  fx_rate_source   TEXT,
  fx_rate_as_of    TIMESTAMPTZ,
  description      TEXT,
  idempotency_key  TEXT        NOT NULL,
  created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  CHECK (source_account <> dest_account),
  CHECK ((source_currency = dest_currency) = (fx_rate IS NULL))
);

CREATE TABLE entries (
  id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  transfer_id   UUID        NOT NULL REFERENCES transfers(id),
  account_id    UUID        NOT NULL REFERENCES accounts(id),
  currency      CHAR(3)     NOT NULL,
  amount        BIGINT      NOT NULL CHECK (amount <> 0),  -- +credit / -debit
  balance_after BIGINT,                                     -- set for customer accounts only
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX entries_account_history ON entries (account_id, id DESC);
CREATE INDEX entries_transfer        ON entries (transfer_id);

CREATE TABLE idempotency_keys (
  key            TEXT        PRIMARY KEY,      -- later: (client_id, key)
  request_hash   BYTEA       NOT NULL,         -- SHA-256 of canonical request body + route
  response_code  SMALLINT,                     -- NULL until the request finishes
  response_body  JSONB,
  transfer_id    UUID        REFERENCES transfers(id),
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE fx_rates (                        -- audit trail of every rate we fetched
  id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  base       CHAR(3)        NOT NULL,
  quote      CHAR(3)        NOT NULL,
  rate       NUMERIC(24,12) NOT NULL CHECK (rate > 0),
  source     TEXT           NOT NULL,
  as_of      TIMESTAMPTZ    NOT NULL,
  fetched_at TIMESTAMPTZ    NOT NULL DEFAULT now()
);
```

Beyond the sketch above, the migration (`migrations/00002_schema.sql`) adds composite foreign keys `(account_id, currency) -> accounts(id, currency)` on `entries` and `transfers`, so a row can never carry a currency different from its account's. A deferred constraint trigger on `entries` rejects, at COMMIT, any transfer whose entries do not sum to zero per currency.

Immutability is enforced in the DB, not just by convention. A trigger on `entries` and
`transfers` raises on `UPDATE` and `DELETE`, and the app's DB role is granted only
`INSERT, SELECT` on those tables.

Seed migration: `USD` (enabled, 2), `EUR` (2), `GBP` (2), `JPY` (0), `KWD` (3), all with
`enabled=false` except USD, plus one `system_external` and one `system_fx` account per seeded currency.

## 5. Transfer execution: atomicity, idempotency, concurrency

### 5.1 Algorithm

```
POST /v1/transfers   (Idempotency-Key: k)

 0. Validate the request shape; parse amount strictly (minor units of source currency).
 1. Fast path: SELECT idempotency_keys WHERE key = k.
      found & hash matches   → replay stored response (HTTP status + body).
      found & hash differs   → 409 idempotency_key_reused.
 2. Read both accounts (no lock) to learn currencies.
    If currencies differ → fetch rate from fx.RateProvider  (OUTSIDE the DB transaction;
    never hold row locks while doing network I/O). Compute dest amount (half-even rounding).
 3. BEGIN (READ COMMITTED)
 4.   INSERT INTO idempotency_keys (key, …) … ← placeholder row.
        A concurrent request with the same key blocks here on the PK until we finish,
        then sees the conflict (INSERT … ON CONFLICT DO NOTHING affects 0 rows) → reads our
        stored response and replays it.
 5.   One `SELECT … WHERE id = $1 FOR UPDATE` per customer account, issued in ascending id
        order (one statement each, because a multi-row SELECT … FOR UPDATE does not promise
        its lock order). A global order ⇒ no lock-order deadlocks. Verified by mutation:
        removing the ordering makes the opposite-direction test fail with 40P01.
        System accounts are NOT locked (see 5.3).
 6.   Re-check under lock: status = active, currencies unchanged, balance ≥ amount.
        Business rejection that depends on state (insufficient funds, account not active) →
        store the rejection in the idempotency row and COMMIT (no entries). Retrying the same
        key returns the same 422; a new attempt under new conditions needs a new key.
        Errors that depend only on the request or on immutable account properties (invalid
        amount, same account, currency mismatch, unknown account) are NOT stored: the
        transaction rolls back and the key stays free.
 7.   INSERT transfers; INSERT entries (2 or 4 legs);
      UPDATE accounts SET balance = balance + Δ, updated_at = now() … RETURNING balance
        (balance_after written to entries). `version` is NOT bumped: it counts changes to
        label / owner_ref / status, so a transfer never makes a client's PATCH fail with
        a stale If-Match.
 8.   UPDATE idempotency_keys SET response_code = 201, response_body = …, transfer_id = …
 9. COMMIT
10. On SQLSTATE 40P01 (deadlock) / 40001 (serialization): roll back, retry from step 3
    (max 3 attempts, jittered backoff). On other errors: roll back, nothing is persisted,
    the client may retry with the same key safely.
```

### 5.2 Why this is correct

- **Atomicity.** Steps 4–8 run in one Postgres transaction. A crash at any point leaves either
  everything or nothing, including the idempotency record. There is no "money moved but key
  not saved" window.
- **Idempotency.** The idempotency row is written in the *same* transaction as the money
  movement. A duplicate request either sees the committed row and replays it, or blocks on the
  PK insert and then replays. Two transfers can never be created for one key. As a second
  guard, `transfers.idempotency_key` is `UNIQUE`.
- **No lost updates.** Balances change through `balance = balance + Δ` on rows we hold
  `FOR UPDATE`. The `CHECK (balance >= 0)` constraint is a last line of defence even if
  application logic were wrong.
- **No deadlocks between transfers.** Locks are always acquired in ascending account id order.
  The retry loop covers anything unexpected.
- **Transient failures aren't cached.** Rate-provider outages, DB errors and timeouts don't
  store an idempotency result, so a retry can still succeed. Only *deterministic* outcomes
  (success, business rejection) are stored.

### 5.3 Hot system accounts

`external/USD` and `fx/USD` take part in every deposit and every FX transfer. Locking them and
updating a cached balance would serialize the whole system on one row. So:

- System accounts are **never locked** and have **no cached balance** (`balance_after IS NULL`).
- Their balance is computed as `SUM(entries.amount)`, for reporting and reconciliation only.
- They can go negative by design, so there's nothing to check under lock.

If contention on *customer* hot accounts (e.g. a merchant) becomes an issue later, the options
are documented but deferred: sub-account sharding, or batching credits.

### 5.4 Idempotency key rules

- Required on every money-moving `POST`. Client-generated, 1–255 chars (UUID recommended).
- `request_hash` = SHA-256 over `method + route + canonical JSON body`.
- Retention is 7 days (a cleanup job deletes old rows). After that a reused key creates a new
  transfer. That's documented client behaviour, the same as at Stripe or Adyen.
- Account creation (`POST /accounts`) also accepts an optional `Idempotency-Key`, so a UI
  double-submit doesn't create two accounts.

## 6. Currency conversion

```go
package fx

type Rate struct {
    Base, Quote string
    Value       decimal.Decimal // 1 Base = Value Quote
    Source      string          // "nbank-mock"
    AsOf        time.Time
}

type RateProvider interface {
    Rate(ctx context.Context, base, quote string) (Rate, error)
}
```

- **Provider chain:** `CachingProvider(ttl) → NationalBankClient(HTTP)`. The HTTP client calls
  `nbank-mock`, a tiny separate binary that serves rates the way a national bank feed would:
  all currencies against one reference currency. Swapping in a real feed is a new client
  behind the same interface, plus config.
- **Cross rates:** the bank publishes `X/ref` rates. `EUR→JPY` is computed as `(JPY/ref) / (EUR/ref)`
  and rounded to 12 dp. The derived rate and *both* inputs are recorded.
- **Audit:** every fetched rate is inserted into `fx_rates`. The rate used is copied onto the transfer.
- **Staleness:** a rate older than `FX_MAX_RATE_AGE` (default 24h) causes `503 fx_rate_unavailable`.
- **Conversion:** `dest_minor = round_half_even(source_minor × rate × 10^(dest_exp − src_exp))`.
  If the result is `0` (dust), the transfer is rejected with `422 amount_too_small`.
- **Mock behaviour (configurable):** static rate table, optional ±jitter, optional injected
  latency and error rate, so we can test timeouts and stale-rate paths.

## 7. Project layout

```
money-money/
├── api/openapi.yaml               # API contract (source of truth)
├── cmd/
│   ├── api/                       # account-service main
│   └── nbank-mock/                # mock National Bank rate feed
├── internal/
│   ├── money/                     # Currency, Amount, parsing, rounding
│   ├── account/                   # account domain + service
│   ├── ledger/                    # transfer engine (algorithm in §5)
│   ├── fx/                        # RateProvider, cache, nbank client, converter
│   ├── idempotency/               # hashing, replay
│   ├── store/postgres/            # sqlc queries, tx helper with retry
│   ├── httpapi/                   # handlers, error mapping, middleware
│   └── config/
├── migrations/                    # goose SQL migrations
├── web/                           # React app (Vite)
├── deploy/docker-compose.yml
└── docs/
```

Dependency rule: `httpapi → account, ledger → store, fx, money`. Domain packages don't import
`httpapi`. `money` imports nothing internal.

## 8. Error model

Every error response uses one JSON shape (RFC 9457 Problem Details):

```json
{ "type": "https://money-money/errors/insufficient_funds",
  "title": "Insufficient funds", "status": 422,
  "code": "insufficient_funds", "detail": "Account 0193… has 50.00 USD, needs 100.00 USD",
  "request_id": "…" }
```

| code | HTTP |
|------|------|
| `validation_failed`, `invalid_amount`, `unsupported_currency` | 400 |
| `account_not_found` | 404 |
| `idempotency_key_reused`, `version_conflict`, `account_not_empty` | 409 |
| `insufficient_funds`, `account_not_active`, `amount_too_small`, `same_account`, `currency_mismatch` | 422 |
| `fx_rate_unavailable` | 503 |
| `not_implemented` | 501 (endpoints of later phases, and cross-currency transfers until phase 4) |

## 9. Observability and operations

- Every request gets a request ID (`X-Request-Id`, generated if missing), which is logged and returned.
- Metrics: `transfers_total{type,result,code}`, `transfer_duration_seconds`, `tx_retries_total`,
  `fx_rate_age_seconds`, `idempotent_replays_total`.
- **Reconciliation job** (cmd flag / cron): checks (a) per currency, `SUM(entries.amount) = 0`;
  (b) for each customer account, `balance = SUM(entries.amount)`. Any mismatch is a page-worthy alert.
- Health: `/healthz` (process), `/readyz` (DB reachable, migrations applied).

## 10. Security notes (for later phases)

- The service stores no PII by design. `owner_ref` must be an opaque ID; this is in the API docs.
- The DB role is least-privileged (no UPDATE/DELETE on ledger tables).
- AuthN/Z (API keys or OIDC at a gateway, scoping idempotency keys per client) is phase 7.
