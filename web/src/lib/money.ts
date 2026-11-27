/**
 * Money helpers. Amounts are decimal strings in major units and are never turned into JS numbers
 * for arithmetic. Formatting hands the string straight to Intl.NumberFormat, which keeps the
 * exact decimal value (Intl.NumberFormat v3 string numeric literals).
 */

/** Fixed display locale: a back office reads better when every operator sees the same format. */
export const LOCALE = 'en-US';

/** The Money pattern from the OpenAPI spec. */
export const MONEY_PATTERN = /^-?(0|[1-9][0-9]*)(\.[0-9]+)?$/;

type SignDisplay = Intl.NumberFormatOptions['signDisplay'];

const formatters = new Map<string, Intl.NumberFormat>();

function formatter(currency: string, minorUnits: number | undefined, locale: string, signDisplay: SignDisplay) {
  const key = `${locale}|${currency}|${minorUnits ?? ''}|${signDisplay ?? ''}`;
  let f = formatters.get(key);
  if (!f) {
    const opts: Intl.NumberFormatOptions = { style: 'currency', currency, signDisplay };
    if (minorUnits !== undefined) {
      opts.minimumFractionDigits = minorUnits;
      opts.maximumFractionDigits = minorUnits;
    }
    f = new Intl.NumberFormat(locale, opts);
    formatters.set(key, f);
  }
  return f;
}

/**
 * Formats a decimal amount string as currency, e.g. ("1234.5", "USD", 2) -> "$1,234.50".
 * When minorUnits is unknown (currencies not loaded yet) Intl's ISO default for the code is used.
 */
export function formatAmount(
  amount: string,
  currency: string,
  minorUnits?: number,
  options: { locale?: string; signDisplay?: SignDisplay } = {},
): string {
  const locale = options.locale ?? LOCALE;
  const signDisplay = options.signDisplay ?? 'auto';
  if (!MONEY_PATTERN.test(amount)) return `${amount} ${currency}`;
  try {
    return formatter(currency, minorUnits, locale, signDisplay).format(amount as Intl.StringNumericLiteral);
  } catch {
    // Unknown currency code for this runtime: still show something exact.
    return `${amount} ${currency}`;
  }
}

/** True when a decimal string is exactly zero ("0", "0.00", "-0.000"). */
export function isZeroAmount(amount: string): boolean {
  return /^-?0+(\.0+)?$/.test(amount.trim());
}

/** Regex for a non-negative amount typed by a user, with at most `minorUnits` decimals. */
export function amountRegex(minorUnits: number): RegExp {
  if (minorUnits <= 0) return /^(0|[1-9][0-9]*)$/;
  return new RegExp(`^(0|[1-9][0-9]*)(\\.[0-9]{1,${minorUnits}})?$`);
}

const MAX_INTEGER_DIGITS = 15;

/**
 * Validates a user-typed amount. Returns an error message, or null when it is valid.
 * Valid means: plain decimal (no sign, separators or exponent), greater than zero, and no more
 * decimals than the currency allows.
 */
export function validateAmount(input: string, minorUnits: number): string | null {
  const value = input.trim();
  if (value === '') return 'Enter an amount';
  if (!/^[0-9.]+$/.test(value)) return 'Use digits and a dot only, e.g. 100.50';
  if (!/^(0|[1-9][0-9]*)(\.[0-9]+)?$/.test(value)) return 'Enter a plain decimal number, e.g. 100.50';
  const [intPart, frac = ''] = value.split('.');
  if (!amountRegex(minorUnits).test(value) || frac.length > minorUnits) {
    return minorUnits === 0
      ? 'This currency has no decimal places'
      : `At most ${minorUnits} decimal place${minorUnits === 1 ? '' : 's'} for this currency`;
  }
  if (intPart.length > MAX_INTEGER_DIGITS) return 'Amount is too large';
  if (!/[1-9]/.test(value)) return 'Amount must be greater than zero';
  return null;
}

/**
 * Shortens a high-precision rate string for display without arithmetic:
 * "0.920000000000" -> "0.9200", "150.137994480221" stays as is.
 * Trailing zeros are trimmed down to at least `minDecimals` decimals.
 */
export function formatRate(rate: string, minDecimals = 4): string {
  if (!/^[0-9]+(\.[0-9]+)?$/.test(rate)) return rate;
  const [intPart, frac = ''] = rate.split('.');
  const trimmed = frac.replace(/0+$/, '').padEnd(minDecimals, '0');
  return `${intPart}.${trimmed}`;
}

/** First 8 characters of a UUID, for compact tables. */
// Ids are UUIDv7: the first characters encode the creation time, so accounts created together
// share a prefix. The tail is random, which is what tells them apart.
export function shortId(id: string): string {
  return '…⁠' + id.slice(-8); // word joiner: never wrap between the ellipsis and the id
}

const UUID_PATTERN = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export function isUuid(value: string): boolean {
  return UUID_PATTERN.test(value.trim());
}
