import { useState, type FormEvent } from 'react';
import { Button, Group, Stack, TextInput } from '@mantine/core';
import { notifications } from '@mantine/notifications';
import type { Account, UpdateAccountRequest } from '../api/types';
import { problemCode } from '../lib/problems';
import { ErrorAlert } from './common';
import { usePatchAccount, useReloadAccount } from './accountMutations';

/** Edits label and owner_ref. Sends If-Match; on version_conflict offers "Reload latest". */
export function EditAccountForm({ account, onDone }: { account: Account; onDone: () => void }) {
  const patch = usePatchAccount(account);
  const reload = useReloadAccount(account.id);
  const [label, setLabel] = useState(account.label ?? '');
  const [ownerRef, setOwnerRef] = useState(account.owner_ref ?? '');
  const conflict = problemCode(patch.error) === 'version_conflict';

  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (patch.isPending) return;
    const body: UpdateAccountRequest = {};
    const newLabel = label.trim() === '' ? null : label.trim();
    const newOwner = ownerRef.trim() === '' ? null : ownerRef.trim();
    if (newLabel !== (account.label ?? null)) body.label = newLabel;
    if (newOwner !== (account.owner_ref ?? null)) body.owner_ref = newOwner;
    if (Object.keys(body).length === 0) {
      onDone();
      return;
    }
    patch.mutate(body, {
      onSuccess: () => {
        notifications.show({ color: 'teal', title: 'Account updated', message: 'Label and owner reference saved.' });
        onDone();
      },
    });
  };

  const reloadLatest = async () => {
    await reload();
    patch.reset();
    // The parent re-renders this form with the latest account; keep the user's edits so they can resubmit.
  };

  return (
    <form onSubmit={onSubmit} noValidate aria-label="Edit account">
      <Stack gap="md">
        <TextInput label="Label" maxLength={128} value={label} onChange={(e) => setLabel(e.currentTarget.value)} data-autofocus />
        <TextInput
          label="Owner reference"
          description="Opaque reference. Do not enter personal data. Leave empty to clear."
          maxLength={128}
          value={ownerRef}
          onChange={(e) => setOwnerRef(e.currentTarget.value)}
        />
        <ErrorAlert error={patch.error} title={conflict ? 'The account changed' : 'Could not save'}>
          {conflict && (
            <Button mt="sm" size="xs" variant="light" onClick={reloadLatest}>
              Reload latest
            </Button>
          )}
        </ErrorAlert>
        <Group justify="flex-end">
          <Button variant="default" onClick={onDone} disabled={patch.isPending}>
            Cancel
          </Button>
          <Button type="submit" loading={patch.isPending} disabled={patch.isPending}>
            Save
          </Button>
        </Group>
      </Stack>
    </form>
  );
}
