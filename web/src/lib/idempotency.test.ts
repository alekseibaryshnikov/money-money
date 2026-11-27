import { describe, expect, it } from 'vitest';
import { ApiError } from '../api/client';
import { IdempotencyKeeper, outcomeOf } from './idempotency';

function counter() {
  let n = 0;
  return () => `key-${++n}`;
}

describe('IdempotencyKeeper', () => {
  it('creates a key lazily and keeps it until settled', () => {
    const k = new IdempotencyKeeper(counter());
    expect(k.peek()).toBeNull();
    expect(k.current()).toBe('key-1');
    expect(k.current()).toBe('key-1');
  });

  it('reuses the key after a network error (the request may have landed)', () => {
    const k = new IdempotencyKeeper(counter());
    k.current();
    k.settle(new ApiError(0, undefined, 'Failed to fetch'));
    expect(k.current()).toBe('key-1');
    k.settle(new TypeError('network'));
    expect(k.current()).toBe('key-1');
  });

  it('reuses the key after a 5xx, including 503 fx_rate_unavailable', () => {
    const k = new IdempotencyKeeper(counter());
    k.current();
    k.settle(new ApiError(503, { type: 't', title: 'x', status: 503, code: 'fx_rate_unavailable' }));
    expect(k.current()).toBe('key-1');
    k.settle(new ApiError(500));
    expect(k.current()).toBe('key-1');
  });

  it('rotates the key after a success', () => {
    const k = new IdempotencyKeeper(counter());
    k.current();
    k.settle();
    expect(k.current()).toBe('key-2');
  });

  it('rotates the key after a 4xx shown to the user', () => {
    const k = new IdempotencyKeeper(counter());
    k.current();
    k.settle(new ApiError(422, { type: 't', title: 'x', status: 422, code: 'insufficient_funds' }));
    expect(k.current()).toBe('key-2');
    k.settle(new ApiError(409, { type: 't', title: 'x', status: 409, code: 'idempotency_key_reused' }));
    expect(k.current()).toBe('key-3');
  });

  it('reset forgets the key', () => {
    const k = new IdempotencyKeeper(counter());
    k.current();
    k.reset();
    expect(k.current()).toBe('key-2');
  });

  it('uses crypto.randomUUID by default', () => {
    const k = new IdempotencyKeeper();
    expect(k.current()).toMatch(/^[0-9a-f-]{36}$/);
  });
});

describe('outcomeOf', () => {
  it('classifies outcomes', () => {
    expect(outcomeOf(undefined)).toBe('definitive');
    expect(outcomeOf(new ApiError(400))).toBe('definitive');
    expect(outcomeOf(new ApiError(499))).toBe('definitive');
    expect(outcomeOf(new ApiError(502))).toBe('retryable');
    expect(outcomeOf(new ApiError(0))).toBe('retryable');
    expect(outcomeOf(new Error('boom'))).toBe('retryable');
  });
});
