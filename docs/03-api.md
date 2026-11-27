# 03 — API specification (v1 draft)

Base path: `/v1`. JSON only. The final contract lives in `api/openapi.yaml` (phase 1). This
document is the human-readable draft.

**Conventions**

- Amounts: decimal strings in major units, e.g. `"100.50"`. Currency: ISO 4217 uppercase.
- IDs: UUIDv7 strings. Timestamps: RFC 3339 UTC.
- Money-moving `POST`s require the `Idempotency-Key` header.
- Errors: RFC 9457 problem JSON (see architecture §8).
- Pagination: cursor-based, `?limit=50&cursor=…`. The response carries `next_cursor` (null at the end).

## Accounts

### `POST /v1/accounts`
```json
{ "currency": "USD", "label": "John – main", "owner_ref": "usr_8f3a" }
```
→ `201`
```json
{ "id": "0193…", "currency": "USD", "balance": "0.00", "status": "active",
  "label": "John – main", "owner_ref": "usr_8f3a", "version": 1,
  "created_at": "2026-11-27T10:00:00Z", "updated_at": "2026-11-27T10:00:00Z" }
```

### `GET /v1/accounts`
Filters: `currency`, `status`, `owner_ref`. Customer accounts only. → `200 { items: [...], next_cursor }`

### `GET /v1/accounts/{id}`
→ `200` (same shape as above). The `ETag` header carries `version`.

### `PATCH /v1/accounts/{id}`
Headers: `If-Match: <version>` (required). Body: any of `label`, `owner_ref`, `status` (`active` | `frozen`).
→ `200` updated account. `409 version_conflict` on a stale version. Closing is done via `DELETE`.

### `DELETE /v1/accounts/{id}`
Closes the account. → `204`. `409 account_not_empty` when the balance is non-zero.
Closing an already closed account is a no-op, so the call is idempotent. The account stays readable.

## Money movement

### `POST /v1/transfers`
Headers: `Idempotency-Key: <string>` (required)
```json
{ "source_account_id": "0193…john", "dest_account_id": "0193…sara",
  "amount": "100.00", "currency": "USD", "description": "Dinner" }
```
`currency` must equal the **source** account's currency (explicit on purpose: it prevents unit mistakes).

→ `201` (first call) or `200` with header `Idempotent-Replay: true` (replay)
```json
{ "id": "0194…", "type": "transfer", "status": "completed",
  "source": { "account_id": "0193…john", "amount": "100.00", "currency": "USD" },
  "destination": { "account_id": "0193…sara", "amount": "92.00", "currency": "EUR" },
  "fx": { "rate": "0.920000000000", "base": "USD", "quote": "EUR",
          "source": "nbank-mock", "as_of": "2026-11-27T09:00:00Z" },
  "description": "Dinner", "created_at": "2026-11-27T10:01:12Z" }
```
`fx` is `null` for same-currency transfers.

Errors: `400`, `404 account_not_found`, `409 idempotency_key_reused`, `422` (`insufficient_funds`,
`account_not_active`, `same_account`, `currency_mismatch`, `amount_too_small`), `503 fx_rate_unavailable`.
A replay of a cross-currency transfer returns the original conversion; the rate is not looked up again.

### `POST /v1/deposits` and `POST /v1/withdrawals`
Funding operations against the system `external` account. Same idempotency rules.
```json
{ "account_id": "0193…", "amount": "500.00", "currency": "USD", "description": "Initial top-up" }
```
→ `201` with the same transfer shape (`type: "deposit"` / `"withdrawal"`).

### `GET /v1/transfers/{id}`
→ `200` transfer.

## History

### `GET /v1/accounts/{id}/entries`
Filters: `from`, `to` (timestamps), `type` (`transfer|deposit|withdrawal`), `direction` (`debit|credit`),
`limit`, `cursor`. Order: newest first.
```json
{ "items": [
    { "entry_id": "9812", "transfer_id": "0194…", "type": "transfer", "direction": "debit",
      "amount": "100.00", "currency": "USD", "balance_after": "400.00",
      "counterparty_account_id": "0193…sara",
      "fx": { "rate": "0.92", "converted_amount": "92.00", "converted_currency": "EUR" },
      "description": "Dinner", "created_at": "2026-11-27T10:01:12Z" } ],
  "next_cursor": "eyJpZCI6OTgxMX0" }
```
Only the account's own entries are returned; the internal FX-desk legs are not exposed.
`from` is inclusive, `to` exclusive. `counterparty_account_id` is null for deposits and withdrawals.
In `fx`, `converted_amount`/`converted_currency` are the other side of the transfer: what the
recipient got (on a debit) or what the sender sent (on a credit). Paging is gap-free even while
new entries arrive. Closed accounts keep their history readable.

### `GET /v1/transfers`
Global feed for the UI: filters `account_id` (either side), `type`, `from`, `to`; cursor-paginated,
newest first. `GET /v1/transfers/{id}` returns one transfer, or `404 transfer_not_found`.

## FX and reference data

### `GET /v1/fx/rates?base=USD&quote=EUR`
Current rate from the provider (`rate` with 12 decimals, `source`, `as_of`).
`503 fx_rate_unavailable` when the bank is unreachable or its data is older than `FX_MAX_RATE_AGE`.

### `GET /v1/fx/quote?source_currency=USD&dest_currency=EUR&amount=100.00`
Non-binding preview: `{ "dest_amount": "92.00", "rate": "…", "as_of": "…" }`.
(A binding quote that locks the rate is planned for phase 6.)

### `GET /v1/currencies`
Enabled currencies with their `minor_units`.

## Ops

`GET /healthz`, `GET /readyz`, `GET /metrics` (Prometheus; not in the OpenAPI spec).
