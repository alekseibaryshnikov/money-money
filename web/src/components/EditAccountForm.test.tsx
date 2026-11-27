import { describe, expect, it } from 'vitest';
import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { AccountDetailPage } from '../pages/AccountDetailPage';
import { CURRENCIES, account, json, mockFetch, problem, renderWithProviders } from '../test/utils';

const ID = '0193a000-0000-7000-8000-000000000001';

describe('Account details: edit with If-Match', () => {
  it('sends If-Match and offers "Reload latest" on version_conflict', async () => {
    let version = 3;
    const { calls } = mockFetch({
      'GET /v1/currencies': () => json(CURRENCIES),
      [`GET /v1/accounts/${ID}`]: () => json(account({ version, label: version === 3 ? 'Main' : 'Renamed elsewhere' }), 200, { ETag: `"${version}"` }),
      [`GET /v1/accounts/${ID}/entries`]: () => json({ items: [], next_cursor: null }),
      [`PATCH /v1/accounts/${ID}`]: () => {
        version = 4; // somebody else changed it first
        return problem(409, 'version_conflict', 'version is 4');
      },
    });
    renderWithProviders(<AccountDetailPage />, { route: `/accounts/${ID}`, path: '/accounts/:id' });
    const user = userEvent.setup();

    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    const labelInput = await screen.findByRole('textbox', { name: 'Label' });
    await user.clear(labelInput);
    await user.type(labelInput, 'Savings');
    await user.click(screen.getByRole('button', { name: 'Save' }));

    expect(await screen.findByText('The account was changed by someone else since you loaded it.')).toBeInTheDocument();
    const patch = calls.find((c) => c.method === 'PATCH');
    expect(patch?.headers.get('If-Match')).toBe('"3"');
    expect(patch?.body).toEqual({ label: 'Savings' });

    await user.click(screen.getByRole('button', { name: 'Reload latest' }));
    await waitFor(() => expect(screen.getAllByText('Renamed elsewhere').length).toBeGreaterThan(0));
    expect(screen.queryByRole('button', { name: 'Reload latest' })).not.toBeInTheDocument();
  });

  it('disables Close with an explanation when the balance is not zero', async () => {
    mockFetch({
      'GET /v1/currencies': () => json(CURRENCIES),
      [`GET /v1/accounts/${ID}`]: () => json(account({ balance: '0.01' })),
      [`GET /v1/accounts/${ID}/entries`]: () => json({ items: [], next_cursor: null }),
    });
    renderWithProviders(<AccountDetailPage />, { route: `/accounts/${ID}`, path: '/accounts/:id' });
    const close = await screen.findByRole('button', { name: 'Close account' });
    expect(close).toBeDisabled();
    expect(screen.getByText(/balance must be zero/)).toBeInTheDocument();
  });

  it('renders history entries with direction icon+label and FX details', async () => {
    mockFetch({
      'GET /v1/currencies': () => json(CURRENCIES),
      [`GET /v1/accounts/${ID}`]: () => json(account()),
      [`GET /v1/accounts/${ID}/entries`]: () =>
        json({
          items: [
            {
              entry_id: '2',
              transfer_id: '0194b000-0000-7000-8000-000000000002',
              type: 'transfer',
              direction: 'debit',
              amount: '100.00',
              currency: 'USD',
              balance_after: '0.00',
              counterparty_account_id: '0193a000-0000-7000-8000-000000000002',
              fx: { rate: '0.920000000000', converted_amount: '92.00', converted_currency: 'EUR' },
              description: 'Dinner',
              created_at: '2026-11-27T10:01:12Z',
            },
            {
              entry_id: '1',
              transfer_id: '0194b000-0000-7000-8000-000000000001',
              type: 'deposit',
              direction: 'credit',
              amount: '100.00',
              currency: 'USD',
              balance_after: '100.00',
              counterparty_account_id: null,
              fx: null,
              description: null,
              created_at: '2026-11-27T10:00:12Z',
            },
          ],
          next_cursor: null,
        }),
    });
    renderWithProviders(<AccountDetailPage />, { route: `/accounts/${ID}`, path: '/accounts/:id' });
    expect(await screen.findByText('Dinner')).toBeInTheDocument();
    expect(screen.getByText('Debit')).toBeInTheDocument();
    expect(screen.getByText('Credit')).toBeInTheDocument();
    expect(screen.getByText('−$100.00')).toBeInTheDocument();
    expect(screen.getByText('+$100.00')).toBeInTheDocument();
    expect(screen.getByText('€92.00')).toBeInTheDocument();
    expect(screen.getByText('rate 0.9200')).toBeInTheDocument();
    expect(screen.getByText('External (deposit)')).toBeInTheDocument();
  });
});
