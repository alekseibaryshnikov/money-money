# money-money

An account service: it stores bank accounts (balance and transaction history only, no personal data)
and moves money between them. Transfers are atomic, idempotent and safe under concurrency, and
cross-currency transfers are converted automatically. USD first, built to support any ISO 4217 currency.

**Stack:** Go, PostgreSQL, React (TypeScript).

**Status:** Phases 0-3 done (foundations; contract, money primitives, schema; accounts CRUD; ledger engine for same-currency transfers, deposits and withdrawals). Next: Phase 4 (FX). History and FX endpoints, and cross-currency transfers, return 501 until their phases.

## Quick start

```
make up      # postgres (host port 5433) + api on :8080
curl localhost:8080/readyz
make test       # integration tests need Docker (testcontainers)
make generate   # regenerate API stubs from api/openapi.yaml
make down
```

## Documentation

| Doc | What's in it |
|-----|--------------|
| [01-requirements.md](docs/01-requirements.md) | Scope, functional and non-functional requirements, open questions |
| [02-architecture.md](docs/02-architecture.md) | Components, money model, double-entry ledger, DB schema, the transfer algorithm, FX design |
| [03-api.md](docs/03-api.md) | REST API draft |
| [04-ui.md](docs/04-ui.md) | UI screens and rules |
| [05-implementation-plan.md](docs/05-implementation-plan.md) | Phased plan, acceptance tests, risks, estimates |

## Key design decisions

1. **Double-entry ledger.** Every transfer is a set of immutable entries that sum to zero per currency. History falls out of it for free, and fees or FX legs are just more entries.
2. **Integer minor units** in storage and domain. Decimal strings in the API. No floats anywhere.
3. **Idempotency record and money movement commit in one Postgres transaction.** There is no window for a double charge.
4. **Row locks taken in id order** (`SELECT … FOR UPDATE`) prevent deadlocks. Balances are protected by a `CHECK (balance >= 0)` constraint as a last line of defence.
5. **FX behind a `RateProvider` interface.** v1 uses a mock National Bank service. The rate used is stored on each transfer.
6. **Currencies are data, not code.** Enabling a new currency is a row in a table.
