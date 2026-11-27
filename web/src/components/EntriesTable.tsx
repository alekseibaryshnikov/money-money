import { Anchor, Group, Loader, Paper, Stack, Table, Text } from '@mantine/core';
import { Link } from 'react-router';
import { useEntries } from '../api/queries';
import type { Entry } from '../api/types';
import { formatDateTime } from '../lib/dates';
import { formatRate, shortId } from '../lib/money';
import { DirectionLabel, ErrorAlert, LoadMore, Money } from './common';
import { HistoryFilters } from './HistoryFilters';
import { TYPE_LABEL, useHistoryFilters } from '../lib/historyFilters';

function Counterparty({ entry }: { entry: Entry }) {
  if (!entry.counterparty_account_id) {
    return (
      <Text size="sm" c="dimmed" span>
        External ({entry.type === 'deposit' ? 'deposit' : entry.type === 'withdrawal' ? 'withdrawal' : 'outside'})
      </Text>
    );
  }
  return (
    <Anchor component={Link} to={`/accounts/${entry.counterparty_account_id}`} ff="monospace" size="sm" title={entry.counterparty_account_id}>
      {shortId(entry.counterparty_account_id)}
    </Anchor>
  );
}

function FxCell({ entry }: { entry: Entry }) {
  if (!entry.fx) return <Text size="sm" c="dimmed" span aria-label="No conversion">—</Text>;
  const other = <Money amount={entry.fx.converted_amount} currency={entry.fx.converted_currency} />;
  return (
    <Stack gap={0}>
      <Text size="sm" span>
        {entry.direction === 'debit' ? 'Recipient got ' : 'Sender sent '}
        {other}
      </Text>
      <Text size="xs" c="dimmed" span>
        rate {formatRate(entry.fx.rate)}
      </Text>
    </Stack>
  );
}

/** Transaction history of one account: newest first, URL-kept filters, cursor "Load more". */
export function EntriesTable({ accountId }: { accountId: string }) {
  const filters = useHistoryFilters();
  const { type, direction, from, to } = filters.api;
  const query = useEntries(accountId, { type, direction, from, to });
  const entries = query.data?.pages.flatMap((p) => p.items) ?? [];

  return (
    <Stack gap="md">
      <HistoryFilters filters={filters} showDirection />
      <ErrorAlert error={query.error} title="Could not load the transaction history" />
      <Paper withBorder>
        <Table.ScrollContainer minWidth={960}>
          <Table verticalSpacing="sm" highlightOnHover aria-label="Transaction history" aria-busy={query.isFetching}>
            <Table.Thead>
              <Table.Tr>
                <Table.Th scope="col">Time</Table.Th>
                <Table.Th scope="col">Type</Table.Th>
                <Table.Th scope="col">Direction</Table.Th>
                <Table.Th scope="col">Counterparty</Table.Th>
                <Table.Th scope="col" ta="right">
                  Amount
                </Table.Th>
                <Table.Th scope="col">FX</Table.Th>
                <Table.Th scope="col" ta="right">
                  Balance after
                </Table.Th>
                <Table.Th scope="col">Description</Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {entries.map((e) => (
                <Table.Tr key={e.entry_id} data-testid="entry-row">
                  <Table.Td>
                    <Text size="sm" span style={{ whiteSpace: 'nowrap' }}>
                      {formatDateTime(e.created_at)}
                    </Text>
                  </Table.Td>
                  <Table.Td>{TYPE_LABEL[e.type]}</Table.Td>
                  <Table.Td>
                    <DirectionLabel direction={e.direction} />
                  </Table.Td>
                  <Table.Td>
                    <Counterparty entry={e} />
                  </Table.Td>
                  <Table.Td ta="right">
                    <Text size="sm" span fw={500} c={e.direction === 'credit' ? 'teal.8' : 'red.8'}>
                      <Money amount={e.amount} currency={e.currency} sign={e.direction === 'credit' ? 'plus' : 'minus'} />
                    </Text>
                  </Table.Td>
                  <Table.Td>
                    <FxCell entry={e} />
                  </Table.Td>
                  <Table.Td ta="right">
                    <Money amount={e.balance_after} currency={e.currency} />
                  </Table.Td>
                  <Table.Td>{e.description ?? ''}</Table.Td>
                </Table.Tr>
              ))}
              {query.isPending && (
                <Table.Tr>
                  <Table.Td colSpan={8}>
                    <Group justify="center" p="md">
                      <Loader size="sm" aria-label="Loading history" />
                    </Group>
                  </Table.Td>
                </Table.Tr>
              )}
              {!query.isPending && !query.error && entries.length === 0 && (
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
