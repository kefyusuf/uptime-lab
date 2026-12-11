import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { expect, it, vi } from 'vitest';
import type { MonitorClient } from '../entities/monitor';
import { GlobalIncidentsPage } from './GlobalIncidentsPage';

const monitorId = 'aa29443e-c597-4e7b-9202-a4762e0e04c0';
const firstCursor = 'A'.repeat(88);

function client(page: {
  items: unknown[];
  nextCursor: string | null;
}): MonitorClient {
  return {
    getHistory: vi.fn(),
    getIncidents: vi.fn(),
    login: vi.fn(),
    logout: vi.fn(),
    me: vi.fn(),
    listUsers: vi.fn(),
    createUser: vi.fn(),
    setUserRole: vi.fn(),
    setUserDisabled: vi.fn(),
    deleteUser: vi.fn(),
    getSystemStatus: vi.fn(),
    listOpenIncidents: vi.fn().mockResolvedValue({
      kind: 'success',
      data: page,
    }),
    getScheduling: vi.fn(),
    setScheduling: vi.fn(),
    deleteMonitor: vi.fn(),
    createMonitor: vi.fn(),
    listMonitors: vi.fn(),
    getMonitor: vi.fn(),
    getAvailability: vi.fn(),
    getLatestResult: vi.fn(),
    editTarget: vi.fn(),
  } as unknown as MonitorClient;
}

const openIncident = {
  incidentId: '018f22d3-1d6a-7cc0-a37b-46fc3faff001',
  monitorId,
  openedAt: '2026-11-01T12:00:00.123456Z',
  openingReason: 'unexpected_http_status' as const,
};

it('lists open incidents and navigates to the owning monitor', async () => {
  const api = client({ items: [openIncident], nextCursor: null });
  const onNavigate = vi.fn();
  render(<GlobalIncidentsPage client={api} onNavigate={onNavigate} />);

  expect(
    screen.getByRole('heading', { name: 'Incidents' }),
  ).toBeInTheDocument();
  expect(await screen.findByTestId('open-incident-entry')).toBeInTheDocument();
  expect(screen.getByTestId('open-incident-reason')).toHaveTextContent(
    'Unexpected HTTP status',
  );
  expect(screen.getByTestId('open-incident-badge')).toHaveTextContent('Open');
  const link = screen.getByRole('link', { name: 'Open monitor' });
  expect(link).toHaveAttribute('href', '/monitors/' + monitorId);
  await userEvent.click(link);
  expect(onNavigate).toHaveBeenCalledWith('/monitors/' + monitorId);
  expect(api.listOpenIncidents).toHaveBeenCalledWith(
    null,
    expect.any(AbortSignal),
  );
});

it('shows the empty state when nothing is open', async () => {
  render(
    <GlobalIncidentsPage
      client={client({ items: [], nextCursor: null })}
      onNavigate={vi.fn()}
    />,
  );
  expect(await screen.findByText('No open incidents.')).toBeInTheDocument();
});

it('traverses to the next open incident page', async () => {
  const second = {
    ...openIncident,
    incidentId: '018f22d3-1d6a-7cc0-a37b-46fc3faff002',
    openedAt: '2026-11-01T11:00:00.000000Z',
  };
  const api = client({ items: [openIncident], nextCursor: firstCursor });
  api.listOpenIncidents = vi
    .fn()
    .mockResolvedValueOnce({
      kind: 'success',
      data: { items: [openIncident], nextCursor: firstCursor },
    })
    .mockResolvedValueOnce({
      kind: 'success',
      data: { items: [second], nextCursor: null },
    });
  render(<GlobalIncidentsPage client={api} onNavigate={vi.fn()} />);
  await screen.findByTestId('open-incident-entry');
  await userEvent.click(
    screen.getByRole('button', { name: 'Next open incident page' }),
  );
  await waitFor(() =>
    expect(screen.getByTestId('open-incident-entry')).toHaveAttribute(
      'data-incident-id',
      '018f22d3-1d6a-7cc0-a37b-46fc3faff002',
    ),
  );
  expect(api.listOpenIncidents).toHaveBeenLastCalledWith(
    firstCursor,
    expect.any(AbortSignal),
  );
});

it('shows a read error without listing entries', async () => {
  const api = client({ items: [], nextCursor: null });
  api.listOpenIncidents = vi.fn().mockResolvedValue({
    kind: 'error',
    error: {
      kind: 'http',
      status: 500,
      message: 'The open incident read failed.',
    },
  });
  render(<GlobalIncidentsPage client={api} onNavigate={vi.fn()} />);
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'The open incident read failed.',
  );
  expect(screen.queryByTestId('open-incident-entry')).toBeNull();
});
