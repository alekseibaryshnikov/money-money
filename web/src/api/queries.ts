import { keepPreviousData, useInfiniteQuery, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { useMemo } from 'react';
import { ApiError, api, call } from './client';
import type { AccountListQuery, Currency, EntryListQuery, TransferListQuery } from './types';
import { isUuid } from '../lib/money';

const PAGE_SIZE = 50;

/** Query keys. Everything account-related lives under ['accounts'] so one invalidation covers it. */
export const keys = {
  currencies: ['currencies'] as const,
  accounts: ['accounts'] as const,
  accountList: (q: AccountListQuery) => ['accounts', 'list', q] as const,
  account: (id: string) => ['accounts', 'detail', id] as const,
  entries: (id: string, q: EntryListQuery) => ['accounts', 'entries', id, q] as const,
  transfers: ['transfers'] as const,
  transferList: (q: TransferListQuery) => ['transfers', 'list', q] as const,
  fxQuote: (src: string, dst: string, amount: string) => ['fx', 'quote', src, dst, amount] as const,
};

/** Drop undefined/empty values so the query key and the URL stay clean. */
function clean<T extends object>(q: T): T {
  return Object.fromEntries(Object.entries(q).filter(([, v]) => v !== undefined && v !== '' && v !== null)) as T;
}

export function useCurrencies() {
  return useQuery({
    queryKey: keys.currencies,
    queryFn: async () => (await call(api.GET('/v1/currencies'))).data.items,
    staleTime: 60 * 60 * 1000,
  });
}

/** code -> minor units, plus a lookup helper that returns undefined while loading. */
export function useMinorUnits() {
  const { data } = useCurrencies();
  return useMemo(() => {
    const map = new Map<string, number>((data ?? []).map((c: Currency) => [c.code, c.minor_units]));
    return (code: string | undefined) => (code ? map.get(code) : undefined);
  }, [data]);
}

export function useAccountList(filters: AccountListQuery) {
  const q = clean(filters);
  return useInfiniteQuery({
    queryKey: keys.accountList(q),
    initialPageParam: undefined as string | undefined,
    queryFn: async ({ pageParam }) =>
      (await call(api.GET('/v1/accounts', { params: { query: { ...q, limit: PAGE_SIZE, cursor: pageParam } } }))).data,
    getNextPageParam: (last) => last.next_cursor ?? undefined,
    placeholderData: keepPreviousData,
  });
}

export function useAccount(id: string | undefined) {
  const valid = !!id && isUuid(id);
  return useQuery({
    queryKey: keys.account(id ?? ''),
    enabled: valid,
    queryFn: async () => (await call(api.GET('/v1/accounts/{id}', { params: { path: { id: id! } } }))).data,
    retry: (count, err) => count < 2 && !(err instanceof ApiError && err.status >= 400 && err.status < 500),
  });
}

export function useEntries(id: string, filters: EntryListQuery) {
  const q = clean(filters);
  return useInfiniteQuery({
    queryKey: keys.entries(id, q),
    initialPageParam: undefined as string | undefined,
    queryFn: async ({ pageParam }) =>
      (
        await call(
          api.GET('/v1/accounts/{id}/entries', {
            params: { path: { id }, query: { ...q, limit: PAGE_SIZE, cursor: pageParam } },
          }),
        )
      ).data,
    getNextPageParam: (last) => last.next_cursor ?? undefined,
    placeholderData: keepPreviousData,
  });
}

export function useTransfers(filters: TransferListQuery) {
  const q = clean(filters);
  return useInfiniteQuery({
    queryKey: keys.transferList(q),
    initialPageParam: undefined as string | undefined,
    queryFn: async ({ pageParam }) =>
      (await call(api.GET('/v1/transfers', { params: { query: { ...q, limit: PAGE_SIZE, cursor: pageParam } } }))).data,
    getNextPageParam: (last) => last.next_cursor ?? undefined,
    placeholderData: keepPreviousData,
  });
}

/** Non-binding conversion preview. Pass `enabled: false` until the inputs are valid. */
export function useFxQuote(src: string | undefined, dst: string | undefined, amount: string, enabled: boolean) {
  return useQuery({
    queryKey: keys.fxQuote(src ?? '', dst ?? '', amount),
    enabled: enabled && !!src && !!dst && src !== dst,
    queryFn: async () =>
      (
        await call(
          api.GET('/v1/fx/quote', { params: { query: { source_currency: src!, dest_currency: dst!, amount } } }),
        )
      ).data,
    retry: false,
    staleTime: 15_000,
  });
}


/** After any money movement or account change: refresh accounts, their entries and the feed. */
export function invalidateAfterMutation(client: QueryClient) {
  return Promise.all([
    client.invalidateQueries({ queryKey: keys.accounts }),
    client.invalidateQueries({ queryKey: keys.transfers }),
  ]);
}

export function useInvalidateAfterMutation() {
  const client = useQueryClient();
  return () => invalidateAfterMutation(client);
}
