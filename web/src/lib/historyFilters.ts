import { useSearchParams } from 'react-router';
import type { Direction, TransferType } from '../api/types';
import { dateInputToRfc3339 } from './dates';

export const TYPES: TransferType[] = ['transfer', 'deposit', 'withdrawal'];
export const TYPE_LABEL: Record<TransferType, string> = { transfer: 'Transfer', deposit: 'Deposit', withdrawal: 'Withdrawal' };

export interface HistoryFilterValues {
  type?: TransferType;
  direction?: Direction;
  from?: string;
  to?: string;
  account_id?: string;
}

/** Reads the history filters from the URL (type, direction, from, to as YYYY-MM-DD, account_id). */
export function useHistoryFilters() {
  const [params, setParams] = useSearchParams();
  const raw = {
    type: params.get('type') ?? '',
    direction: params.get('direction') ?? '',
    from: params.get('from') ?? '',
    to: params.get('to') ?? '',
    account_id: params.get('account_id') ?? '',
  };
  const api: HistoryFilterValues = {
    type: (TYPES as string[]).includes(raw.type) ? (raw.type as TransferType) : undefined,
    direction: raw.direction === 'debit' || raw.direction === 'credit' ? raw.direction : undefined,
    from: dateInputToRfc3339(raw.from),
    to: dateInputToRfc3339(raw.to, true),
    account_id: raw.account_id || undefined,
  };
  const set = (key: keyof typeof raw, value: string) =>
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        if (value) next.set(key, value);
        else next.delete(key);
        return next;
      },
      { replace: true },
    );
  const clear = () =>
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        for (const k of Object.keys(raw)) next.delete(k);
        return next;
      },
      { replace: true },
    );
  const active = Object.values(raw).some(Boolean);
  return { raw, api, set, clear, active };
}
