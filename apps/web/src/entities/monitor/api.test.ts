import { describe, expect, it, vi } from 'vitest';
import { createMonitorClient } from './api';
const monitor = {
  id: 'aa29443e-c597-4e7b-9202-a4762e0e04c0',
  targetUrl: 'http://example.com/',
  createdAt: '2026-10-02T12:00:00Z',
};
const signal = () => new AbortController().signal;
describe('Monitor client', () => {
  it('bounds a lost scheduling write at12s without retrying', async () => {
    vi.useFakeTimers();
    try {
      const fetcher = vi
        .fn<typeof fetch>()
        .mockImplementation(() => new Promise(() => {}));
      const outcome = createMonitorClient(fetcher).setScheduling(
        monitor.id,
        'paused',
        signal(),
      );
      await vi.advanceTimersByTimeAsync(12000);
      expect(await outcome).toMatchObject({ kind: 'uncertain' });
      expect(fetcher.mock.calls[0][1]?.signal?.aborted).toBe(true);
      expect(fetcher).toHaveBeenCalledOnce();
    } finally {
      vi.useRealTimers();
    }
  });
  it('reads scheduling and confirms only an explicit requested state', async () => {
    const fetcher = vi
      .fn<typeof fetch>()
      .mockResolvedValueOnce(Response.json({ state: 'active' }))
      .mockResolvedValueOnce(Response.json({ state: 'paused' }));
    const client = createMonitorClient(fetcher);
    expect(await client.getScheduling(monitor.id, signal())).toEqual({
      kind: 'success',
      data: { state: 'active' },
    });
    expect(await client.setScheduling(monitor.id, 'paused', signal())).toEqual({
      kind: 'confirmed',
      data: { state: 'paused' },
    });
    expect(fetcher).toHaveBeenLastCalledWith(
      '/api/monitors/' + monitor.id + '/scheduling',
      expect.objectContaining({
        method: 'PUT',
        body: '{"state":"paused"}',
        headers: { 'Content-Type': 'application/json' },
        cache: 'no-store',
        credentials: 'same-origin',
        redirect: 'error',
      }),
    );
    expect(fetcher).toHaveBeenCalledTimes(2);
  });
  it.each([200, 201, 202, 204, 500, 502, 504])(
    'does not confirm scheduling status %d with a mismatched or empty body',
    async (status) => {
      const fetcher = vi
        .fn<typeof fetch>()
        .mockResolvedValue(
          status === 204
            ? new Response(null, { status })
            : Response.json({ state: 'active' }, { status }),
        );
      expect(
        await createMonitorClient(fetcher).setScheduling(
          monitor.id,
          'paused',
          signal(),
        ),
      ).toMatchObject({ kind: 'uncertain' });
      expect(fetcher).toHaveBeenCalledOnce();
    },
  );
  it.each([400, 404, 413, 415])(
    'requires reread after a known scheduling rejection %d',
    async (status) => {
      const fetcher = vi
        .fn<typeof fetch>()
        .mockResolvedValue(
          Response.json({ title: 'secret details', status }, { status }),
        );
      const outcome = await createMonitorClient(fetcher).setScheduling(
        monitor.id,
        'paused',
        signal(),
      );
      expect(outcome).toMatchObject({ kind: 'rejected', error: { status } });
      expect(JSON.stringify(outcome)).not.toContain('secret');
      expect(fetcher).toHaveBeenCalledOnce();
    },
  );
  it.each([
    () => Promise.reject(Error('secret')),
    () => Promise.resolve(Response.json({ state: 'paused', extra: 1 })),
    () => Promise.resolve(new Response('broken', { status: 200 })),
  ])('never retries an uncertain scheduling write', async (response) => {
    const fetcher = vi.fn<typeof fetch>().mockImplementation(response);
    expect(
      await createMonitorClient(fetcher).setScheduling(
        monitor.id,
        'paused',
        signal(),
      ),
    ).toMatchObject({ kind: 'uncertain' });
    expect(fetcher).toHaveBeenCalledOnce();
  });
  it.each([
    'http://[fe80::1%25eth0]/',
    'http://example.com:65536/',
    'http://127.0.0.999/',
  ])('reads a page containing Go-accepted target %s', async (targetUrl) => {
    const item = { ...monitor, targetUrl };
    const fetcher = vi
      .fn<typeof fetch>()
      .mockResolvedValue(
        Response.json({ items: [item], nextCursor: 'A'.repeat(88) }),
      );
    expect(
      await createMonitorClient(fetcher).listMonitors(
        { limit: 20, cursor: null },
        signal(),
      ),
    ).toEqual({
      kind: 'success',
      data: { items: [item], nextCursor: 'A'.repeat(88) },
    });
  });
  it('bounds inventory requests with the existing12s cancellation', async () => {
    vi.useFakeTimers();
    try {
      const fetcher = vi
        .fn<typeof fetch>()
        .mockImplementation(() => new Promise(() => {}));
      const result = createMonitorClient(fetcher).listMonitors(
        { limit: 20, cursor: null },
        signal(),
      );
      await vi.advanceTimersByTimeAsync(12000);
      expect(await result).toMatchObject({
        kind: 'error',
        error: { kind: 'transport' },
      });
      expect(fetcher.mock.calls[0][1]?.signal?.aborted).toBe(true);
      expect(fetcher).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });
  it('reads inventory through a canonical bounded query without credentials', async () => {
    const fetcher = vi
      .fn<typeof fetch>()
      .mockResolvedValue(Response.json({ items: [monitor], nextCursor: null }));
    expect(
      await createMonitorClient(fetcher).listMonitors(
        { limit: 20, cursor: null },
        signal(),
      ),
    ).toEqual({
      kind: 'success',
      data: { items: [monitor], nextCursor: null },
    });
    expect(fetcher).toHaveBeenCalledWith(
      '/api/monitors?limit=20',
      expect.objectContaining({
        method: 'GET',
        cache: 'no-store',
        credentials: 'same-origin',
        redirect: 'error',
      }),
    );
    const cursor = 'A'.repeat(88);
    await createMonitorClient(fetcher).listMonitors(
      { limit: 20, cursor },
      signal(),
    );
    expect(fetcher).toHaveBeenLastCalledWith(
      '/api/monitors?limit=20&cursor=' + cursor,
      expect.anything(),
    );
  });
  it('reads open incidents through the global collection path', async () => {
    const openIncident = {
      incidentId: '018f22d3-1d6a-7cc0-a37b-46fc3faff001',
      monitorId: monitor.id,
      openedAt: '2026-11-01T12:00:00.123456Z',
      openingReason: 'unexpected_http_status',
    };
    const fetcher = vi
      .fn<typeof fetch>()
      .mockResolvedValue(
        Response.json({ items: [openIncident], nextCursor: null }),
      );
    expect(
      await createMonitorClient(fetcher).listOpenIncidents(null, signal()),
    ).toEqual({
      kind: 'success',
      data: { items: [openIncident], nextCursor: null },
    });
    expect(fetcher).toHaveBeenCalledWith(
      '/api/incidents',
      expect.objectContaining({ method: 'GET', credentials: 'same-origin' }),
    );
    const cursor = 'A'.repeat(88);
    await createMonitorClient(fetcher).listOpenIncidents(cursor, signal());
    expect(fetcher).toHaveBeenLastCalledWith(
      '/api/incidents?cursor=' + cursor,
      expect.anything(),
    );
  });
  it('reads system status without credentials in the browser', async () => {
    const status = {
      status: 'ready',
      apiVersion: '0.1.0',
      schemaCompatibility: 'compatible',
    };
    const fetcher = vi
      .fn<typeof fetch>()
      .mockResolvedValue(Response.json(status));
    expect(
      await createMonitorClient(fetcher).getSystemStatus(signal()),
    ).toEqual({ kind: 'success', data: status });
    expect(fetcher).toHaveBeenCalledWith(
      '/api/system/status',
      expect.objectContaining({
        method: 'GET',
        credentials: 'same-origin',
        redirect: 'error',
      }),
    );
  });
  it('reads and creates admin users with safe problem details', async () => {
    const admin = {
      id: '018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2',
      username: 'admin1',
      role: 'admin',
      disabled: false,
      createdAt: '2026-11-01T12:00:00.123456Z',
    };
    const fetcher = vi
      .fn<typeof fetch>()
      .mockResolvedValueOnce(Response.json({ items: [admin] }))
      .mockResolvedValueOnce(Response.json(admin, { status: 201 }))
      .mockResolvedValueOnce(
        Response.json(
          {
            type: 'about:blank',
            title: 'Conflict',
            status: 409,
            detail: 'The username is already taken.',
          },
          { status: 409 },
        ),
      );
    const api = createMonitorClient(fetcher);
    expect(await api.listUsers(signal())).toEqual({
      kind: 'success',
      data: { items: [admin] },
    });
    expect(fetcher).toHaveBeenCalledWith(
      '/api/admin/users',
      expect.objectContaining({ method: 'GET' }),
    );
    expect(
      await api.createUser(
        { username: 'admin1', password: 'whatever-password', role: 'viewer' },
        signal(),
      ),
    ).toEqual({ kind: 'success', data: admin });
    expect(
      await api.createUser(
        { username: 'admin1', password: 'whatever-password', role: 'viewer' },
        signal(),
      ),
    ).toMatchObject({
      kind: 'error',
      error: { status: 409, message: 'The username is already taken.' },
    });
  });
  it('logs out with a JSON POST and maps 204 to success', async () => {
    const fetcher = vi
      .fn<typeof fetch>()
      .mockResolvedValue(new Response(null, { status: 204 }));
    expect(await createMonitorClient(fetcher).logout(signal())).toEqual({
      kind: 'success',
      data: null,
    });
    expect(fetcher).toHaveBeenCalledWith(
      '/api/auth/logout',
      expect.objectContaining({
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
      }),
    );
  });
  it('rejects malformed system status payloads', async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(
      Response.json({
        status: 'ready',
        apiVersion: '0.1.0',
        schemaCompatibility: 'compatible',
        databaseUrl: 'postgres://secret',
      }),
    );
    expect(
      await createMonitorClient(fetcher).getSystemStatus(signal()),
    ).toMatchObject({ kind: 'error', error: { kind: 'invalid_response' } });
  });
  it('rejects malformed open incident pages', async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(
      Response.json({
        items: [
          {
            incidentId: '018f22d3-1d6a-7cc0-a37b-46fc3faff001',
            monitorId: monitor.id,
            openedAt: '2026-11-01T12:00:00.123456Z',
            openingReason: 'unexpected_http_status',
            resolvedAt: '2026-11-01T12:05:00Z',
          },
        ],
        nextCursor: null,
      }),
    );
    expect(
      await createMonitorClient(fetcher).listOpenIncidents(null, signal()),
    ).toMatchObject({ kind: 'error', error: { kind: 'invalid_response' } });
  });
  it('rejects invalid inventory caller input before fetch', async () => {
    const fetcher = vi.fn<typeof fetch>();
    for (const input of [
      { limit: 0, cursor: null },
      { limit: 51, cursor: null },
      { limit: 1.5, cursor: null },
      { limit: 20, cursor: 'invalid' },
    ])
      expect(
        (await createMonitorClient(fetcher).listMonitors(input, signal())).kind,
      ).toBe('error');
    expect(fetcher).not.toHaveBeenCalled();
  });
  it('rejects inventory204 and arbitrary error details', async () => {
    const fetcher = vi
      .fn<typeof fetch>()
      .mockResolvedValueOnce(new Response(null, { status: 204 }))
      .mockResolvedValueOnce(
        Response.json({ detail: 'secret' }, { status: 500 }),
      );
    const api = createMonitorClient(fetcher);
    expect(
      (await api.listMonitors({ limit: 20, cursor: null }, signal())).kind,
    ).toBe('error');
    expect(
      JSON.stringify(
        await api.listMonitors({ limit: 20, cursor: null }, signal()),
      ),
    ).not.toContain('secret');
  });
  it('shows fixed copy for the approved oversized500', async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(
      Response.json(
        {
          type: 'about:blank',
          title: 'Internal Server Error',
          status: 500,
          detail: 'A registered monitor exceeds the inventory response limit.',
        },
        { status: 500 },
      ),
    );
    expect(
      await createMonitorClient(fetcher).listMonitors(
        { limit: 20, cursor: null },
        signal(),
      ),
    ).toMatchObject({
      kind: 'error',
      error: {
        status: 500,
        message: 'A registered monitor exceeds the inventory response limit.',
      },
    });
  });
  it('rejects200 JSON null as malformed raw result', async () => {
    const fetcher = vi
      .fn<typeof fetch>()
      .mockResolvedValue(Response.json(null));
    expect(
      (await createMonitorClient(fetcher).getLatestResult(monitor.id, signal()))
        .kind,
    ).toBe('error');
  });
  it('creates from a validated201 response exactly once', async () => {
    const fetcher = vi
      .fn<typeof fetch>()
      .mockResolvedValue(Response.json(monitor, { status: 201 }));
    expect(
      await createMonitorClient(fetcher).createMonitor(
        monitor.targetUrl,
        signal(),
      ),
    ).toEqual({ kind: 'created', monitor });
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect(fetcher).toHaveBeenCalledWith(
      '/api/monitors',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ targetUrl: monitor.targetUrl }),
      }),
    );
  });
  it.each([400, 403, 405, 413, 415, 422])(
    'rejects definitive input/access response %i',
    async (status) => {
      const fetcher = vi
        .fn<typeof fetch>()
        .mockResolvedValue(
          Response.json({ detail: 'secret database message' }, { status }),
        );
      const result = await createMonitorClient(fetcher).createMonitor(
        monitor.targetUrl,
        signal(),
      );
      expect(result.kind).toBe('rejected');
      expect(JSON.stringify(result)).not.toContain('secret');
    },
  );
  it.each([500, 502, 504, 429, 200])(
    'treats unconfirmed response %i as uncertain without retry',
    async (status) => {
      const fetcher = vi
        .fn<typeof fetch>()
        .mockResolvedValue(Response.json({ detail: 'secret' }, { status }));
      const result = await createMonitorClient(fetcher).createMonitor(
        monitor.targetUrl,
        signal(),
      );
      expect(result).toEqual({
        kind: 'uncertain',
        message: expect.stringContaining('may have been created'),
      });
      expect(fetcher).toHaveBeenCalledTimes(1);
    },
  );
  it('treats invalid201 and disconnected creation as uncertain', async () => {
    for (const fetcher of [
      vi
        .fn<typeof fetch>()
        .mockResolvedValue(Response.json({}, { status: 201 })),
      vi.fn<typeof fetch>().mockRejectedValue(new Error('internal hostname')),
    ]) {
      const result = await createMonitorClient(fetcher).createMonitor(
        monitor.targetUrl,
        signal(),
      );
      expect(result.kind).toBe('uncertain');
      expect(JSON.stringify(result)).not.toContain('internal hostname');
    }
  });
  it('represents204 as empty only for latest result', async () => {
    const fetcher = vi
      .fn<typeof fetch>()
      .mockImplementation(async () => new Response(null, { status: 204 }));
    const client = createMonitorClient(fetcher);
    expect(await client.getLatestResult(monitor.id, signal())).toEqual({
      kind: 'success',
      data: null,
    });
    expect((await client.getMonitor(monitor.id, signal())).kind).toBe('error');
    expect((await client.getAvailability(monitor.id, signal())).kind).toBe(
      'error',
    );
  });
  it('retains read error status and hides server details', async () => {
    const fetcher = vi
      .fn<typeof fetch>()
      .mockResolvedValue(Response.json({ detail: 'secret' }, { status: 404 }));
    expect(
      await createMonitorClient(fetcher).getMonitor(monitor.id, signal()),
    ).toEqual({
      kind: 'error',
      error: { kind: 'http', status: 404, message: expect.any(String) },
    });
  });
  it('reads independent availability and raw result without joining IDs', async () => {
    const assessment = {
      status: 'unknown',
      reason: 'no_result',
      evaluatedAt: '2026-10-02T12:00:00Z',
    };
    const fetcher = vi
      .fn<typeof fetch>()
      .mockResolvedValue(Response.json(assessment));
    expect(
      await createMonitorClient(fetcher).getAvailability(monitor.id, signal()),
    ).toEqual({ kind: 'success', data: assessment });
    expect(fetcher).toHaveBeenCalledWith(
      '/api/monitors/' + monitor.id + '/availability',
      expect.any(Object),
    );
  });
  it('maps delete 204 and known 404 to deleted without retrying', async () => {
    const fetcher = vi
      .fn<typeof fetch>()
      .mockResolvedValueOnce(new Response(null, { status: 204 }))
      .mockResolvedValueOnce(
        Response.json({ title: 'Not Found', status: 404 }, { status: 404 }),
      );
    const client = createMonitorClient(fetcher);
    expect(await client.deleteMonitor(monitor.id, signal())).toEqual({
      kind: 'deleted',
    });
    expect(await client.deleteMonitor(monitor.id, signal())).toEqual({
      kind: 'deleted',
    });
    expect(fetcher).toHaveBeenCalledTimes(2);
    expect(fetcher).toHaveBeenLastCalledWith(
      '/api/monitors/' + monitor.id,
      expect.objectContaining({
        method: 'DELETE',
        cache: 'no-store',
        credentials: 'same-origin',
        redirect: 'error',
      }),
    );
  });
  it.each([200, 400, 405, 500, 502])(
    'treats delete status %d as uncertain',
    async (status) => {
      const fetcher = vi
        .fn<typeof fetch>()
        .mockResolvedValueOnce(
          status === 200
            ? new Response(null, { status })
            : Response.json({}, { status }),
        );
      expect(
        await createMonitorClient(fetcher).deleteMonitor(monitor.id, signal()),
      ).toMatchObject({ kind: 'uncertain' });
      expect(fetcher).toHaveBeenCalledTimes(1);
    },
  );
  it('treats a lost delete connection as uncertain without retry', async () => {
    const fetcher = vi
      .fn<typeof fetch>()
      .mockRejectedValueOnce(new Error('connection lost'));
    expect(
      await createMonitorClient(fetcher).deleteMonitor(monitor.id, signal()),
    ).toMatchObject({ kind: 'uncertain' });
    expect(fetcher).toHaveBeenCalledTimes(1);
  });
  it('edits the monitor target with one PATCH request', async () => {
    const edited = {
      id: monitor.id,
      targetUrl: 'https://example.com/edited',
      createdAt: monitor.createdAt,
    };
    const fetcher = vi
      .fn<typeof fetch>()
      .mockResolvedValueOnce(Response.json(edited));
    const outcome = await createMonitorClient(fetcher).editTarget(
      monitor.id,
      'https://example.com/edited',
      signal(),
    );
    expect(outcome).toEqual({ kind: 'edited', data: edited });
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect(fetcher).toHaveBeenCalledWith(
      '/api/monitors/' + monitor.id,
      expect.objectContaining({
        method: 'PATCH',
        body: JSON.stringify({ targetUrl: 'https://example.com/edited' }),
        headers: { 'Content-Type': 'application/json' },
        cache: 'no-store',
        credentials: 'same-origin',
        redirect: 'error',
      }),
    );
  });
  it('maps edit rejections without retrying', async () => {
    for (const status of [400, 404, 413, 415, 422]) {
      const fetcher = vi
        .fn<typeof fetch>()
        .mockResolvedValue(Response.json({}, { status }));
      expect(
        await createMonitorClient(fetcher).editTarget(
          monitor.id,
          'https://example.com/edited',
          signal(),
        ),
      ).toEqual({
        kind: 'rejected',
        error: {
          kind: 'http',
          status,
          message:
            'The target edit was rejected. Refresh the monitor before another change.',
        },
      });
      expect(fetcher).toHaveBeenCalledTimes(1);
    }
  });
  it('treats invalid edit responses and lost connections as uncertain without retry', async () => {
    const fetcher = vi
      .fn<typeof fetch>()
      .mockResolvedValueOnce(Response.json({ unexpected: true }))
      .mockResolvedValueOnce(Response.json({}, { status: 500 }))
      .mockRejectedValueOnce(new Error('connection lost'));
    const client = createMonitorClient(fetcher);
    for (let index = 0; index < 3; index++) {
      expect(
        await client.editTarget(
          monitor.id,
          'https://example.com/edited',
          signal(),
        ),
      ).toMatchObject({ kind: 'uncertain' });
    }
    expect(fetcher).toHaveBeenCalledTimes(3);
  });
  it('reads durable incidents with exact cursor bytes and maps failures', async () => {
    const page = {
      items: [
        {
          incidentId: '018f22d3-1d6a-7cc0-a37b-46fc3faff001',
          openedAt: '2026-11-01T12:00:00.123456Z',
          openingReason: 'unexpected_http_status',
          openedByCheckId: '7d9b2eb0-52bb-4dd7-8934-c5ce30d5c675',
        },
      ],
      nextCursor: null,
    };
    const cursor = 'C'.repeat(88);
    const fetcher = vi
      .fn<typeof fetch>()
      .mockResolvedValueOnce(Response.json(page))
      .mockResolvedValueOnce(Response.json(page))
      .mockResolvedValueOnce(
        Response.json({ title: 'Not Found' }, { status: 404 }),
      )
      .mockResolvedValueOnce(Response.json({ unexpected: true }));
    const client = createMonitorClient(fetcher);
    expect(await client.getIncidents(monitor.id, null, signal())).toEqual({
      kind: 'success',
      data: page,
    });
    expect(fetcher).toHaveBeenNthCalledWith(
      1,
      '/api/monitors/' + monitor.id + '/incidents',
      expect.any(Object),
    );
    expect(await client.getIncidents(monitor.id, cursor, signal())).toEqual({
      kind: 'success',
      data: page,
    });
    expect(fetcher).toHaveBeenNthCalledWith(
      2,
      '/api/monitors/' + monitor.id + '/incidents?cursor=' + cursor,
      expect.any(Object),
    );
    expect(await client.getIncidents(monitor.id, null, signal())).toMatchObject(
      {
        kind: 'error',
        error: { kind: 'http', status: 404 },
      },
    );
    expect(await client.getIncidents(monitor.id, null, signal())).toMatchObject(
      {
        kind: 'error',
        error: { kind: 'invalid_response' },
      },
    );
    expect(fetcher).toHaveBeenCalledTimes(4);
  });
});
