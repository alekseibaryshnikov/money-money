# money-money

An account service for bank accounts: balances and transaction history, nothing about the
people who own them. It moves money between accounts with transfers that are **atomic,
idempotent and safe under concurrency**, and it **converts currencies automatically** when the
two accounts differ (rates come from a mock national bank). It started with USD and supports any
ISO 4217 currency: USD, EUR, GBP, JPY (0 decimals) and KWD (3 decimals) are enabled out of the box.

**Stack:** Go · PostgreSQL · React (TypeScript)

## Run it locally

You need **Docker** (Desktop) and **make**. Nothing else: Go and Node run inside the containers.

```
make demo
```

That builds and starts everything, loads demo accounts and transfers, and prints the URLs:

| What | URL |
|------|-----|
| Web UI | http://localhost:3000 |
| API | http://localhost:8080/v1/accounts |
| Metrics (Prometheus) | http://localhost:8080/metrics |
| Mock national bank | http://localhost:18090/rates |

Other useful targets (`make help` lists them all):

| Command | What it does |
|---------|--------------|
| `make up` / `make down` | start / stop (data is kept in a volume) |
| `make clean` | stop and delete all data |
| `make seed` | load demo data; running it again changes nothing (every request is idempotent) |
| `make logs` | follow the logs |
| `make reconcile` | check every ledger invariant against the live database |
| `make bank-stale` | the bank publishes 48h-old rates: within 30s cross-currency transfers are refused (503) while same-currency ones keep working |
| `make bank-outage` | the bank goes down: the service keeps using the last good rates while they are under 24h old (`FX_MAX_RATE_AGE`), then refuses |
| `make bank-restore` | the bank is healthy again |
| `make bank-rates RATES=USD=1.20` | move a rate |

**Ports busy?** Every host port can be moved:
`WEB_HOST_PORT`, `API_HOST_PORT`, `PG_HOST_PORT` (default 5433) and `NBANK_HOST_PORT` (default 18090),
for example `API_HOST_PORT=9080 make up`. (In PowerShell: `$env:API_HOST_PORT=9080; make up`.)

### Develop

| Command | Needs |
|---------|-------|
| `make test` | Go 1.26 and Docker (integration tests start their own Postgres) |
| `make test-large` | the same, plus a 1,000,000-entry index check |
| `make web-dev` | Node 22+; UI dev server on :5173, proxying `/v1` to the API on :8080 |
| `make web-test` / `make e2e` | Node; e2e drives Google Chrome against the running stack |
| `make generate` | regenerates Go server stubs and TS types from `api/openapi.yaml` |

## How it works, in six decisions

1. **Double-entry ledger.** Every movement is a transfer made of immutable entries that sum to
   zero per currency. History comes for free, and the database itself rejects an unbalanced
   transfer at commit and any update or delete of ledger rows.
2. **Integers, never floats.** Amounts are `int64` minor units in storage and decimal strings in
   the API. Rounding happens in exactly one place (half-even, on conversion).
3. **One transaction per request.** The idempotency claim, row locks, entries, balances and the
   stored response commit together or not at all, so a retry can never charge twice, even after a
   crash just before commit (tested by killing the connection at that moment).
4. **Locks in a global order.** Customer accounts are locked one by one in id order, so
   concurrent transfers cannot deadlock. System accounts are never locked, so they are no
   bottleneck. Removing the ordering makes the tests fail with real deadlocks.
5. **Conversion outside the lock, through an FX desk.** The rate is fetched before the transaction
   (never while holding locks) and never for a replay. A conversion posts four entries through
   per-currency FX-desk accounts, so every currency still balances. A stale or missing rate fails
   the transfer; the service never guesses.
6. **Currencies are data.** Enabling one is configuration (`ENABLED_CURRENCIES`); adding a new
   one is a row in a table.

The details, with the reasoning behind each choice, are in the docs:

| Doc | What's in it |
|-----|--------------|
| [01-requirements.md](docs/01-requirements.md) | scope, functional and non-functional requirements |
| [02-architecture.md](docs/02-architecture.md) | money model, schema, the transfer algorithm, FX, observability |
| [03-api.md](docs/03-api.md) | REST API (the contract itself is [api/openapi.yaml](api/openapi.yaml)) |
| [04-ui.md](docs/04-ui.md) | UI screens and rules |
| [05-implementation-plan.md](docs/05-implementation-plan.md) | the phases, their acceptance tests, the post-MVP backlog |

## Layout

```
api/openapi.yaml         the API contract (Go stubs and TS types are generated from it)
cmd/api                  the service
cmd/nbank-mock           mock national bank rate feed (with failure injection)
cmd/reconcile            ledger invariant checker
cmd/seed                 demo data loader
internal/money           amounts, currencies, rounding
internal/account         account lifecycle
internal/ledger          transfer rules and orchestration
internal/fx              exchange rates: feed client, cache, cross rates
internal/history         transaction history and the transfer feed
internal/reconcile       the ledger invariants
internal/store/postgres  persistence: transactions, locking, retries
internal/httpapi         HTTP handlers and error mapping
migrations/              SQL schema
web/                     React UI
deploy/                  docker compose
```

## Status

All MVP phases (0–6) are done. Phase 7 in the implementation plan is the post-MVP backlog:
authentication, binding FX quotes, fees, a real rate feed, partitioning and load testing.
