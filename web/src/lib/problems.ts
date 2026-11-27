import { ApiError } from '../api/client';
import type { ProblemCode } from '../api/types';

const MESSAGES: Record<ProblemCode, string> = {
  validation_failed: 'Some of the details are not valid. Check the form and try again.',
  invalid_amount: 'The amount is not valid for this currency.',
  unsupported_currency: 'This currency is not supported.',
  account_not_found: 'Account not found.',
  transfer_not_found: 'Transfer not found.',
  idempotency_key_reused:
    'This form was already submitted with different details. Check the transaction history before trying again.',
  version_conflict: 'The account was changed by someone else since you loaded it.',
  account_not_empty: 'The account still holds money. Its balance must be zero before it can be closed.',
  insufficient_funds: 'There is not enough money on the account.',
  account_not_active: 'The account is not active (frozen or closed), so money cannot be moved.',
  amount_too_small:
    'The amount is too small: it converts to less than the smallest unit of the destination currency.',
  same_account: 'The source and destination accounts must be different.',
  invalid_status_transition: 'That status change is not allowed for this account.',
  currency_mismatch: 'The currency does not match the account currency.',
  fx_rate_unavailable: 'Currency conversion is unavailable right now. Try again in a moment.',
  not_implemented: 'This feature is not available on the server yet.',
  internal_error: 'Something went wrong on the server. Try again later.',
};

export function messageForCode(code: string | undefined): string | undefined {
  if (!code) return undefined;
  return Object.prototype.hasOwnProperty.call(MESSAGES, code) ? MESSAGES[code as ProblemCode] : undefined;
}

export interface FriendlyError {
  message: string;
  detail?: string;
  code?: string;
  status?: number;
}

/** Maps any thrown error to a message for the user, with the server's detail as secondary text. */
export function describeError(error: unknown): FriendlyError {
  if (error instanceof ApiError) {
    const p = error.problem;
    const mapped = messageForCode(p?.code);
    if (mapped) return { message: mapped, detail: p?.detail, code: p?.code, status: error.status };
    if (error.status === 0) {
      return { message: 'Could not reach the server. Check your connection and try again.', detail: error.message, status: 0 };
    }
    if (p?.title) return { message: p.title, detail: p.detail, code: p.code, status: error.status };
    if (error.status >= 500) {
      return { message: 'The service is unavailable right now. Try again later.', status: error.status };
    }
    return { message: `Request failed (HTTP ${error.status}).`, status: error.status };
  }
  return { message: 'Something unexpected went wrong.', detail: error instanceof Error ? error.message : undefined };
}

export function problemCode(error: unknown): string | undefined {
  return error instanceof ApiError ? error.problem?.code : undefined;
}
