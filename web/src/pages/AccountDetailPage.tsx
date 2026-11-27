import { useState, type ReactNode } from 'react';
import {
  Anchor,
  Breadcrumbs,
  Button,
  Card,
  CopyButton,
  Group,
  Loader,
  Modal,
  SimpleGrid,
  Stack,
  Text,
  Title,
  ActionIcon,
  Tooltip,
} from '@mantine/core';
import { notifications } from '@mantine/notifications';
import {
  IconArrowsExchange,
  IconCheck,
  IconCopy,
  IconLock,
  IconMinus,
  IconPencil,
  IconPlayerPlay,
  IconPlus,
  IconSnowflake,
} from '@tabler/icons-react';
import { Link, useParams } from 'react-router';
import { useAccount } from '../api/queries';
import type { Account } from '../api/types';
import { ErrorAlert, Money, StatusBadge } from '../components/common';
import { EditAccountForm } from '../components/EditAccountForm';
import { EntriesTable } from '../components/EntriesTable';
import { FundingForm, type FundingKind } from '../components/FundingForm';
import { useCloseAccount, usePatchAccount, useReloadAccount } from '../components/accountMutations';
import { formatDateTime } from '../lib/dates';
import { isUuid, isZeroAmount, shortId } from '../lib/money';
import { problemCode } from '../lib/problems';

type Dialog = 'edit' | 'close' | FundingKind | null;

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div>
      <Text size="xs" c="dimmed" tt="uppercase" fw={600}>
        {label}
      </Text>
      <Text size="sm" component="div">
        {children}
      </Text>
    </div>
  );
}

function CloseConfirm({ account, onDone }: { account: Account; onDone: () => void }) {
  const close = useCloseAccount(account);
  return (
    <Stack gap="md">
      <Text size="sm">
        Close account <b>{account.label ?? account.id}</b>? A closed account can no longer send or receive money. It stays
        readable, and this cannot be undone from the UI.
      </Text>
      <ErrorAlert error={close.error} title="Could not close the account" />
      <Group justify="flex-end">
        <Button variant="default" onClick={onDone} disabled={close.isPending} data-autofocus>
          Cancel
        </Button>
        <Button
          color="red"
          loading={close.isPending}
          disabled={close.isPending}
          onClick={() =>
            close.mutate(undefined, {
              onSuccess: () => {
                notifications.show({ color: 'teal', title: 'Account closed', message: account.label ?? account.id });
                onDone();
              },
            })
          }
        >
          Close account
        </Button>
      </Group>
    </Stack>
  );
}

function AccountHeader({ account }: { account: Account }) {
  const [dialog, setDialog] = useState<Dialog>(null);
  const patch = usePatchAccount(account);
  const reload = useReloadAccount(account.id);
  const closeDialog = () => setDialog(null);

  const closed = account.status === 'closed';
  const active = account.status === 'active';
  const nonZero = !isZeroAmount(account.balance);
  const conflict = problemCode(patch.error) === 'version_conflict';

  const toggleFreeze = () => {
    if (patch.isPending) return;
    const status = active ? 'frozen' : 'active';
    patch.mutate(
      { status },
      {
        onSuccess: () =>
          notifications.show({ color: 'teal', title: status === 'frozen' ? 'Account frozen' : 'Account unfrozen', message: account.label ?? account.id }),
      },
    );
  };

  const moneyHint = closed
    ? 'Money cannot be moved: the account is closed.'
    : !active
      ? 'Money cannot be moved while the account is frozen.'
      : null;
  const closeHint = closed ? null : nonZero ? 'Close is disabled: the balance must be zero first. Withdraw or transfer the remaining money.' : null;

  return (
    <Card withBorder padding="lg">
      <Stack gap="md">
        <Group justify="space-between" align="flex-start">
          <div>
            <Group gap="sm">
              <Title order={1} size="h2">
                {account.label ?? 'Unlabelled account'}
              </Title>
              <StatusBadge status={account.status} />
            </Group>
            <Group gap={4}>
              <Text size="sm" c="dimmed" ff="monospace" data-testid="account-id">
                {account.id}
              </Text>
              <CopyButton value={account.id}>
                {({ copied, copy }) => (
                  <Tooltip label={copied ? 'Copied' : 'Copy account ID'}>
                    <ActionIcon variant="subtle" color="gray" onClick={copy} aria-label="Copy account ID" size="sm">
                      {copied ? <IconCheck size={14} aria-hidden /> : <IconCopy size={14} aria-hidden />}
                    </ActionIcon>
                  </Tooltip>
                )}
              </CopyButton>
            </Group>
          </div>
          <div style={{ textAlign: 'right' }}>
            <Text size="xs" c="dimmed" tt="uppercase" fw={600}>
              Balance
            </Text>
            <Text size="xl" fw={700} data-testid="account-balance">
              <Money amount={account.balance} currency={account.currency} />
            </Text>
          </div>
        </Group>

        <SimpleGrid cols={{ base: 2, sm: 5 }}>
          <Field label="Currency">{account.currency}</Field>
          <Field label="Owner ref">{account.owner_ref ?? '—'}</Field>
          <Field label="Version">{account.version}</Field>
          <Field label="Created">{formatDateTime(account.created_at)}</Field>
          <Field label={account.closed_at ? 'Closed' : 'Updated'}>{formatDateTime(account.closed_at ?? account.updated_at)}</Field>
        </SimpleGrid>

        <Group gap="sm" role="toolbar" aria-label="Account actions">
          <Button leftSection={<IconPlus size={16} aria-hidden />} onClick={() => setDialog('deposit')} disabled={!active} aria-describedby={moneyHint ? 'money-hint' : undefined}>
            Deposit
          </Button>
          <Button
            variant="light"
            leftSection={<IconMinus size={16} aria-hidden />}
            onClick={() => setDialog('withdrawal')}
            disabled={!active}
            aria-describedby={moneyHint ? 'money-hint' : undefined}
          >
            Withdraw
          </Button>
          {active ? (
            <Button
              variant="light"
              component={Link}
              to={`/transfers/new?source=${account.id}`}
              leftSection={<IconArrowsExchange size={16} aria-hidden />}
            >
              Send money
            </Button>
          ) : (
            <Button variant="light" leftSection={<IconArrowsExchange size={16} aria-hidden />} disabled aria-describedby="money-hint">
              Send money
            </Button>
          )}
          <Button variant="default" leftSection={<IconPencil size={16} aria-hidden />} onClick={() => setDialog('edit')} disabled={closed}>
            Edit
          </Button>
          {!closed && (
            <Button
              variant="default"
              leftSection={active ? <IconSnowflake size={16} aria-hidden /> : <IconPlayerPlay size={16} aria-hidden />}
              onClick={toggleFreeze}
              loading={patch.isPending}
              disabled={patch.isPending}
            >
              {active ? 'Freeze' : 'Unfreeze'}
            </Button>
          )}
          {!closed && (
            <Button
              color="red"
              variant="outline"
              leftSection={<IconLock size={16} aria-hidden />}
              onClick={() => setDialog('close')}
              disabled={nonZero}
              aria-describedby={closeHint ? 'close-hint' : undefined}
            >
              Close account
            </Button>
          )}
        </Group>
        {(moneyHint || closeHint) && (
          <Stack gap={2}>
            {moneyHint && (
              <Text size="xs" c="dimmed" id="money-hint">
                {moneyHint}
              </Text>
            )}
            {closeHint && (
              <Text size="xs" c="dimmed" id="close-hint">
                {closeHint}
              </Text>
            )}
          </Stack>
        )}

        <ErrorAlert error={patch.error} title={conflict ? 'The account changed' : 'Could not update the account'}>
          {conflict && (
            <Button
              mt="sm"
              size="xs"
              variant="light"
              onClick={async () => {
                await reload();
                patch.reset();
              }}
            >
              Reload latest
            </Button>
          )}
        </ErrorAlert>
      </Stack>

      <Modal opened={dialog === 'edit'} onClose={closeDialog} title="Edit account">
        <EditAccountForm account={account} onDone={closeDialog} />
      </Modal>
      <Modal opened={dialog === 'deposit'} onClose={closeDialog} title={`Deposit to ${account.label ?? 'account'}`}>
        <FundingForm account={account} kind="deposit" onDone={closeDialog} />
      </Modal>
      <Modal opened={dialog === 'withdrawal'} onClose={closeDialog} title={`Withdraw from ${account.label ?? 'account'}`}>
        <FundingForm account={account} kind="withdrawal" onDone={closeDialog} />
      </Modal>
      <Modal opened={dialog === 'close'} onClose={closeDialog} title="Close account">
        <CloseConfirm account={account} onDone={closeDialog} />
      </Modal>
    </Card>
  );
}

export function AccountDetailPage() {
  const { id = '' } = useParams();
  const valid = isUuid(id);
  const account = useAccount(id);

  return (
    <Stack gap="lg">
      <Breadcrumbs>
        <Anchor component={Link} to="/accounts" size="sm">
          Accounts
        </Anchor>
        <Text size="sm">{account.data?.label ?? shortId(id)}</Text>
      </Breadcrumbs>
      {!valid && <ErrorAlert error={new Error('That is not a valid account ID.')} title="Invalid account ID" />}
      {valid && account.isPending && <Loader aria-label="Loading account" />}
      <ErrorAlert error={account.error} title="Could not load the account" />
      {account.data && (
        <>
          <AccountHeader account={account.data} />
          <Title order={2} size="h3">
            Transaction history
          </Title>
          <EntriesTable accountId={account.data.id} />
        </>
      )}
    </Stack>
  );
}
