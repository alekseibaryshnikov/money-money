import { describe, expect, it } from 'vitest';
import { amountRegex, formatAmount, formatRate, isUuid, isZeroAmount, shortId, validateAmount } from './money';

describe('formatAmount', () => {
  it('formats 2-decimal currencies', () => {
    expect(formatAmount('1234.5', 'USD', 2)).toBe('$1,234.50');
    expect(formatAmount('0', 'EUR', 2)).toBe('€0.00');
    expect(formatAmount('-12.30', 'USD', 2)).toBe('-$12.30');
  });

  it('formats 0-decimal currencies', () => {
    expect(formatAmount('1500', 'JPY', 0)).toBe('¥1,500');
  });

  it('formats 3-decimal currencies', () => {
    expect(formatAmount('12.345', 'KWD', 3)).toMatch(/^KWD\s12\.345$/);
    expect(formatAmount('1', 'KWD', 3)).toMatch(/^KWD\s1\.000$/);
  });

  it('keeps exact precision beyond float range (string is not converted to a number)', () => {
    // 2^53 + 1 is not representable as a double; a Number() round trip would print ...992.
    expect(formatAmount('9007199254740993.01', 'USD', 2)).toBe('$9,007,199,254,740,993.01');
    expect(formatAmount('0.10', 'USD', 2)).toBe('$0.10');
  });

  it('uses the ISO default when minor units are not known yet', () => {
    expect(formatAmount('5', 'USD')).toBe('$5.00');
  });

  it('falls back to the raw string for malformed input', () => {
    expect(formatAmount('abc', 'USD', 2)).toBe('abc USD');
  });
});

describe('validateAmount', () => {
  it('accepts valid amounts within the minor units', () => {
    expect(validateAmount('100', 2)).toBeNull();
    expect(validateAmount('100.5', 2)).toBeNull();
    expect(validateAmount('100.55', 2)).toBeNull();
    expect(validateAmount(' 0.01 ', 2)).toBeNull();
    expect(validateAmount('1500', 0)).toBeNull();
    expect(validateAmount('1.234', 3)).toBeNull();
  });

  it('rejects too many decimals', () => {
    expect(validateAmount('1.001', 2)).toMatch(/2 decimal places/);
    expect(validateAmount('1.5', 0)).toMatch(/no decimal places/);
    expect(validateAmount('1.2345', 3)).toMatch(/3 decimal places/);
  });

  it('rejects zero, negatives, separators, exponents and junk', () => {
    expect(validateAmount('', 2)).toBe('Enter an amount');
    expect(validateAmount('0', 2)).toMatch(/greater than zero/);
    expect(validateAmount('0.00', 2)).toMatch(/greater than zero/);
    expect(validateAmount('-5', 2)).not.toBeNull();
    expect(validateAmount('1,000', 2)).not.toBeNull();
    expect(validateAmount('1e3', 2)).not.toBeNull();
    expect(validateAmount('01', 2)).not.toBeNull();
    expect(validateAmount('1.', 2)).not.toBeNull();
    expect(validateAmount('.5', 2)).not.toBeNull();
    expect(validateAmount('1.2.3', 2)).not.toBeNull();
  });

  it('rejects absurdly large values', () => {
    expect(validateAmount('1'.repeat(16), 2)).toMatch(/too large/);
  });
});

describe('amountRegex', () => {
  it('matches the currency minor units', () => {
    expect(amountRegex(0).test('10')).toBe(true);
    expect(amountRegex(0).test('10.0')).toBe(false);
    expect(amountRegex(2).test('10.25')).toBe(true);
    expect(amountRegex(2).test('10.255')).toBe(false);
    expect(amountRegex(3).test('10.255')).toBe(true);
  });
});

describe('small helpers', () => {
  it('isZeroAmount', () => {
    expect(isZeroAmount('0')).toBe(true);
    expect(isZeroAmount('0.00')).toBe(true);
    expect(isZeroAmount('-0.000')).toBe(true);
    expect(isZeroAmount('0.01')).toBe(false);
    expect(isZeroAmount('10')).toBe(false);
  });

  it('formatRate trims trailing zeros but keeps at least 4 decimals', () => {
    expect(formatRate('0.920000000000')).toBe('0.9200');
    expect(formatRate('150.137994480221')).toBe('150.137994480221');
    expect(formatRate('1.087000000000')).toBe('1.0870');
    expect(formatRate('2')).toBe('2.0000');
  });

  it('shortId and isUuid', () => {
    expect(shortId('0193a000-0000-7000-8000-00000000c0de')).toBe('…⁠0000c0de');
    // UUIDv7s created together share their time prefix; the short form must still differ
    expect(shortId('01a21d81-1111-7000-8000-0000000000aa')).not.toBe(shortId('01a21d81-2222-7000-8000-0000000000bb'));
    expect(isUuid('0193a000-0000-7000-8000-000000000001')).toBe(true);
    expect(isUuid('nope')).toBe(false);
  });
});
