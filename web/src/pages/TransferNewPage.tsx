import { useState, type FormEvent } from 'react';
import { Alert, Anchor, Button, SimpleGrid, Group, Loader, Paper, Stack, Text, TextInput, Title } from '@mantine/core';
import { useDebouncedValue } from '@mantine/hooks';
import { notifications } from '@mantine/notifications';
import { IconAlertTriangle, IconArrowsExchange, IconCircleCheck } from '@tabler/icons-react';
import { useMutation } from '@tanstack/react-query';
import { Link, useSearchParams } from 'react-router';
import { ApiError, api, call, isReplay } from '../api/client';
import { useAccount, useFxQuote, useInvalidateAfterMutation, useMinorUnits } from '../api/queries';
import type { CreateTransferRequest, Transfer } from '../api/types';
import { AccountPicker } from '../components/AccountPicker';
import { ErrorAlert, Money } from '../components/common';
import { formatTime } from '../lib/dates';
import { useIdempotencyKeeper } from '../lib/idempotency';
import { formatAmount, formatRate, isUuid, shortId, validateAmount } from '../lib/money';
import { describeError } from '../lib/problems';

function ConversionPreview({ source, dest, amount }: { source: string; dest: string; amount: string | null }) {
  const minorUnits = useMinorUnits();
  const enabled = amount !== null;
  const quote = useFxQuote(source, dest, amount ?? '', enabled);

  if (!enabled) {
    return (
      <Text size="sm" c="dimmed">
        Enter an amount to preview the conversion from {source} to {dest}.
      </Text>
    );
  }
  if (quote.isPending) {
    return (
      <Group gap="xs">
        <Loader size="xs" aria-hidden />
        <Text size="sm">Fetching conversion preview…</Text>
      </Group>
    );
  }
  if (quote.error) {
    const unavailable = quote.error instanceof ApiError && quote.error.status === 503;
    const e = describeError(quote.error);
    return (
      <Alert color="yellow" variant="light" icon={<IconAlertTriangle aria-hidden />} title={unavailable ? 'Conversion is currently unavailable' : 'No preview'}>
        <Text size="sm">{unavailable ? 'The exchange rate provider cannot be reached, so this transfer may be rejected. Try again in a moment.' : e.message}</Text>
        {e.detail && (
          <Text size="xs" c="dimmed">
            {e.detail}
          </Text>
        )}
      </Alert>
    );
  }
  const q = quote.data;
  const providerName = q.source;
  return (
    <Text size="sm" data-testid="fx-preview">
      <b>{formatAmount(q.source_amount, q.source_currency, minorUnits(q.source_currency))}</b> ≈{' '}
      <b>{formatAmount(q.dest_amount, q.dest_currency, minorUnits(q.dest_currency))}</b> at {formatRate(q.rate)}, rate as of{' '}
      {formatTime(q.as_of)}
      {providerName ? `, source ${providerName}` : ''}. The final rate is set when the transfer is made.
    </Text>
  );
}

function TransferResult({ transfer, replay, onNew }: { transfer: Transfer; replay: boolean; onNew: () => void }) {
  return (
    <Alert color="teal" variant="light" icon={<IconCircleCheck aria-hidden />} title={replay ? 'Transfer already processed' : 'Transfer completed'} role="status">
      <Stack gap={4}>
        <Text size="sm">
          Sent <Money amount={transfer.source.amount} currency={transfer.source.currency} /> from{' '}
          <Anchor component={Link} to={`/accounts/${transfer.source.account_id}`}>
            {shortId(transfer.source.account_id)}
          </Anchor>{' '}
          to{' '}
          <Anchor component={Link} to={`/accounts/${transfer.destination.account_id}`}>
            {shortId(transfer.destination.account_id)}
          </Anchor>
          ; the recipient got <Money amount={transfer.destination.amount} currency={transfer.destination.currency} />.
        </Text>
        {transfer.fx && (
          <Text size="xs" c="dimmed">
            Rate {formatRate(transfer.fx.rate)} {transfer.fx.base}/{transfer.fx.quote} from {transfer.fx.source}, as of {formatTime(transfer.fx.as_of)}.
          </Text>
        )}
        {replay && (
          <Text size="xs" c="dimmed">
            This request had already been processed; nothing was moved again.
          </Text>
        )}
        <Group mt="xs">
          <Button size="xs" variant="light" onClick={onNew}>
            New transfer
          </Button>
        </Group>
      </Stack>
    </Alert>
  );
}

export function TransferNewPage() {
  const [params] = useSearchParams();
  const keeper = useIdempotencyKeeper();
  const invalidate = useInvalidateAfterMutation();
  const minorUnitsOf = useMinorUnits();

  const [sourceId, setSourceId] = useState(params.get('source') ?? '');
  const [destId, setDestId] = useState(params.get('dest') ?? '');
  const [amount, setAmount] = useState('');
  const [description, setDescription] = useState('');
  const [errors, setErrors] = useState<{ source?: string; dest?: string; amount?: string }>({});

  const source = useAccount(isUuid(sourceId) ? sourceId.trim() : undefined).data;
  const dest = useAccount(isUuid(destId) ? destId.trim() : undefined).data;
  const sourceAccount = source && source.id === sourceId.trim() ? source : undefined;
  const destAccount = dest && dest.id === destId.trim() ? dest : undefined;
  const minorUnits = minorUnitsOf(sourceAccount?.currency);

  const amountValid = minorUnits !== undefined && validateAmount(amount, minorUnits) === null;
  const [debouncedAmount] = useDebouncedValue(amountValid ? amount.trim() : null, 400);
  const crossCurrency = !!sourceAccount && !!destAccount && sourceAccount.currency !== destAccount.currency;

  const transfer = useMutation({
    mutationFn: async (body: CreateTransferRequest) => {
      try {
        const res = await call(api.POST('/v1/transfers', { body, params: { header: { 'Idempotency-Key': keeper.current() } } }));
        keeper.settle();
        return { transfer: res.data, replay: isReplay(res.response) };
      } catch (err) {
        keeper.settle(err);
        throw err;
      }
    },
    onSuccess: async ({ replay }) => {
      await invalidate();
      notifications.show({ color: 'teal', title: replay ? 'Transfer already processed' : 'Transfer completed', message: 'The balances have been updated.' });
    },
  });

  const reset = () => {
    transfer.reset();
    keeper.reset();
    setAmount('');
    setDescription('');
    setErrors({});
  };

  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (transfer.isPending) return;
    const next: typeof errors = {};
    if (!sourceAccount) next.source = 'Choose the source account';
    if (!destAccount) next.dest = 'Choose the destination account';
    if (sourceAccount && destAccount && sourceAccount.id === destAccount.id) next.dest = 'Choose a different account than the source';
    if (sourceAccount && minorUnits === undefined) next.amount = 'Currency details are still loading';
    else if (sourceAccount && minorUnits !== undefined) {
      const err = validateAmount(amount, minorUnits);
      if (err) next.amount = err;
    } else if (!amount.trim()) next.amount = 'Enter an amount';
    setErrors(next);
    if (Object.keys(next).length > 0 || !sourceAccount || !destAccount) return;
    const body: CreateTransferRequest = {
      source_account_id: sourceAccount.id,
      dest_account_id: destAccount.id,
      amount: amount.trim(),
      currency: sourceAccount.currency,
    };
    if (description.trim()) body.description = description.trim();
    transfer.mutate(body);
  };

  const done = transfer.isSuccess ? transfer.data : null;

  return (
    <Stack gap="md" maw={880}>
      <Title order={1} size="h2">
        Send money
      </Title>
      <Paper withBorder p="lg" component="form" onSubmit={onSubmit} noValidate aria-label="Send money">
        <Stack gap="lg">
          <SimpleGrid cols={{ base: 1, md: 2 }} spacing="lg">
            <div>
              <AccountPicker label="From account" value={sourceId} onChange={setSourceId} excludeId={destAccount?.id} error={errors.source} />
            </div>
            <div>
              <AccountPicker label="To account" value={destId} onChange={setDestId} excludeId={sourceAccount?.id} error={errors.dest} />
            </div>
          </SimpleGrid>
          <SimpleGrid cols={{ base: 1, md: 2 }} spacing="lg">
            <div>
              <TextInput
                label={`Amount${sourceAccount ? ` (${sourceAccount.currency})` : ''}`}
                description="In the source account's currency"
                required
                inputMode="decimal"
                autoComplete="off"
                value={amount}
                onChange={(e) => setAmount(e.currentTarget.value)}
                error={errors.amount}
                disabled={!!done}
              />
            </div>
            <div>
              <TextInput label="Description" maxLength={255} value={description} onChange={(e) => setDescription(e.currentTarget.value)} disabled={!!done} />
            </div>
          </SimpleGrid>

          {crossCurrency && (
            <Paper bg="gray.0" p="sm" aria-live="polite" aria-label="Conversion preview">
              <Group gap="xs" mb={4}>
                <IconArrowsExchange size={16} aria-hidden />
                <Text size="sm" fw={600}>
                  Conversion {sourceAccount.currency} → {destAccount.currency}
                </Text>
              </Group>
              <ConversionPreview source={sourceAccount.currency} dest={destAccount.currency} amount={debouncedAmount} />
            </Paper>
          )}

          <ErrorAlert error={transfer.error} title="Transfer failed" />
          {done && <TransferResult transfer={done.transfer} replay={done.replay} onNew={reset} />}

          {!done && (
            <Group justify="flex-end">
              <Button type="submit" loading={transfer.isPending} disabled={transfer.isPending} leftSection={<IconArrowsExchange size={16} aria-hidden />}>
                Send money
              </Button>
            </Group>
          )}
        </Stack>
      </Paper>
    </Stack>
  );
}
