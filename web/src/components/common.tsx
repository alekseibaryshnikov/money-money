import type { ReactNode } from 'react';
import { Alert, Badge, Button, Center, Group, Text } from '@mantine/core';
import { IconAlertCircle, IconArrowDownRight, IconArrowUpRight, IconLock, IconSnowflake, IconCircleCheck } from '@tabler/icons-react';
import { formatAmount } from '../lib/money';
import { describeError } from '../lib/problems';
import { useMinorUnits } from '../api/queries';
import type { AccountStatus, Direction } from '../api/types';

/** An amount in its currency, formatted from the decimal string with the currency's minor units. */
export function Money({ amount, currency, sign }: { amount: string; currency: string; sign?: 'plus' | 'minus' }) {
  const minorUnits = useMinorUnits();
  const text = formatAmount(amount, currency, minorUnits(currency));
  const prefix = sign === 'plus' ? '+' : sign === 'minus' ? '−' : '';
  return (
    <span className="money" style={{ fontVariantNumeric: 'tabular-nums', whiteSpace: 'nowrap' }}>
      {prefix}
      {text}
    </span>
  );
}

const STATUS: Record<AccountStatus, { color: string; icon: ReactNode; label: string }> = {
  active: { color: 'teal', icon: <IconCircleCheck size={14} aria-hidden />, label: 'Active' },
  frozen: { color: 'blue', icon: <IconSnowflake size={14} aria-hidden />, label: 'Frozen' },
  closed: { color: 'gray', icon: <IconLock size={14} aria-hidden />, label: 'Closed' },
};

export function StatusBadge({ status }: { status: AccountStatus }) {
  const s = STATUS[status];
  return (
    <Badge color={s.color} variant="light" leftSection={s.icon}>
      {s.label}
    </Badge>
  );
}

/** Credit / debit with an arrow icon, a text label and colour (never colour alone). */
export function DirectionLabel({ direction }: { direction: Direction }) {
  const credit = direction === 'credit';
  return (
    <Group gap={4} wrap="nowrap" c={credit ? 'teal.8' : 'red.8'}>
      {credit ? <IconArrowDownRight size={16} aria-hidden /> : <IconArrowUpRight size={16} aria-hidden />}
      <Text size="sm" fw={500} span>
        {credit ? 'Credit' : 'Debit'}
      </Text>
    </Group>
  );
}

/** Shows an API error as a friendly message with the server's detail as secondary text. */
export function ErrorAlert({ error, title, children }: { error: unknown; title?: string; children?: ReactNode }) {
  if (!error) return null;
  const e = describeError(error);
  return (
    <Alert color="red" variant="light" icon={<IconAlertCircle aria-hidden />} title={title ?? 'Something went wrong'} role="alert">
      <Text size="sm">{e.message}</Text>
      {e.detail && (
        <Text size="xs" c="dimmed" mt={4}>
          {e.detail}
        </Text>
      )}
      {children}
    </Alert>
  );
}

export function LoadMore({
  hasNextPage,
  isFetchingNextPage,
  fetchNextPage,
}: {
  hasNextPage: boolean;
  isFetchingNextPage: boolean;
  fetchNextPage: () => unknown;
}) {
  if (!hasNextPage) return null;
  return (
    <Center mt="md">
      <Button variant="default" onClick={() => fetchNextPage()} loading={isFetchingNextPage}>
        Load more
      </Button>
    </Center>
  );
}
