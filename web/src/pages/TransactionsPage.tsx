import { useEffect, useState } from 'react';
import { Anchor, Group, Loader, Paper, Stack, Table, Text, TextInput, Title } from '@mantine/core';
import { useDebouncedValue } from '@mantine/hooks';
import { Link } from 'react-router';
import { useTransfers } from '../api/queries';
import type { Transfer, TransferLeg } from '../api/types';
import { ErrorAlert, LoadMore, Money } from '../components/common';
import { HistoryFilters } from '../components/HistoryFilters';
import { TYPE_LABEL, useHistoryFilters } from '../lib/historyFilters';
import { formatDateTime } from '../lib/dates';
import { formatRate, isUuid, shortId } from '../lib/money';

function Leg({ leg, external }: { leg: TransferLeg; external: boolean }) {
  if (external) {
    return (
      <Text size="sm" c="dimmed" span>
        External
      </Text>
    );
  }
  return (
    <Anchor component={Link} to={`/accounts/${leg.account_id}`} ff="monospace" size="sm" title={leg.account_id}>
      {shortId(leg.account_id)}
    </Anchor>
  );
}

function Row({ t }: { t: Transfer }) {
  return (
    <Table.Tr data-testid="transfer-row">
      <Table.Td>
        <Text size="sm" span style={{ whiteSpace: 'nowrap' }}>
          {formatDateTime(t.created_at)}
        </Text>
      </Table.Td>
      <Table.Td>{TYPE_LABEL[t.type]}</Table.Td>
      <Table.Td>
        <Leg leg={t.source} external={t.type === 'deposit'} />
      </Table.Td>
      <Table.Td>
        <Leg leg={t.destination} external={t.type === 'withdrawal'} />
      </Table.Td>
      <Table.Td ta="right">
        <Money amount={t.source.amount} currency={t.source.currency} />
      </Table.Td>
      <Table.Td ta="right">
        <Money amount={t.destination.amount} currency={t.destination.currency} />
      </Table.Td>
      <Table.Td>
        {t.fx ? (
          <Text size="sm" span>
            {formatRate(t.fx.rate)} {t.fx.base}/{t.fx.quote}
          </Text>
        ) : (
          <Text size="sm" c="dimmed" span aria-label="No conversion">
            —
          </Text>
        )}
      </Table.Td>
      <Table.Td>{t.description ?? ''}</Table.Td>
    </Table.Tr>
  );
}

export function TransactionsPage() {
  const filters = useHistoryFilters();
  const [accountText, setAccountText] = useState(filters.raw.account_id);
  const [debouncedAccount] = useDebouncedValue(accountText.trim(), 300);
  const accountInvalid = debouncedAccount !== '' && !isUuid(debouncedAccount);

  useEffect(() => {
    const next = isUuid(debouncedAccount) ? debouncedAccount : '';
    if (next !== filters.raw.account_id && (next !== '' || debouncedAccount === '')) filters.set('account_id', next);
    // The URL is updated only from the debounced text.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [debouncedAccount]);

  const { type, from, to, account_id } = filters.api;
  const query = useTransfers({ type, from, to, account_id });
  const items = query.data?.pages.flatMap((p) => p.items) ?? [];

  return (
    <Stack gap="md">
      <Title order={1} size="h2">
        Transactions
      </Title>
      <Paper withBorder p="md">
        <HistoryFilters filters={filters}>
          <TextInput
            label="Account ID"
            placeholder="Any account"
            ff="monospace"
            value={accountText}
            onChange={(e) => setAccountText(e.currentTarget.value)}
            error={accountInvalid ? 'Not a valid account ID' : null}
            w={340}
            spellCheck={false}
          />
        </HistoryFilters>
      </Paper>
      <ErrorAlert error={query.error} title="Could not load transactions" />
      <Paper withBorder>
        <Table.ScrollContainer minWidth={900}>
          <Table verticalSpacing="sm" highlightOnHover aria-label="Transactions" aria-busy={query.isFetching}>
            <Table.Thead>
              <Table.Tr>
                <Table.Th scope="col">Time</Table.Th>
                <Table.Th scope="col">Type</Table.Th>
                <Table.Th scope="col">From</Table.Th>
                <Table.Th scope="col">To</Table.Th>
                <Table.Th scope="col" ta="right">
                  Sent
                </Table.Th>
                <Table.Th scope="col" ta="right">
                  Received
                </Table.Th>
                <Table.Th scope="col">FX rate</Table.Th>
                <Table.Th scope="col">Description</Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {items.map((t) => (
                <Row key={t.id} t={t} />
              ))}
              {query.isPending && (
                <Table.Tr>
                  <Table.Td colSpan={8}>
                    <Group justify="center" p="md">
                      <Loader size="sm" aria-label="Loading transactions" />
                    </Group>
                  </Table.Td>
                </Table.Tr>
              )}
              {!query.isPending && !query.error && items.length === 0 && (
                <Table.Tr>
                  <Table.Td colSpan={8}>
                    <Text c="dimmed" ta="center" p="md">
                      No transactions{filters.active ? ' match these filters' : ' yet'}.
                    </Text>
                  </Table.Td>
                </Table.Tr>
              )}
            </Table.Tbody>
          </Table>
        </Table.ScrollContainer>
      </Paper>
      <LoadMore hasNextPage={query.hasNextPage} isFetchingNextPage={query.isFetchingNextPage} fetchNextPage={query.fetchNextPage} />
    </Stack>
  );
}
