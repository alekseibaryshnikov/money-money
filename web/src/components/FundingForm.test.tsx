import { describe, expect, it, vi } from 'vitest';
import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { FundingForm } from './FundingForm';
import type { Account } from '../api/types';
import { CURRENCIES, account, json, mockFetch, problem, renderWithProviders, transfer } from '../test/utils';

const acc = account() as Account;

describe('FundingForm (deposit)', () => {
  it('validates the amount against the currency minor units before submitting', async () => {
    const { calls } = mockFetch({ 'GET /v1/currencies': () => json(CURRENCIES) });
    renderWithProviders(<FundingForm account={acc} kind="deposit" onDone={() => {}} />);
    const user = userEvent.setup();
    await user.type(screen.getByLabelText(/Amount \(USD\)/), '10.555');
    await user.click(screen.getByRole('button', { name: 'Deposit' }));
    expect(await screen.findByText(/At most 2 decimal places/)).toBeInTheDocument();
    expect(calls.some((c) => c.path === '/v1/deposits')).toBe(false);
  });

  it('sends an Idempotency-Key, reuses it on retry after a network error, and finishes on success', async () => {
    let attempt = 0;
    const { calls } = mockFetch({
      'GET /v1/currencies': () => json(CURRENCIES),
      'POST /v1/deposits': () => {
        attempt += 1;
        if (attempt === 1) throw new TypeError('Failed to fetch');
        return json(transfer(), 201);
      },
    });
    const onDone = vi.fn();
    renderWithProviders(<FundingForm account={acc} kind="deposit" onDone={onDone} />);
    const user = userEvent.setup();

    await user.type(screen.getByLabelText(/Amount \(USD\)/), '25.50');
    await user.type(screen.getByLabelText('Description'), 'Top-up');
    await user.click(screen.getByRole('button', { name: 'Deposit' }));

    expect(await screen.findByText(/Could not reach the server/)).toBeInTheDocument();
    expect(onDone).not.toHaveBeenCalled();

    await user.click(screen.getByRole('button', { name: 'Deposit' }));
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1));

    const posts = calls.filter((c) => c.method === 'POST' && c.path === '/v1/deposits');
    expect(posts).toHaveLength(2);
    const k1 = posts[0].headers.get('Idempotency-Key');
    const k2 = posts[1].headers.get('Idempotency-Key');
    expect(k1).toMatch(/^[0-9a-f-]{36}$/);
    expect(k2).toBe(k1);
    expect(posts[0].body).toEqual({ account_id: acc.id, amount: '25.50', currency: 'USD', description: 'Top-up' });
  });

  it('shows the mapped problem message with detail, then uses a fresh key after a 4xx', async () => {
    let attempt = 0;
    const { calls } = mockFetch({
      'GET /v1/currencies': () => json(CURRENCIES),
      'POST /v1/withdrawals': () => {
        attempt += 1;
        return attempt === 1 ? problem(422, 'insufficient_funds', 'balance is 100.00') : json(transfer({ type: 'withdrawal' }), 201);
      },
    });
    const onDone = vi.fn();
    renderWithProviders(<FundingForm account={acc} kind="withdrawal" onDone={onDone} />);
    const user = userEvent.setup();

    await user.type(screen.getByLabelText(/Amount \(USD\)/), '500');
    await user.click(screen.getByRole('button', { name: 'Withdraw' }));
    expect(await screen.findByText('There is not enough money on the account.')).toBeInTheDocument();
    expect(screen.getByText('balance is 100.00')).toBeInTheDocument();

    await user.clear(screen.getByLabelText(/Amount \(USD\)/));
    await user.type(screen.getByLabelText(/Amount \(USD\)/), '50');
    await user.click(screen.getByRole('button', { name: 'Withdraw' }));
    await waitFor(() => expect(onDone).toHaveBeenCalled());

    const posts = calls.filter((c) => c.path === '/v1/withdrawals');
    expect(posts[1].headers.get('Idempotency-Key')).not.toBe(posts[0].headers.get('Idempotency-Key'));
  });

  it('treats a 200 Idempotent-Replay as success', async () => {
    mockFetch({
      'GET /v1/currencies': () => json(CURRENCIES),
      'POST /v1/deposits': () => json(transfer(), 200, { 'Idempotent-Replay': 'true' }),
    });
    const onDone = vi.fn();
    renderWithProviders(<FundingForm account={acc} kind="deposit" onDone={onDone} />);
    const user = userEvent.setup();
    await user.type(screen.getByLabelText(/Amount \(USD\)/), '25.50');
    await user.click(screen.getByRole('button', { name: 'Deposit' }));
    await waitFor(() => expect(onDone).toHaveBeenCalled());
    expect(await screen.findByText('Deposit already processed')).toBeInTheDocument();
  });

  it('disables the submit button while the request is in flight (no double submit)', async () => {
    let release: (r: Response) => void = () => {};
    const { calls } = mockFetch({
      'GET /v1/currencies': () => json(CURRENCIES),
      'POST /v1/deposits': () => new Promise<Response>((resolve) => (release = resolve)),
    });
    renderWithProviders(<FundingForm account={acc} kind="deposit" onDone={() => {}} />);
    const user = userEvent.setup();
    await user.type(screen.getByLabelText(/Amount \(USD\)/), '1');
    const button = screen.getByRole('button', { name: 'Deposit' });
    await user.click(button);
    await waitFor(() => expect(button).toBeDisabled());
    await user.click(button);
    expect(calls.filter((c) => c.path === '/v1/deposits')).toHaveLength(1);
    release(json(transfer(), 201));
    await waitFor(() => expect(button).not.toBeDisabled());
  });
});
