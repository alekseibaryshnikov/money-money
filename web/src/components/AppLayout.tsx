import { AppShell, Container, Group, Text, UnstyledButton } from '@mantine/core';
import { IconBuildingBank } from '@tabler/icons-react';
import { NavLink, Outlet, Link } from 'react-router';
import classes from './AppLayout.module.css';

const LINKS = [
  { to: '/accounts', label: 'Accounts' },
  { to: '/transfers/new', label: 'Send money' },
  { to: '/transactions', label: 'Transactions' },
];

export function AppLayout() {
  return (
    <AppShell header={{ height: 56 }} padding="md">
      <AppShell.Header>
        <a href="#main" className={classes.skip}>
          Skip to content
        </a>
        <Container size="xl" h="100%">
          <Group h="100%" justify="space-between" wrap="nowrap">
            <UnstyledButton component={Link} to="/accounts" className={classes.brand} aria-label="money-money home">
              <Group gap={8} wrap="nowrap">
                <IconBuildingBank size={22} aria-hidden />
                <Text fw={700}>money-money</Text>
                <Text size="sm" c="dimmed" visibleFrom="sm">
                  back office
                </Text>
              </Group>
            </UnstyledButton>
            <nav aria-label="Main">
              <Group gap={4} wrap="nowrap">
                {LINKS.map((l) => (
                  <NavLink
                    key={l.to}
                    to={l.to}
                    end={l.to === '/accounts' ? false : true}
                    className={({ isActive }) => (isActive ? `${classes.link} ${classes.active}` : classes.link)}
                  >
                    {l.label}
                  </NavLink>
                ))}
              </Group>
            </nav>
          </Group>
        </Container>
      </AppShell.Header>
      <AppShell.Main>
        <Container size="xl" id="main" tabIndex={-1}>
          <Outlet />
        </Container>
      </AppShell.Main>
    </AppShell>
  );
}
