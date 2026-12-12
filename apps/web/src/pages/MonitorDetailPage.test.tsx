import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { expect, it, vi } from 'vitest';
import type { MonitorClient } from '../entities/monitor';
import { MonitorDetailPage } from './MonitorDetailPage';
const id = 'aa29443e-c597-4e7b-9202-a4762e0e04c0',
  other = 'bb29443e-c597-4e7b-9202-a4762e0e04c0';
const evaluatedAt = '2026-10-02T12:00:00.123456789Z';
function client(): MonitorClient {
  return {
    getHistory: vi.fn().mockResolvedValue({
      kind: 'success',
      data: { items: [], nextCursor: null },
    }),
    login: vi.fn(),
    logout: vi.fn(),
    me: vi.fn(),
    listUsers: vi.fn(),
    createUser: vi.fn(),
    setUserRole: vi.fn(),
    setUserDisabled: vi.fn(),
    deleteUser: vi.fn(),
    getSystemStatus: vi.fn(),
    listOpenIncidents: vi.fn(),
    getIncidents: vi.fn().mockResolvedValue({
      kind: 'success',
      data: {
        items: [
          {
            incidentId: '018f22d3-1d6a-7cc0-a37b-46fc3faff001',
            openedAt: evaluatedAt,
            openingReason: 'unexpected_http_status',
          },
        ],
        nextCursor: null,
      },
    }),
    getScheduling: vi
      .fn()
      .mockResolvedValue({ kind: 'success', data: { state: 'active' } }),
    setScheduling: vi
      .fn()
      .mockResolvedValue({ kind: 'confirmed', data: { state: 'paused' } }),
    deleteMonitor: vi.fn().mockResolvedValue({ kind: 'deleted' }),
    createMonitor: vi.fn(),
    listMonitors: vi.fn().mockResolvedValue({
      kind: 'success',
      data: { items: [], nextCursor: null },
    }),
    getMonitor: vi.fn().mockResolvedValue({
      kind: 'success',
      data: {
        id,
        targetUrl: 'http://example.com/<script>unsafe</script>',
        createdAt: evaluatedAt,
      },
    }),
    getAvailability: vi.fn().mockResolvedValue({
      kind: 'success',
      data: {
        status: 'available',
        reason: 'successful_response',
        evaluatedAt,
        evidence: { checkId: id, completedAt: evaluatedAt },
      },
    }),
    getLatestResult: vi.fn().mockResolvedValue({
      kind: 'success',
      data: {
        checkId: other,
        completedAt: evaluatedAt,
        resultKind: 'http_response',
        httpStatus: 200,
        durationMs: 0,
      },
    }),
    editTarget: vi.fn().mockResolvedValue({
      kind: 'edited',
      data: {
        id,
        targetUrl: 'https://example.com/edited',
        createdAt: evaluatedAt,
      },
    }),
  };
}
it('starts scheduling only after a known monitor and keeps evidence refresh independent', async () => {
  const api = client();
  let resolve!: (value: unknown) => void;
  api.getMonitor = vi.fn().mockReturnValue(
    new Promise((done) => {
      resolve = done;
    }),
  );
  render(<MonitorDetailPage id={id} client={api} onDeleted={() => {}} />);
  expect(api.getScheduling).not.toHaveBeenCalled();
  await act(async () =>
    resolve({
      kind: 'success',
      data: { id, targetUrl: 'https://example.com', createdAt: evaluatedAt },
    }),
  );
  await screen.findByRole('region', { name: 'Monitor scheduling' });
  expect(api.getScheduling).toHaveBeenCalledOnce();
  await userEvent.click(screen.getByRole('button', { name: 'Pause' }));
  expect(api.getAvailability).toHaveBeenCalledOnce();
  expect(api.getLatestResult).toHaveBeenCalledOnce();
});
it('keeps scheduling write alive while evidence is refreshed', async () => {
  const api = client();
  let finish!: (value: unknown) => void;
  api.setScheduling = vi.fn().mockReturnValue(
    new Promise((done) => {
      finish = done;
    }),
  );
  render(<MonitorDetailPage id={id} client={api} onDeleted={() => {}} />);
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Pause' })).toBeEnabled(),
  );
  await userEvent.click(screen.getByRole('button', { name: 'Pause' }));
  const signal = vi.mocked(api.setScheduling).mock.calls[0][2];
  await userEvent.click(
    screen.getByRole('button', { name: 'Refresh monitor' }),
  );
  await waitFor(() => expect(api.getAvailability).toHaveBeenCalledTimes(2));
  expect(signal.aborted).toBe(false);
  expect(api.getScheduling).toHaveBeenCalledOnce();
  await act(async () =>
    finish({ kind: 'confirmed', data: { state: 'paused' } }),
  );
  expect(screen.getByRole('button', { name: 'Resume' })).toBeEnabled();
});
it('shows separately identified snapshots and a plain escaped target; focuses the heading', async () => {
  const api = client();
  const { container } = render(
    <MonitorDetailPage id={id} client={api} onDeleted={() => {}} />,
  );
  expect(screen.getByRole('heading', { name: 'Monitor detail' })).toHaveFocus();
  expect(await screen.findByTestId('availability-check-id')).toHaveTextContent(
    id,
  );
  expect(await screen.findByTestId('raw-check-id')).toHaveTextContent(other);
  expect(
    screen.getByText('http://example.com/<script>unsafe</script>'),
  ).toBeInTheDocument();
  expect(container.querySelector('script')).toBeNull();
  expect(container.querySelector('a[href^="http"]')).toBeNull();
  expect(screen.getByText('Assessment at')).toBeInTheDocument();
  expect(screen.getByText('Snapshot; refresh to reassess')).toBeInTheDocument();
  expect(screen.getByText('Completed at')).toBeInTheDocument();
});
it('distinguishes an empty raw result from the server no_result assessment', async () => {
  const api = client();
  api.getLatestResult = vi
    .fn()
    .mockResolvedValue({ kind: 'success', data: null });
  api.getAvailability = vi.fn().mockResolvedValue({
    kind: 'success',
    data: { status: 'unknown', reason: 'no_result', evaluatedAt },
  });
  render(<MonitorDetailPage id={id} client={api} onDeleted={() => {}} />);
  await waitFor(() =>
    expect(screen.getAllByText('No completed result yet')).toHaveLength(2),
  );
  expect(screen.getByTestId('availability-status')).toHaveTextContent(
    'Unknown',
  );
  expect(screen.queryByTestId('raw-check-id')).toBeNull();
});
it.each([
  [400, 'Invalid Monitor ID.'],
  [404, 'Monitor not found.'],
])(
  'shows a distinct Monitor %i error and omits subordinate cards',
  async (status, message) => {
    const api = client();
    api.getMonitor = vi.fn().mockResolvedValue({
      kind: 'error',
      error: { kind: 'http', status, message: 'untrusted' },
    });
    render(<MonitorDetailPage id={id} client={api} onDeleted={() => {}} />);
    expect(await screen.findByRole('alert')).toHaveTextContent(message);
    expect(api.getAvailability).not.toHaveBeenCalled();
    expect(
      screen.queryByRole('region', { name: 'Current availability' }),
    ).toBeNull();
  },
);
it('a current Monitor404 removes previously successful snapshots after refresh', async () => {
  const api = client();
  render(<MonitorDetailPage id={id} client={api} onDeleted={() => {}} />);
  await screen.findByTestId('availability-status');
  api.getMonitor = vi.fn().mockResolvedValue({
    kind: 'error',
    error: { kind: 'http', status: 404, message: 'gone' },
  });
  await userEvent.click(
    screen.getByRole('button', { name: 'Refresh monitor' }),
  );
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'Monitor not found.',
  );
  expect(screen.queryByTestId('availability-status')).toBeNull();
  expect(screen.queryByTestId('raw-check-id')).toBeNull();
});
it('time passing does not reclassify a snapshot or poll', async () => {
  const api = client();
  render(<MonitorDetailPage id={id} client={api} onDeleted={() => {}} />);
  await screen.findByTestId('availability-status');
  const time = screen.getByText('Assessment time:').closest('time');
  expect(time).toHaveAttribute('datetime', evaluatedAt);
  vi.useFakeTimers();
  try {
    await act(async () => {
      vi.advanceTimersByTime(180000);
    });
    expect(screen.getByTestId('availability-status')).toHaveTextContent(
      'Available',
    );
    expect(time).toHaveAttribute('datetime', evaluatedAt);
    expect(api.getAvailability).toHaveBeenCalledOnce();
  } finally {
    vi.useRealTimers();
  }
});
it('composes the delete control after a known monitor and navigates on confirmation', async () => {
  const api = client();
  api.deleteMonitor = vi.fn().mockResolvedValue({ kind: 'deleted' });
  const onDeleted = vi.fn();
  render(<MonitorDetailPage id={id} client={api} onDeleted={onDeleted} />);
  await screen.findByTestId('monitor-target');
  await userEvent.click(screen.getByRole('tab', { name: 'Settings' }));
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: 'Delete monitor' }),
    ).toBeEnabled(),
  );
  await userEvent.click(screen.getByRole('button', { name: 'Delete monitor' }));
  await userEvent.click(
    screen.getByRole('button', { name: 'Delete permanently' }),
  );
  await waitFor(() => expect(onDeleted).toHaveBeenCalledTimes(1));
});
it('hides the delete control while the monitor is unknown', async () => {
  const api = client();
  api.getMonitor = vi.fn().mockResolvedValue({
    kind: 'error',
    error: { kind: 'http', status: 404, message: 'Monitor not found.' },
  });
  render(<MonitorDetailPage id={id} client={api} onDeleted={() => {}} />);
  await waitFor(() =>
    expect(screen.getByRole('alert')).toHaveTextContent('Monitor not found.'),
  );
  expect(screen.queryByRole('button', { name: 'Delete monitor' })).toBeNull();
});
it('hides the edit control while the monitor is unknown', async () => {
  const api = client();
  api.getMonitor = vi.fn().mockResolvedValue({
    kind: 'error',
    error: { kind: 'http', status: 404, message: 'Monitor not found.' },
  });
  render(<MonitorDetailPage id={id} client={api} onDeleted={() => {}} />);
  await waitFor(() =>
    expect(screen.getByRole('alert')).toHaveTextContent('Monitor not found.'),
  );
  expect(screen.queryByRole('button', { name: 'Edit target' })).toBeNull();
});
it('updates the displayed target through the parent refresh path', async () => {
  const api = client();
  api.getMonitor = vi
    .fn()
    .mockResolvedValueOnce({
      kind: 'success',
      data: {
        id,
        targetUrl: 'http://example.com/<script>unsafe</script>',
        createdAt: evaluatedAt,
      },
    })
    .mockResolvedValueOnce({
      kind: 'success',
      data: {
        id,
        targetUrl: 'https://example.com/edited',
        createdAt: evaluatedAt,
      },
    });
  api.editTarget = vi.fn().mockResolvedValue({
    kind: 'edited',
    data: {
      id,
      targetUrl: 'https://example.com/edited',
      createdAt: evaluatedAt,
    },
  });
  render(<MonitorDetailPage id={id} client={api} onDeleted={() => {}} />);
  await screen.findByTestId('monitor-target');
  expect(screen.getByTestId('monitor-target')).toHaveTextContent(
    'http://example.com/<script>unsafe</script>',
  );
  await userEvent.click(screen.getByRole('button', { name: 'Edit target' }));
  await waitFor(() =>
    expect(screen.getByLabelText('Target URL')).toHaveValue(
      'http://example.com/<script>unsafe</script>',
    ),
  );
  await userEvent.clear(screen.getByLabelText('Target URL'));
  await userEvent.type(
    screen.getByLabelText('Target URL'),
    'https://example.com/edited',
  );
  await userEvent.click(screen.getByRole('button', { name: 'Save target' }));
  await waitFor(() =>
    expect(screen.getByTestId('monitor-target')).toHaveTextContent(
      'https://example.com/edited',
    ),
  );
  expect(api.getMonitor).toHaveBeenCalledTimes(2);
  expect(api.editTarget).toHaveBeenCalledTimes(1);
  expect(api.editTarget).toHaveBeenCalledWith(
    id,
    'https://example.com/edited',
    expect.any(AbortSignal),
  );
});
it('keeps edit independent of scheduling, deletion and history', async () => {
  const api = client();
  render(<MonitorDetailPage id={id} client={api} onDeleted={() => {}} />);
  await screen.findByTestId('monitor-target');
  await userEvent.click(screen.getByRole('button', { name: 'Edit target' }));
  await waitFor(() =>
    expect(screen.getByLabelText('Target URL')).toHaveValue(
      'http://example.com/<script>unsafe</script>',
    ),
  );
  await userEvent.type(screen.getByLabelText('Target URL'), 'x');
  await userEvent.click(screen.getByRole('button', { name: 'Save target' }));
  await waitFor(() =>
    expect(screen.getByText('Target updated.')).toBeInTheDocument(),
  );
  expect(api.getScheduling).toHaveBeenCalledTimes(1);
  expect(api.getHistory).not.toHaveBeenCalled();
  expect(api.deleteMonitor).not.toHaveBeenCalled();
  await userEvent.click(screen.getByRole('tab', { name: 'History' }));
  await waitFor(() => expect(api.getHistory).toHaveBeenCalledTimes(1));
});
it('detailPageShowsIncidentSection', async () => {
  const api = client();
  render(<MonitorDetailPage id={id} client={api} onDeleted={() => {}} />);
  await screen.findByTestId('monitor-target');
  await userEvent.click(screen.getByRole('tab', { name: 'Incidents' }));
  expect(
    await screen.findByRole('region', { name: 'Durable incident history' }),
  ).toBeInTheDocument();
  await waitFor(() =>
    expect(screen.getAllByTestId('incident-entry')).toHaveLength(1),
  );
  expect(api.getIncidents).toHaveBeenCalledTimes(1);
  expect(api.getIncidents).toHaveBeenCalledWith(
    id,
    null,
    expect.any(AbortSignal),
  );
});
it('switches detail sections with tabs and arrow keys', async () => {
  const api = client();
  render(<MonitorDetailPage id={id} client={api} onDeleted={() => {}} />);
  await screen.findByTestId('monitor-target');
  const overview = screen.getByRole('tab', { name: 'Overview' });
  const history = screen.getByRole('tab', { name: 'History' });
  expect(overview).toHaveAttribute('aria-selected', 'true');
  expect(history).toHaveAttribute('aria-selected', 'false');
  expect(screen.getByRole('tabpanel')).toHaveAttribute(
    'id',
    'monitor-panel-overview',
  );

  overview.focus();
  await userEvent.keyboard('{ArrowRight}');
  expect(history).toHaveAttribute('aria-selected', 'true');
  expect(history).toHaveFocus();
  expect(
    await screen.findByRole('region', { name: 'Check-run history' }),
  ).toBeInTheDocument();

  await userEvent.keyboard('{ArrowLeft}');
  expect(overview).toHaveAttribute('aria-selected', 'true');
  expect(overview).toHaveFocus();
  await userEvent.keyboard('{End}');
  expect(screen.getByRole('tab', { name: 'Settings' })).toHaveAttribute(
    'aria-selected',
    'true',
  );
  expect(screen.getByRole('tab', { name: 'Settings' })).toHaveFocus();
});
it('availabilityCardUnchanged', async () => {
  const api = client();
  render(<MonitorDetailPage id={id} client={api} onDeleted={() => {}} />);
  expect(await screen.findByTestId('availability-status')).toHaveTextContent(
    'Available',
  );
  expect(screen.getByTestId('availability-check-id')).toHaveTextContent(id);
  expect(api.getAvailability).toHaveBeenCalledOnce();
});
