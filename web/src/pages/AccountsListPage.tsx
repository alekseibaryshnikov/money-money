import { useEffect, useState } from 'react';
import { Anchor, Button, Group, NativeSelect, Paper, Table, Text, TextInput, Title, Loader, Stack } from '@mantine/core';
import { useDebouncedValue } from '@mantine/hooks';
import { IconPlus } from '@tabler/icons-react';
import { Link, useSearchParams } from 'react-router';
import { useAccountList, useCurrencies } from '../api/queries';
import type { AccountListQuery, AccountStatus } from '../api/types';
import { ErrorAlert, LoadMore, Money, StatusBadge } from '../components/common';
import { shortId } from '../lib/money';

const STATUSES: AccountStatus[] = ['active', 'frozen', 'closed'];

export function AccountsListPage() {
  const [params, setParams] = useSearchParams();
  const currency = params.get('currency') ?? '';
  const status = (params.get('status') ?? '') as AccountStatus | '';
  const ownerRefParam = params.get('owner_ref') ?? '';

  const [ownerRef, setOwnerRef] = useState(ownerRefParam);
  const [debouncedOwnerRef] = useDebouncedValue(ownerRef, 300);

  const setParam = (key: string, value: string) => {
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        if (value) next.set(key, value);
        else next.delete(key);
        return next;
      },
      { replace: true },
    );
  };

  useEffect(() => {
    if (debouncedOwnerRef !== ownerRefParam) setParam('owner_ref', debouncedOwnerRef.trim());
    // Only react to the debounced text; the URL param is the source of truth otherwise.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [debouncedOwnerRef]);

  const currencies = useCurrencies();
  const filters: AccountListQuery = {
    currency: currency || undefined,
    status: status || undefined,
    owner_ref: ownerRefParam || undefined,
  };
  const list = useAccountList(filters);
  const accounts = list.data?.pages.flatMap((p) => p.items) ?? [];

  return (
    <Stack gap="md">
      <Group justify="space-between">
        <Title order={1} size="h2">
          Accounts
        </Title>
        <Button component={Link} to="/accounts/new" leftSection={<IconPlus size={16} aria-hidden />}>
          New account
        </Button>
      </Group>

      <Paper withBorder p="md">
        <Group align="flex-end" gap="md" component="form" role="search" aria-label="Filter accounts" onSubmit={(e) => e.preventDefault()}>
          <NativeSelect
            label="Currency"
            value={currency}
            onChange={(e) => setParam('currency', e.currentTarget.value)}
            data={[{ value: '', label: 'All currencies' }, ...(currencies.data ?? []).map((c) => ({ value: c.code, label: c.code }))]}
            w={160}
          />
          <NativeSelect
            label="Status"
            value={status}
            onChange={(e) => setParam('status', e.currentTarget.value)}
            data={[{ value: '', label: 'All statuses' }, ...STATUSES.map((s) => ({ value: s, label: s[0].toUpperCase() + s.slice(1) }))]}
            w={160}
          />
          <TextInput
            label="Owner reference"
            placeholder="e.g. usr_8f3a"
            value={ownerRef}
            onChange={(e) => setOwnerRef(e.currentTarget.value)}
            w={220}
          />
          {(currency || status || ownerRefParam) && (
            <Button
              variant="subtle"
              onClick={() => {
                setOwnerRef('');
                setParams(new URLSearchParams(), { replace: true });
              }}
            >
              Clear filters
            </Button>
          )}
        </Group>
      </Paper>

      <ErrorAlert error={list.error} title="Could not load accounts" />

      <Paper withBorder>
        <Table.ScrollContainer minWidth={640}>
          <Table highlightOnHover verticalSpacing="sm" aria-label="Accounts" aria-busy={list.isFetching}>
            <Table.Thead>
              <Table.Tr>
                <Table.Th scope="col">ID</Table.Th>
                <Table.Th scope="col">Label</Table.Th>
                <Table.Th scope="col">Owner ref</Table.Th>
                <Table.Th scope="col">Currency</Table.Th>
                <Table.Th scope="col" ta="right">
                  Balance
                </Table.Th>
                <Table.Th scope="col">Status</Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {accounts.map((a) => (
                <Table.Tr key={a.id}>
                  <Table.Td>
                    <Anchor component={Link} to={`/accounts/${a.id}`} ff="monospace" title={a.id} aria-label={`Account ${a.label ?? ''} ${a.id}`.replace(/\s+/g, ' ')}>
                      {shortId(a.id)}
                    </Anchor>
                  </Table.Td>
                  <Table.Td>{a.label ?? <Text c="dimmed" span size="sm">(no label)</Text>}</Table.Td>
                  <Table.Td>{a.owner_ref ?? ''}</Table.Td>
                  <Table.Td>{a.currency}</Table.Td>
                  <Table.Td ta="right">
                    <Money amount={a.balance} currency={a.currency} />
                  </Table.Td>
                  <Table.Td>
                    <StatusBadge status={a.status} />
                  </Table.Td>
                </Table.Tr>
              ))}
              {list.isPending && (
                <Table.Tr>
                  <Table.Td colSpan={6}>
                    <Group justify="center" p="md">
                      <Loader size="sm" aria-label="Loading accounts" />
                    </Group>
                  </Table.Td>
                </Table.Tr>
              )}
              {!list.isPending && !list.error && accounts.length === 0 && (
                <Table.Tr>
                  <Table.Td colSpan={6}>
                    <Text c="dimmed" ta="center" p="md">
                      No accounts match these filters.
                    </Text>
                  </Table.Td>
                </Table.Tr>
              )}
            </Table.Tbody>
          </Table>
        </Table.ScrollContainer>
      </Paper>
      <LoadMore hasNextPage={list.hasNextPage} isFetchingNextPage={list.isFetchingNextPage} fetchNextPage={list.fetchNextPage} />
    </Stack>
  );
}
