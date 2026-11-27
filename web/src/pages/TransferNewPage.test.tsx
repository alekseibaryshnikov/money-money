import { describe, expect, it } from 'vitest';
import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { TransferNewPage } from './TransferNewPage';
import { CURRENCIES, account, json, mockFetch, problem, renderWithProviders, transfer } from '../test/utils';

const USD_ID = '0193a000-0000-7000-8000-000000000001';
const EUR_ID = '0193a000-0000-7000-8000-000000000002';

function routes(extra: Record<string, () => Response | Promise<Response>> = {}) {
  return {
    'GET /v1/currencies': () => json(CURRENCIES),
    'GET /v1/accounts': () => json({ items: [], next_cursor: null }),
    [`GET /v1/accounts/${USD_ID}`]: () => json(account({ id: USD_ID, label: 'Dollars', balance: '500.00' })),
    [`GET /v1/accounts/${EUR_ID}`]: () => json(account({ id: EUR_ID, currency: 'EUR', label: 'Euros', balance: '0.00' })),
    ...extra,
  };
}

async function fillForm(amount: string) {
  const user = userEvent.setup();
  await user.type(screen.getByLabelText('From account ID', { exact: false }), USD_ID);
  await user.type(screen.getByLabelText('To account ID', { exact: false }), EUR_ID);
  await screen.findByText('Euros');
  await user.type(screen.getByLabelText(/^Amount/), amount);
  return user;
}

describe('TransferNewPage', () => {
  it('shows a debounced conversion preview for cross-currency transfers and submits with an Idempotency-Key', async () => {
    const { calls } = mockFetch(
      routes({
        'GET /v1/fx/quote': () =>
          json({ source_amount: '100.00', source_currency: 'USD', dest_amount: '92.00', dest_currency: 'EUR', rate: '0.920000000000', source: 'nbank-mock', as_of: '2026-11-27T09:00:00Z' }),
        'POST /v1/transfers': () =>
          json(
            transfer({
              type: 'transfer',
              source: { account_id: USD_ID, amount: '100.00', currency: 'USD' },
              destination: { account_id: EUR_ID, amount: '92.00', currency: 'EUR' },
              fx: { rate: '0.920000000000', base: 'USD', quote: 'EUR', source: 'nbank-mock', as_of: '2026-11-27T09:00:00Z' },
            }),
            201,
          ),
      }),
    );
    renderWithProviders(<TransferNewPage />);
    const user = await fillForm('100.00');

    const preview = await screen.findByTestId('fx-preview', {}, { timeout: 3000 });
    await waitFor(() => expect(preview).toHaveTextContent('$100.00 ≈ €92.00 at 0.9200, rate as of'));
    await waitFor(() => expect(preview).toHaveTextContent('source nbank-mock'));
    const quoteCalls = calls.filter((c) => c.path === '/v1/fx/quote');
    expect(quoteCalls).toHaveLength(1); // debounced: one request for the final amount
    expect(quoteCalls[0].search.get('amount')).toBe('100.00');

    await user.click(screen.getByRole('button', { name: 'Send money' }));
    expect(await screen.findByText('Transfer completed', { selector: '.mantine-Alert-title, .mantine-Alert-title *' })).toBeInTheDocument();
    const post = calls.find((c) => c.method === 'POST');
    expect(post?.headers.get('Idempotency-Key')).toMatch(/^[0-9a-f-]{36}$/);
    expect(post?.body).toEqual({ source_account_id: USD_ID, dest_account_id: EUR_ID, amount: '100.00', currency: 'USD' });
  });

  it('says conversion is unavailable when the quote returns 503', async () => {
    mockFetch(routes({ 'GET /v1/fx/quote': () => problem(503, 'fx_rate_unavailable', 'rates are stale') }));
    renderWithProviders(<TransferNewPage />);
    await fillForm('10');
    expect(await screen.findByText('Conversion is currently unavailable', {}, { timeout: 3000 })).toBeInTheDocument();
  });

  it('validates the amount with the source currency minor units', async () => {
    const { calls } = mockFetch(routes({ 'GET /v1/fx/quote': () => problem(500, 'internal_error') }));
    renderWithProviders(<TransferNewPage />);
    const user = await fillForm('1.234');
    await user.click(screen.getByRole('button', { name: 'Send money' }));
    expect(await screen.findByText(/At most 2 decimal places/)).toBeInTheDocument();
    expect(calls.some((c) => c.method === 'POST')).toBe(false);
  });
});
