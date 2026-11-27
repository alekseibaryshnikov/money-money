import { expect, test } from '@playwright/test';
import { createAccount, deposit, historyRow, fillTransfer, submitTransfer, uniqueLabel } from './helpers';

test('create two USD accounts, deposit, transfer, and see it in both histories', async ({ page }) => {
  const labelA = uniqueLabel('E2E Alice');
  const labelB = uniqueLabel('E2E Bob');
  const a = await createAccount(page, 'USD', labelA);
  const b = await createAccount(page, 'USD', labelB);

  await page.goto(`/accounts/${a}`);
  await deposit(page, '100.00');
  await expect(page.getByTestId('account-balance')).toHaveText('$100.00');
  await expect(historyRow(page, 'E2E top-up')).toContainText('Credit');

  const description = uniqueLabel('Dinner');
  await fillTransfer(page, a, b, '40.00', description);
  await expect(page.getByLabel('Conversion preview')).toHaveCount(0); // same currency: no preview
  const result = await submitTransfer(page);
  expect(result).toContain('$40.00');

  await page.goto(`/accounts/${a}`);
  await expect(page.getByTestId('account-balance')).toHaveText('$60.00');
  const debit = historyRow(page, description);
  await expect(debit).toContainText('Debit');
  await expect(debit).toContainText('−$40.00');
  await expect(debit).toContainText(b.slice(-8));
  await expect(debit).toContainText('$60.00');

  await page.goto(`/accounts/${b}`);
  await expect(page.getByTestId('account-balance')).toHaveText('$40.00');
  const credit = historyRow(page, description);
  await expect(credit).toContainText('Credit');
  await expect(credit).toContainText('+$40.00');
  await expect(credit).toContainText(a.slice(-8));

  await page.goto(`/transactions?account_id=${a}`);
  await expect(page.getByRole('table', { name: 'Transactions' }).getByRole('row').filter({ hasText: description })).toBeVisible();
});

test('cross-currency transfer USD to EUR shows the preview and the converted amount in the recipient history', async ({ page }) => {
  const usd = await createAccount(page, 'USD', uniqueLabel('E2E USD'));
  const eur = await createAccount(page, 'EUR', uniqueLabel('E2E EUR'));

  await page.goto(`/accounts/${usd}`);
  await deposit(page, '200.00');
  await expect(page.getByTestId('account-balance')).toHaveText('$200.00');

  const description = uniqueLabel('FX');
  await fillTransfer(page, usd, eur, '100.00', description);
  const preview = page.getByTestId('fx-preview');
  await expect(preview).toBeVisible();
  await expect(preview).toContainText('$100.00 ≈ €');
  await expect(preview).toContainText('rate as of');

  const result = await submitTransfer(page);
  const match = result.match(/recipient got (€[0-9,]+\.[0-9]{2})/);
  expect(match, `converted amount in: ${result}`).not.toBeNull();
  const converted = match![1];

  await page.goto(`/accounts/${eur}`);
  await expect(page.getByTestId('account-balance')).toHaveText(converted);
  const credit = historyRow(page, description);
  await expect(credit).toContainText('Credit');
  await expect(credit).toContainText(`+${converted}`);
  await expect(credit).toContainText('Sender sent $100.00');
  await expect(credit).toContainText(/rate \d+\.\d{4}/);

  await page.goto(`/accounts/${usd}`);
  const debit = historyRow(page, description);
  await expect(debit).toContainText('−$100.00');
  await expect(debit).toContainText(`Recipient got ${converted}`);
});

test('close an account with a zero balance', async ({ page }) => {
  const label = uniqueLabel('E2E Close');
  await createAccount(page, 'USD', label);
  await expect(page.getByTestId('account-balance')).toHaveText('$0.00');

  await page.getByRole('toolbar', { name: 'Account actions' }).getByRole('button', { name: 'Close account' }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toContainText('cannot be undone');
  await dialog.getByRole('button', { name: 'Close account' }).click();
  await expect(dialog).toBeHidden();

  await expect(page.getByText('Closed', { exact: true }).first()).toBeVisible();
  const actions = page.getByRole('toolbar', { name: 'Account actions' });
  await expect(actions.getByRole('button', { name: 'Close account' })).toHaveCount(0);
  await expect(actions.getByRole('button', { name: 'Deposit' })).toBeDisabled();
  await expect(page.getByText('Money cannot be moved: the account is closed.')).toBeVisible();
});
