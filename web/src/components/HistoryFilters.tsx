import { Button, Group, NativeSelect, TextInput } from '@mantine/core';
import type { ReactNode } from 'react';
import { TYPES, TYPE_LABEL, type useHistoryFilters } from '../lib/historyFilters';

export function HistoryFilters({
  filters,
  showDirection,
  children,
}: {
  filters: ReturnType<typeof useHistoryFilters>;
  showDirection?: boolean;
  children?: ReactNode;
}) {
  const { raw, set, clear, active } = filters;
  return (
    <Group align="flex-end" gap="md" component="form" role="search" aria-label="Filter transactions" onSubmit={(e) => e.preventDefault()}>
      {children}
      <NativeSelect
        label="Type"
        value={raw.type}
        onChange={(e) => set('type', e.currentTarget.value)}
        data={[{ value: '', label: 'All types' }, ...TYPES.map((t) => ({ value: t, label: TYPE_LABEL[t] }))]}
        w={150}
      />
      {showDirection && (
        <NativeSelect
          label="Direction"
          value={raw.direction}
          onChange={(e) => set('direction', e.currentTarget.value)}
          data={[
            { value: '', label: 'Both' },
            { value: 'credit', label: 'Credit (in)' },
            { value: 'debit', label: 'Debit (out)' },
          ]}
          w={150}
        />
      )}
      <TextInput type="date" label="From date" value={raw.from} onChange={(e) => set('from', e.currentTarget.value)} w={170} />
      <TextInput
        type="date"
        label="To date (inclusive)"
        value={raw.to}
        onChange={(e) => set('to', e.currentTarget.value)}
        w={170}
        min={raw.from || undefined}
      />
      {active && (
        <Button variant="subtle" onClick={clear}>
          Clear filters
        </Button>
      )}
    </Group>
  );
}
