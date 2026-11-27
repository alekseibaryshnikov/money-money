import { Anchor, Stack, Text, Title } from '@mantine/core';
import { Link } from 'react-router';

export function NotFoundPage() {
  return (
    <Stack gap="sm">
      <Title order={1} size="h2">
        Page not found
      </Title>
      <Text>
        There is nothing at this address.{' '}
        <Anchor component={Link} to="/accounts">
          Go to accounts
        </Anchor>
        .
      </Text>
    </Stack>
  );
}
