import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, expect, it, vi } from 'vitest';
import type { MonitorClient } from '../entities/monitor';
import { App } from './App';
const id = 'aa29443e-c597-4e7b-9202-a4762e0e04c0';
const monitor = {
  id,
  targetUrl: 'https://example.com/',
  createdAt: '2026-10-02T12:00:00Z',
};
const client: MonitorClient = {
  getHistory: vi.fn().mockResolvedValue({
    kind: 'success',
    data: { items: [], nextCursor: null },
  }),
  login: vi.fn().mockResolvedValue({
    kind: 'success',
    data: { id, username: 'operator1', role: 'operator' },
  }),
  logout: vi.fn().mockResolvedValue({ kind: 'success', data: null }),
  me: vi.fn().mockResolvedValue({
    kind: 'success',
    data: { id, username: 'operator1', role: 'operator' },
  }),
  listUsers: vi.fn().mockResolvedValue({
    kind: 'success',
    data: { items: [] },
  }),
  createUser: vi.fn(),
  setUserRole: vi.fn(),
  setUserDisabled: vi.fn(),
  deleteUser: vi.fn(),
  getSystemStatus: vi.fn(),
  listOpenIncidents: vi.fn(),
  getIncidents: vi.fn().mockResolvedValue({
    kind: 'success',
    data: { items: [], nextCursor: null },
  }),
  getScheduling: vi
    .fn()
    .mockResolvedValue({ kind: 'success', data: { state: 'active' } }),
  setScheduling: vi.fn(),
  deleteMonitor: vi.fn().mockResolvedValue({ kind: 'deleted' }),
  createMonitor: vi.fn().mockResolvedValue({ kind: 'created', monitor }),
  listMonitors: vi.fn().mockResolvedValue({
    kind: 'success',
    data: { items: [], nextCursor: null },
  }),
  getMonitor: vi.fn().mockResolvedValue({ kind: 'success', data: monitor }),
  getAvailability: vi.fn().mockResolvedValue({
    kind: 'success',
    data: {
      status: 'unknown',
      reason: 'no_result',
      evaluatedAt: '2026-10-02T12:00:00Z',
    },
  }),
  getLatestResult: vi.fn().mockResolvedValue({ kind: 'success', data: null }),
  editTarget: vi.fn().mockResolvedValue({ kind: 'edited', data: monitor }),
};
afterEach(() => window.history.replaceState(null, '', '/'));
it('supports keyboard creation and detail navigation', async () => {
  window.history.replaceState(null, '', '/');
  render(<App client={client} />);
  await userEvent.type(
    await screen.findByLabelText('Target URL'),
    'https://example.com/{Enter}',
  );
  expect(
    await screen.findByRole('heading', { name: 'Monitor detail' }),
  ).toBeInTheDocument();
  expect(window.location.pathname).toBe('/monitors/' + id);
});
it('reacts to native back and forward route events', async () => {
  window.history.replaceState(null, '', '/');
  window.history.pushState(null, '', '/monitors/' + id);
  render(<App client={client} />);
  expect(
    await screen.findByRole('heading', { name: 'Monitor detail' }),
  ).toBeInTheDocument();
  window.history.back();
  expect(
    await screen.findByRole('heading', { name: 'Monitors' }),
  ).toBeInTheDocument();
  window.history.forward();
  expect(
    await screen.findByRole('heading', { name: 'Monitor detail' }),
  ).toBeInTheDocument();
});
it('marks the Monitors console navigation as current on the list', async () => {
  window.history.replaceState(null, '', '/monitors');
  render(<App client={client} />);
  const nav = screen.getByRole('navigation', { name: 'Console' });
  expect(nav).toContainElement(screen.getByRole('link', { name: 'Monitors' }));
  expect(screen.getByRole('link', { name: 'Monitors' })).toHaveAttribute(
    'aria-current',
    'page',
  );
  expect(screen.getByRole('link', { name: 'New monitor' })).toHaveAttribute(
    'href',
    '/monitors#create-monitor',
  );
  await userEvent.click(screen.getByRole('link', { name: 'New monitor' }));
  expect(await screen.findByLabelText('Target URL')).toHaveFocus();
});
it('marks the System console navigation as current on the system page', async () => {
  window.history.replaceState(null, '', '/system');
  render(<App client={client} />);
  expect(screen.getByRole('link', { name: 'System' })).toHaveAttribute(
    'aria-current',
    'page',
  );
  expect(
    await screen.findByRole('heading', { name: 'System' }),
  ).toBeInTheDocument();
  expect(document.title).toBe('System · uptime-lab');
});
it('redirects anonymous visitors to login and signs in from there', async () => {
  let loggedIn = false;
  const anonymousClient: MonitorClient = {
    ...client,
    me: vi.fn().mockImplementation(async () =>
      loggedIn
        ? {
            kind: 'success',
            data: { id, username: 'operator1', role: 'operator' as const },
          }
        : {
            kind: 'error',
            error: {
              kind: 'http',
              status: 401,
              message: 'The credentials are invalid.',
            } as never,
          },
    ),
    login: vi.fn().mockImplementation(async () => {
      loggedIn = true;
      return {
        kind: 'success',
        data: { id, username: 'operator1', role: 'operator' as const },
      };
    }),
  };
  window.history.replaceState(null, '', '/monitors');
  render(<App client={anonymousClient} />);
  expect(
    await screen.findByRole('heading', { name: 'Log in' }),
  ).toBeInTheDocument();
  expect(window.location.pathname).toBe('/login');

  await userEvent.type(screen.getByLabelText('Username'), 'operator1');
  await userEvent.type(
    screen.getByLabelText('Password'),
    'correct-horse-battery',
  );
  await userEvent.click(screen.getByRole('button', { name: 'Log in' }));
  expect(
    await screen.findByRole('heading', { name: 'Monitors' }),
  ).toBeInTheDocument();
  expect(window.location.pathname).toBe('/monitors');
  expect(screen.getByTestId('session-username')).toHaveTextContent('operator1');
});

it('shows a generic login error without leaving the login page', async () => {
  const failingClient: MonitorClient = {
    ...client,
    me: vi.fn().mockResolvedValue({
      kind: 'error',
      error: {
        kind: 'http',
        status: 401,
        message: 'The credentials are invalid.',
      },
    }),
    login: vi.fn().mockResolvedValue({
      kind: 'error',
      error: {
        kind: 'http',
        status: 401,
        message: 'Invalid username or password.',
      },
    }),
  };
  window.history.replaceState(null, '', '/login');
  render(<App client={failingClient} />);
  await screen.findByRole('heading', { name: 'Log in' });
  await userEvent.type(screen.getByLabelText('Username'), 'operator1');
  await userEvent.type(screen.getByLabelText('Password'), 'wrong-password');
  await userEvent.click(screen.getByRole('button', { name: 'Log in' }));
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'Invalid username or password.',
  );
  expect(window.location.pathname).toBe('/login');
});

it('logs out back to the login page', async () => {
  let loggedOut = false;
  const sessionClient: MonitorClient = {
    ...client,
    me: vi.fn().mockImplementation(async () =>
      loggedOut
        ? {
            kind: 'error',
            error: {
              kind: 'http',
              status: 401,
              message: 'The credentials are invalid.',
            } as never,
          }
        : {
            kind: 'success',
            data: { id, username: 'operator1', role: 'operator' },
          },
    ),
    logout: vi.fn().mockImplementation(async () => {
      loggedOut = true;
      return { kind: 'success', data: null };
    }),
  };
  window.history.replaceState(null, '', '/monitors');
  render(<App client={sessionClient} />);
  await screen.findByRole('heading', { name: 'Monitors' });
  await userEvent.click(screen.getByRole('button', { name: 'Log out' }));
  expect(
    await screen.findByRole('heading', { name: 'Log in' }),
  ).toBeInTheDocument();
  expect(window.location.pathname).toBe('/login');
  expect(sessionClient.logout).toHaveBeenCalled();
});

it('shows the Users console entry and page to admins only', async () => {
  const adminClient: MonitorClient = {
    ...client,
    me: vi.fn().mockResolvedValue({
      kind: 'success',
      data: { id, username: 'admin1', role: 'admin' },
    }),
  };
  window.history.replaceState(null, '', '/users');
  render(<App client={adminClient} />);
  expect(
    await screen.findByRole('heading', { name: 'Users' }),
  ).toBeInTheDocument();
  expect(screen.getByRole('link', { name: 'Users' })).toHaveAttribute(
    'aria-current',
    'page',
  );
  expect(
    await screen.findByRole('region', { name: 'Operator users' }),
  ).toBeInTheDocument();
});

it('hides creation controls from the viewer role', async () => {
  const viewerClient: MonitorClient = {
    ...client,
    me: vi.fn().mockResolvedValue({
      kind: 'success',
      data: { id, username: 'viewer1', role: 'viewer' },
    }),
  };
  window.history.replaceState(null, '', '/monitors');
  render(<App client={viewerClient} />);
  expect(
    await screen.findByRole('heading', { name: 'Monitors' }),
  ).toBeInTheDocument();
  expect(screen.queryByLabelText('Target URL')).toBeNull();
  expect(screen.getByText(/viewer role is read-only/)).toBeInTheDocument();
  expect(screen.getByTestId('session-username')).toHaveTextContent('viewer1');
});

it('hides the Users entry and forbids the page for non-admins', async () => {
  const viewerClient: MonitorClient = {
    ...client,
    me: vi.fn().mockResolvedValue({
      kind: 'success',
      data: { id, username: 'viewer1', role: 'viewer' },
    }),
  };
  window.history.replaceState(null, '', '/users');
  render(<App client={viewerClient} />);
  expect(
    await screen.findByRole('heading', { name: 'Users' }),
  ).toBeInTheDocument();
  expect(
    screen.getByText('The admin role is required to manage users.'),
  ).toBeInTheDocument();
  expect(screen.queryByRole('link', { name: 'Users' })).toBeNull();
  expect(viewerClient.listUsers).not.toHaveBeenCalled();
});
