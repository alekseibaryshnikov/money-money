import { useMemo } from 'react';
import { Group, Select, Stack, Text, TextInput } from '@mantine/core';
import { useAccount, useAccountList, useMinorUnits } from '../api/queries';
import { formatAmount, isUuid, shortId } from '../lib/money';
import { describeError } from '../lib/problems';
import { StatusBadge } from './common';

/**
 * Picks an account either from a searchable list of active accounts or by pasting its ID.
 * Both controls edit the same value; the chosen account is always resolved with GET /v1/accounts/{id}
 * so a pasted ID that is not in the first page of the list still works.
 */
export function AccountPicker({
  label,
  value,
  onChange,
  excludeId,
  error,
}: {
  label: string;
  value: string;
  onChange: (id: string) => void;
  excludeId?: string;
  error?: string | null;
}) {
  const list = useAccountList({ status: 'active' });
  const minorUnits = useMinorUnits();
  const trimmed = value.trim();
  const account = useAccount(isUuid(trimmed) ? trimmed : undefined);
  const resolved = account.data && account.data.id === trimmed ? account.data : undefined;

  const options = useMemo(() => {
    const items = list.data?.pages.flatMap((p) => p.items) ?? [];
    return items
      .filter((a) => a.id !== excludeId)
      .map((a) => ({
        value: a.id,
        label: `${a.label ?? '(no label)'} · ${shortId(a.id)} · ${formatAmount(a.balance, a.currency, minorUnits(a.currency))}`,
      }));
  }, [list.data, excludeId, minorUnits]);

  const slug = label.toLowerCase().replace(/[^a-z]+/g, '-');
  const idError =
    trimmed && !isUuid(trimmed)
      ? 'Not a valid account ID'
      : account.error
        ? describeError(account.error).message
        : error ?? null;

  return (
    <Stack gap="xs">
      <Select
        label={label}
        placeholder={list.isPending ? 'Loading accounts…' : 'Search active accounts'}
        searchable
        clearable
        nothingFoundMessage="No matching active account"
        data={options}
        value={options.some((o) => o.value === trimmed) ? trimmed : null}
        onChange={(v) => onChange(v ?? '')}
        comboboxProps={{ withinPortal: true }}
      />
      <TextInput
        label={`${label} ID`}
        description="Or paste the account ID"
        placeholder="00000000-0000-0000-0000-000000000000"
        ff="monospace"
        value={value}
        onChange={(e) => onChange(e.currentTarget.value)}
        error={idError}
        autoComplete="off"
        spellCheck={false}
        id={`${slug}-id`}
      />
      {resolved && (
        <Group gap="xs" aria-live="polite">
          <Text size="sm" fw={500}>
            {resolved.label ?? '(no label)'}
          </Text>
          <Text size="sm" c="dimmed">
            {resolved.currency} · {formatAmount(resolved.balance, resolved.currency, minorUnits(resolved.currency))}
          </Text>
          <StatusBadge status={resolved.status} />
        </Group>
      )}
    </Stack>
  );
}
