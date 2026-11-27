# 01 — Requirements

## 1. Purpose

**money-money** is an account service. It holds bank accounts (balances and transaction
history) and moves money between them. It is a ledger, not a customer database.

## 2. Scope

### In scope (v1)

| # | Capability | Notes |
|---|------------|-------|
| R1 | Store accounts: currency, current balance, status | USD only at launch. The model is multi-currency from day one. |
| R2 | Store the full, immutable transaction history | Append-only. Never updated or deleted. |
| R3 | Transfer money between accounts | Idempotent, atomic, safe under concurrent load. |
| R4 | Deposits and withdrawals (money entering or leaving the system) | Needed to fund accounts; modelled as transfers against system accounts. |
| R5 | Automatic currency conversion on cross-currency transfers | The rate comes from a "National Bank" provider, mocked in v1. |
| R6 | CRUD for accounts | Used by the UI. "Delete" means *close*. See §4. |
| R7 | Web UI | Account list, account details with transaction history, create/edit/close account, make a transfer. |

### Out of scope (v1)

- **Personal data.** No names, addresses, emails, phone numbers or document numbers. An account
  can carry an opaque `owner_ref` (a string the calling system owns). The service never interprets it.
- Authentication and authorization. Planned as a gateway or middleware concern later (see §6).
- Overdrafts and credit lines. Balances can never go negative.
- Fees and FX spread. The data model leaves room for them (a `fee` leg), but v1 charges nothing.
- Scheduled or recurring payments, reversals or chargebacks (a reversal is a new, compensating transfer).
- Interest, statements, regulatory reporting.

## 3. Functional requirements

### 3.1 Accounts

- An account has exactly one currency, fixed at creation (ISO 4217 code, e.g. `USD`, `EUR`, `JPY`).
- Balance is derived from the ledger and cached on the account row. Both are updated in the same DB transaction.
- Status lifecycle: `active` → `frozen` ↔ `active` → `closed` (terminal).
  - `frozen`: can't send or receive. Can still be read.
  - `closed`: only allowed when the balance is exactly zero. Can still be read.
- Updatable fields: `status`, `owner_ref`, `label`. **The balance is never set directly**: it changes only through ledger postings.

### 3.2 Transfers

- Input: source account, destination account, amount, the amount's currency, idempotency key, optional description.
- The amount is given in the **source** currency in v1 ("send 100 USD"). Later: allow the destination amount to be fixed ("Sara must receive exactly 90 EUR").
- Rejected when the source equals the destination, the amount is ≤ 0, an account is not `active`, funds are insufficient, the currency is unsupported, or the amount has more decimal places than the currency allows (e.g. 0.001 USD, 1.5 JPY).
- **Atomic**: either every ledger entry and balance change is committed, or none is.
- **Idempotent**: repeating a request with the same `Idempotency-Key` and the same body returns the original result and moves no money. The same key with a different body is rejected with `409 Conflict`.
- **Concurrency-safe**: any number of concurrent transfers touching the same accounts must leave balances consistent (no lost updates, no negative balances, no deadlocks that surface to clients).

### 3.3 Currency conversion

- When source and destination currencies differ, the service converts automatically.
  Example: John (USD) sends 100.00 USD to Sara (EUR). John is debited 100.00 USD and Sara is credited 100 × rate EUR.
- The rate comes from a `RateProvider`. v1 ships a **mock National Bank** provider (configurable fixed rates, with optional jitter for testing).
- The rate actually used, its source and its timestamp are stored with the transfer, so history can always be explained.
- Rounding: the converted amount is rounded to the destination currency's minor unit using **banker's rounding (half-even)**. The rounding policy lives in one place.
- Stale rates: if the provider's rate is older than a configured maximum age (default 24h), cross-currency transfers fail with `503`. They never fall back to a guessed rate.

### 3.4 Transaction history

- Per account: a chronological list of entries showing direction (debit/credit), amount, balance after, counterparty account, transfer type, FX details if any, and timestamp.
- Cursor-based pagination, newest first, with filters by date range and type.
- Entries are immutable.

## 4. CRUD semantics for accounts

| Operation | Behaviour |
|-----------|-----------|
| Create | `POST /accounts` with `currency`, optional `owner_ref`, `label`. Balance starts at 0. |
| Read | `GET /accounts/{id}`, `GET /accounts?currency=&status=&owner_ref=` |
| Update | `PATCH /accounts/{id}`: `label`, `owner_ref`, `status` (only valid transitions). Optimistic concurrency via `If-Match: <version>`. |
| Delete | `DELETE /accounts/{id}` = **close**. Allowed only at zero balance. Rows are never physically deleted, because the ledger must keep referring to them. |

## 5. Non-functional requirements

| Area | Target |
|------|--------|
| Correctness | Ledger invariant: for every currency, the sum of all entries is 0 (double entry). Checked by tests and by a reconciliation job. |
| Money representation | Never floating point. Integers in minor units in storage; decimal strings in the API. |
| Consistency | Strong consistency for balances (single Postgres primary). |
| Latency | p99 < 100 ms for a same-currency transfer on a warm DB (single node, local). |
| Throughput | Linear in disjoint account pairs. Hot accounts are serialized by design (see architecture §5). |
| Durability | Committed transfer = durable (Postgres `synchronous_commit=on`). |
| Observability | Structured JSON logs, request ID propagation, Prometheus metrics (transfer count/latency/failures by reason). |
| Auditability | Every money movement is traceable: transfer → entries → rate snapshot. |

## 6. Open questions

These have working answers so we can proceed. Each should be confirmed.

1. **Auth.** Assumed out of scope for v1 (internal network only). Add API keys or OIDC at a gateway in phase 7.
2. **Funding.** Assumed deposits and withdrawals are exposed as API operations against a per-currency "external" system account (simulating a bank rail).
3. **Which side is fixed in FX transfers.** v1 fixes the source amount. Is "recipient gets exactly X" needed soon?
4. **Rate locking.** v1 takes the rate at execution time. A quote → confirm flow (rate locked for N seconds) is planned for phase 6.
5. **FX fees or spread.** None in v1.
6. **Retention.** Assumed history is kept forever.
