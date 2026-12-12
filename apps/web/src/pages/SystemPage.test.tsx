import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { expect, it, vi } from 'vitest';
import type { MonitorClient } from '../entities/monitor';
import { SystemPage } from './SystemPage';

function client(status: {
  status: 'ready' | 'not_ready';
  apiVersion: string;
  schemaCompatibility: 'compatible' | 'incompatible';
}): MonitorClient {
  return {
    login: vi.fn(),
    logout: vi.fn(),
    me: vi.fn(),
    listUsers: vi.fn(),
    createUser: vi.fn(),
    setUserRole: vi.fn(),
    setUserDisabled: vi.fn(),
    deleteUser: vi.fn(),
    getSystemStatus: vi.fn().mockResolvedValue({
      kind: 'success',
      data: status,
    }),
  } as unknown as MonitorClient;
}

it('renders the ready deployment snapshot', async () => {
  const api = client({
    status: 'ready',
    apiVersion: '0.1.0',
    schemaCompatibility: 'compatible',
  });
  render(<SystemPage client={api} />);
  expect(screen.getByRole('heading', { name: 'System' })).toBeInTheDocument();
  expect(await screen.findByTestId('system-status-value')).toHaveTextContent(
    'Ready',
  );
  expect(screen.getByTestId('system-api-version')).toHaveTextContent('0.1.0');
  expect(screen.getByTestId('system-schema-compatibility')).toHaveTextContent(
    'Compatible',
  );
  expect(api.getSystemStatus).toHaveBeenCalledWith(expect.any(AbortSignal));
});

it('renders not_ready as data, not as an error', async () => {
  render(
    <SystemPage
      client={client({
        status: 'not_ready',
        apiVersion: '0.1.0',
        schemaCompatibility: 'incompatible',
      })}
    />,
  );
  expect(await screen.findByTestId('system-status-value')).toHaveTextContent(
    'Not ready',
  );
  expect(screen.getByTestId('system-schema-compatibility')).toHaveTextContent(
    'Incompatible',
  );
  expect(screen.queryByRole('alert')).toBeNull();
});

it('refreshes only on explicit request', async () => {
  const api = client({
    status: 'ready',
    apiVersion: '0.1.0',
    schemaCompatibility: 'compatible',
  });
  render(<SystemPage client={api} />);
  await screen.findByTestId('system-status-value');
  await userEvent.click(
    screen.getByRole('button', { name: 'Refresh system status' }),
  );
  await waitFor(() => expect(api.getSystemStatus).toHaveBeenCalledTimes(2));
});

it('shows a read error without a snapshot', async () => {
  const api = client({
    status: 'ready',
    apiVersion: '0.1.0',
    schemaCompatibility: 'compatible',
  });
  api.getSystemStatus = vi.fn().mockResolvedValue({
    kind: 'error',
    error: { kind: 'http', status: 500, message: 'The read request failed.' },
  });
  render(<SystemPage client={api} />);
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'The read request failed.',
  );
  expect(screen.queryByTestId('system-status-value')).toBeNull();
});
