import { describe, expect, it } from 'vitest';
import { ApiError } from '../api/client';
import type { ProblemCode } from '../api/types';
import { describeError, messageForCode } from './problems';

const ALL_CODES: ProblemCode[] = [
  'validation_failed',
  'invalid_amount',
  'unsupported_currency',
  'account_not_found',
  'transfer_not_found',
  'idempotency_key_reused',
  'version_conflict',
  'account_not_empty',
  'insufficient_funds',
  'account_not_active',
  'amount_too_small',
  'same_account',
  'invalid_status_transition',
  'currency_mismatch',
  'not_implemented',
  'fx_rate_unavailable',
  'internal_error',
];

describe('problem code mapping', () => {
  it('has a friendly message for every code in the spec', () => {
    for (const code of ALL_CODES) expect(messageForCode(code), code).toBeTruthy();
  });

  it('maps specific codes', () => {
    expect(messageForCode('insufficient_funds')).toBe('There is not enough money on the account.');
    expect(messageForCode('transfer_not_found')).toBe('Transfer not found.');
    expect(messageForCode('version_conflict')).toMatch(/changed/);
  });

  it('returns undefined for unknown codes', () => {
    expect(messageForCode('something_new')).toBeUndefined();
    expect(messageForCode('toString')).toBeUndefined();
    expect(messageForCode(undefined)).toBeUndefined();
  });

  it('describeError uses the mapped message and keeps detail as secondary text', () => {
    const e = new ApiError(422, { type: 't', title: 'Insufficient funds', status: 422, code: 'insufficient_funds', detail: 'balance 5.00 < 10.00' });
    expect(describeError(e)).toEqual({
      message: 'There is not enough money on the account.',
      detail: 'balance 5.00 < 10.00',
      code: 'insufficient_funds',
      status: 422,
    });
  });

  it('describeError falls back to the title for an unknown code', () => {
    const e = new ApiError(418, { type: 't', title: 'Teapot', status: 418, code: 'teapot' as ProblemCode });
    expect(describeError(e).message).toBe('Teapot');
  });

  it('describeError handles network errors and bare 5xx', () => {
    expect(describeError(new ApiError(0, undefined, 'Failed to fetch')).message).toMatch(/reach the server/);
    expect(describeError(new ApiError(502)).message).toMatch(/unavailable/);
    expect(describeError(new Error('x')).message).toMatch(/unexpected/);
  });
});
