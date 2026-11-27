import { createTheme } from '@mantine/core';
import { QueryClient } from '@tanstack/react-query';

export const theme = createTheme({
  primaryColor: 'blue',
  defaultRadius: 'sm',
  fontFamily: 'Inter, system-ui, -apple-system, "Segoe UI", Roboto, sans-serif',
});

export function createQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { staleTime: 5_000, refetchOnWindowFocus: false },
      // Never auto-retry mutations: money POSTs are retried only by the user, with the same key.
      mutations: { retry: false },
    },
  });
}
