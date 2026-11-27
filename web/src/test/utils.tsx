import type { ReactElement } from 'react';
import { render } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router';
import { vi } from 'vitest';
import { Providers } from '../providers';
import { createQueryClient } from '../queryClient';

export function renderWithProviders(ui: ReactElement, { route = '/', path }: { route?: string; path?: string } = {}) {
  const client = createQueryClient();
  client.setDefaultOptions({ queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } });
  const result = render(
    <Providers client={client}>
      <MemoryRouter initialEntries={[route]}>{path ? <Routes><Route path={path} element={ui} /></Routes> : ui}</MemoryRouter>
    </Providers>,
  );
  return { ...result, client };
}

export function json(body: unknown, status = 200, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json', ...headers } });
}

export function problem(status: number, code: string, detail?: string) {
  return new Response(JSON.stringify({ type: `https://money-money/errors/${code}`, title: code, status, code, detail }), {
    status,
    headers: { 'Content-Type': 'application/problem+json' },
  });
}

export interface Recorded {
  method: string;
  path: string;
  search: URLSearchParams;
  headers: Headers;
  body: unknown;
}

type Handler = (req: Recorded) => Response | Promise<Response>;

/**
 * Stubs global fetch with a small router: `routes` maps "METHOD /path" to a handler.
 * Every request is recorded. Unmatched requests return 404 problem JSON.
 */
export function mockFetch(routes: Record<string, Handler>) {
  const calls: Recorded[] = [];
  const fn = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : new Request(input, init);
    const url = new URL(req.url);
    const text = req.method === 'GET' || req.method === 'HEAD' ? '' : await req.text();
    const rec: Recorded = {
      method: req.method,
      path: url.pathname,
      search: url.searchParams,
      headers: req.headers,
      body: text ? JSON.parse(text) : undefined,
    };
    calls.push(rec);
    const handler = routes[`${req.method} ${url.pathname}`];
    if (!handler) return problem(404, 'account_not_found', `no mock for ${req.method} ${url.pathname}`);
    return handler(rec);
  });
  vi.stubGlobal('fetch', fn);
  return { fn, calls };
}

export const CURRENCIES = {
  items: [
    { code: 'USD', minor_units: 2 },
    { code: 'EUR', minor_units: 2 },
    { code: 'JPY', minor_units: 0 },
    { code: 'KWD', minor_units: 3 },
  ],
};

export function account(overrides: Record<string, unknown> = {}) {
  return {
    id: '0193a000-0000-7000-8000-000000000001',
    currency: 'USD',
    balance: '100.00',
    status: 'active',
    label: 'Main',
    owner_ref: 'usr_1',
    version: 3,
    created_at: '2026-11-27T10:00:00Z',
    updated_at: '2026-11-27T10:00:00Z',
    closed_at: null,
    ...overrides,
  };
}

export function transfer(overrides: Record<string, unknown> = {}) {
  return {
    id: '0194b000-0000-7000-8000-000000000009',
    type: 'deposit',
    status: 'completed',
    source: { account_id: '0193a000-0000-7000-8000-0000000000ee', amount: '25.50', currency: 'USD' },
    destination: { account_id: '0193a000-0000-7000-8000-000000000001', amount: '25.50', currency: 'USD' },
    fx: null,
    description: null,
    created_at: '2026-11-27T10:01:00Z',
    ...overrides,
  };
}
