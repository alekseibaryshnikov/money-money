import { useState, type FormEvent } from 'react';
import { Button, Group, Stack, TextInput, Text } from '@mantine/core';
import { notifications } from '@mantine/notifications';
import { useMutation } from '@tanstack/react-query';
import { api, call, isReplay } from '../api/client';
import { useInvalidateAfterMutation, useMinorUnits } from '../api/queries';
import type { Account, FundingRequest } from '../api/types';
import { useIdempotencyKeeper } from '../lib/idempotency';
import { formatAmount, validateAmount } from '../lib/money';
import { ErrorAlert } from './common';

export type FundingKind = 'deposit' | 'withdrawal';

/** Deposit or withdrawal form. One Idempotency-Key per mounted form, reused across retries. */
export function FundingForm({ account, kind, onDone }: { account: Account; kind: FundingKind; onDone: () => void }) {
  const keeper = useIdempotencyKeeper();
  const invalidate = useInvalidateAfterMutation();
  const minorUnits = useMinorUnits()(account.currency);
  const [amount, setAmount] = useState('');
  const [description, setDescription] = useState('');
  const [amountError, setAmountError] = useState<string | null>(null);

  const mutation = useMutation({
    mutationFn: async (body: FundingRequest) => {
      const params = { header: { 'Idempotency-Key': keeper.current() } };
      try {
        const res =
          kind === 'deposit'
            ? await call(api.POST('/v1/deposits', { body, params }))
            : await call(api.POST('/v1/withdrawals', { body, params }));
        keeper.settle();
        return { transfer: res.data, replay: isReplay(res.response) };
      } catch (err) {
        keeper.settle(err);
        throw err;
      }
    },
    onSuccess: async ({ transfer, replay }) => {
      await invalidate();
      const what = kind === 'deposit' ? 'Deposit' : 'Withdrawal';
      notifications.show({
        color: 'teal',
        title: replay ? `${what} already processed` : `${what} completed`,
        message: `${formatAmount(transfer.source.amount, transfer.source.currency, minorUnits)}${replay ? ' (nothing was moved again)' : ''}`,
      });
      onDone();
    },
  });

  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (mutation.isPending) return;
    if (minorUnits === undefined) {
      setAmountError('Currency details are still loading');
      return;
    }
    const err = validateAmount(amount, minorUnits);
    setAmountError(err);
    if (err) return;
    const body: FundingRequest = { account_id: account.id, amount: amount.trim(), currency: account.currency };
    if (description.trim()) body.description = description.trim();
    mutation.mutate(body);
  };

  return (
    <form onSubmit={onSubmit} noValidate aria-label={kind === 'deposit' ? 'Deposit' : 'Withdraw'}>
      <Stack gap="md">
        <TextInput
          label={`Amount (${account.currency})`}
          required
          inputMode="decimal"
          autoComplete="off"
          placeholder={minorUnits ? `0.${'0'.repeat(minorUnits)}` : '0'}
          value={amount}
          onChange={(e) => setAmount(e.currentTarget.value)}
          error={amountError}
          data-autofocus
        />
        <TextInput label="Description" maxLength={255} value={description} onChange={(e) => setDescription(e.currentTarget.value)} />
        {kind === 'withdrawal' && (
          <Text size="xs" c="dimmed">
            Available: {formatAmount(account.balance, account.currency, minorUnits)}
          </Text>
        )}
        <ErrorAlert error={mutation.error} title={kind === 'deposit' ? 'Deposit failed' : 'Withdrawal failed'} />
        <Group justify="flex-end">
          <Button variant="default" onClick={onDone} disabled={mutation.isPending}>
            Cancel
          </Button>
          <Button type="submit" loading={mutation.isPending} disabled={mutation.isPending}>
            {kind === 'deposit' ? 'Deposit' : 'Withdraw'}
          </Button>
        </Group>
      </Stack>
    </form>
  );
}
