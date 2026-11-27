import { expect, type Page } from '@playwright/test';

export function uniqueLabel(prefix: string): string {
  return `${prefix} ${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`;
}

/** Creates an account through the UI and returns its id (the page ends on the account details). */
export async function createAccount(page: Page, currency: string, label: string): Promise<string> {
  await page.goto('/accounts/new');
  const currencySelect = page.getByLabel('Currency');
  await expect(currencySelect.locator(`option[value="${currency}"]`)).toHaveCount(1);
  await currencySelect.selectOption(currency);
  await page.getByLabel('Label', { exact: true }).fill(label);
  await page.getByRole('button', { name: 'Create account' }).click();
  await expect(page).toHaveURL(/\/accounts\/[0-9a-f-]{36}$/);
  await expect(page.getByRole('heading', { level: 1, name: label })).toBeVisible();
  const id = (await page.getByTestId('account-id').textContent())?.trim() ?? '';
  expect(id).toMatch(/^[0-9a-f-]{36}$/);
  return id;
}

/** Deposits from the account details page currently shown. */
export async function deposit(page: Page, amount: string, description = 'E2E top-up') {
  await page.getByRole('toolbar', { name: 'Account actions' }).getByRole('button', { name: 'Deposit' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel(/^Amount/).fill(amount);
  await dialog.getByLabel('Description').fill(description);
  await dialog.getByRole('button', { name: 'Deposit' }).click();
  await expect(dialog).toBeHidden();
}

/** Fills and submits the Send money form; returns the text of the success alert. */
export async function fillTransfer(page: Page, sourceId: string, destId: string, amount: string, description: string) {
  await page.goto(`/transfers/new?source=${sourceId}`);
  await expect(page.getByLabel('From account ID', { exact: true })).toHaveValue(sourceId);
  await page.getByLabel('To account ID', { exact: true }).fill(destId);
  await page.getByLabel(/^Amount/).fill(amount);
  await page.getByLabel('Description').fill(description);
}

export async function submitTransfer(page: Page): Promise<string> {
  await page.getByRole('button', { name: 'Send money' }).click();
  const result = page.getByRole('status').filter({ hasText: 'Transfer completed' });
  await expect(result).toBeVisible();
  return (await result.textContent()) ?? '';
}

export function historyRow(page: Page, description: string) {
  return page.getByRole('table', { name: 'Transaction history' }).getByRole('row').filter({ hasText: description });
}
