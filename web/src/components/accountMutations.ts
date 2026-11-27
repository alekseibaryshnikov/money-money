import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, call, ifMatch } from '../api/client';
import { invalidateAfterMutation, keys } from '../api/queries';
import type { Account, UpdateAccountRequest } from '../api/types';

/** PATCH /v1/accounts/{id} with If-Match set to the version the user is looking at. */
export function usePatchAccount(account: Account) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (body: UpdateAccountRequest) =>
      (
        await call(
          api.PATCH('/v1/accounts/{id}', {
            params: { path: { id: account.id }, header: { 'If-Match': ifMatch(account.version) } },
            body,
          }),
        )
      ).data,
    onSuccess: async (updated) => {
      client.setQueryData(keys.account(updated.id), updated);
      await invalidateAfterMutation(client);
    },
  });
}

/** DELETE /v1/accounts/{id} (close). Idempotent on the server. */
export function useCloseAccount(account: Account) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async () => {
      await call(api.DELETE('/v1/accounts/{id}', { params: { path: { id: account.id } } }));
    },
    onSuccess: () => invalidateAfterMutation(client),
  });
}

/** Refetches the account so the user can retry on top of the latest version. */
export function useReloadAccount(id: string) {
  const client = useQueryClient();
  return () => client.refetchQueries({ queryKey: keys.account(id), exact: true });
}
