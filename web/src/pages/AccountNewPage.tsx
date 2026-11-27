import { useState, type FormEvent } from 'react';
import { Button, Group, NativeSelect, Paper, Stack, TextInput, Title, Text } from '@mantine/core';
import { notifications } from '@mantine/notifications';
import { useMutation } from '@tanstack/react-query';
import { Link, useNavigate } from 'react-router';
import { api, call } from '../api/client';
import { useCurrencies, useInvalidateAfterMutation } from '../api/queries';
import type { CreateAccountRequest } from '../api/types';
import { ErrorAlert } from '../components/common';
import { useIdempotencyKeeper } from '../lib/idempotency';

export function AccountNewPage() {
  const navigate = useNavigate();
  const currencies = useCurrencies();
  const keeper = useIdempotencyKeeper();
  const invalidate = useInvalidateAfterMutation();

  const [currency, setCurrency] = useState('');
  const [label, setLabel] = useState('');
  const [ownerRef, setOwnerRef] = useState('');
  const [currencyError, setCurrencyError] = useState<string | null>(null);

  const create = useMutation({
    mutationFn: async (body: CreateAccountRequest) => {
      try {
        const { data } = await call(
          api.POST('/v1/accounts', { body, params: { header: { 'Idempotency-Key': keeper.current() } } }),
        );
        keeper.settle();
        return data;
      } catch (err) {
        keeper.settle(err);
        throw err;
      }
    },
    onSuccess: async (account) => {
      await invalidate();
      notifications.show({ color: 'teal', title: 'Account created', message: `${account.currency} account ${account.label ?? ''}`.trim() });
      navigate(`/accounts/${account.id}`);
    },
  });

  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (create.isPending) return;
    if (!currency) {
      setCurrencyError('Choose a currency');
      return;
    }
    setCurrencyError(null);
    const body: CreateAccountRequest = { currency };
    if (label.trim()) body.label = label.trim();
    if (ownerRef.trim()) body.owner_ref = ownerRef.trim();
    create.mutate(body);
  };

  return (
    <Stack gap="md" maw={560}>
      <Title order={1} size="h2">
        New account
      </Title>
      <Paper withBorder p="lg" component="form" onSubmit={onSubmit} noValidate aria-label="New account">
        <Stack gap="md">
          <ErrorAlert error={currencies.error} title="Could not load currencies" />
          <NativeSelect
            label="Currency"
            required
            value={currency}
            error={currencyError}
            onChange={(e) => setCurrency(e.currentTarget.value)}
            disabled={currencies.isPending}
            data={[
              { value: '', label: currencies.isPending ? 'Loading…' : 'Choose a currency' },
              ...(currencies.data ?? []).map((c) => ({
                value: c.code,
                label: `${c.code} (${c.minor_units} decimal${c.minor_units === 1 ? '' : 's'})`,
              })),
            ]}
          />
          <TextInput label="Label" description="A name for operators, e.g. “Main account”" maxLength={128} value={label} onChange={(e) => setLabel(e.currentTarget.value)} />
          <TextInput
            label="Owner reference"
            description="Opaque reference from the calling system. Do not enter personal data."
            maxLength={128}
            value={ownerRef}
            onChange={(e) => setOwnerRef(e.currentTarget.value)}
          />
          <Text size="xs" c="dimmed">
            The balance starts at zero.
          </Text>
          <ErrorAlert error={create.error} title="Could not create the account" />
          <Group justify="flex-end">
            <Button variant="default" component={Link} to="/accounts">
              Cancel
            </Button>
            <Button type="submit" loading={create.isPending} disabled={create.isPending}>
              Create account
            </Button>
          </Group>
        </Stack>
      </Paper>
    </Stack>
  );
}
