import {
  createServer,
  request,
  type Server,
  type IncomingHttpHeaders,
} from 'node:http';
import { once } from 'node:events';
import { connect } from 'node:net';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { loadWebConfig, type WebConfig } from './config.js';
import { createGateway } from './gateway.js';

let upstream: Server, gateway: Server, port: number, config: WebConfig;
let captured: { path?: string; headers: IncomingHttpHeaders; body: string }[];
let status: number,
  body: string,
  responseHeaders: Record<string, string>,
  hang: boolean;
async function listen(server: Server): Promise<number> {
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const address = server.address();
  if (!address || typeof address === 'string') throw Error('address');
  return address.port;
}
function call(
  path: string,
  method = 'GET',
  headers: Record<string, string> | string[] = {},
  payload?: string,
): Promise<{ status: number; headers: IncomingHttpHeaders; body: string }> {
  return new Promise((resolve, reject) => {
    const defaults = { Host: '127.0.0.1:4173' };
    const req = request(
      {
        hostname: '127.0.0.1',
        port,
        path,
        method,
        headers: Array.isArray(headers) ? headers : { ...defaults, ...headers },
      },
      (res) => {
        let body = '';
        res.on('data', (chunk) => {
          body += chunk;
        });
        res.on('end', () =>
          resolve({ status: res.statusCode || 0, headers: res.headers, body }),
        );
      },
    );
    req.on('error', reject);
    req.end(payload);
  });
}
beforeEach(async () => {
  captured = [];
  status = 200;
  body = '{"ok":true}';
  responseHeaders = { 'Content-Type': 'application/json' };
  hang = false;
  upstream = createServer((req, res) => {
    let input = '';
    req.on('data', (chunk) => {
      input += chunk;
    });
    req.on('end', () => {
      captured.push({ path: req.url, headers: req.headers, body: input });
      if (!hang) {
        res.writeHead(status, responseHeaders);
        res.end(body);
      }
    });
  });
  const upstreamPort = await listen(upstream);
  config = {
    ...loadWebConfig({}),
    upstreamOrigin: 'http://127.0.0.1:' + upstreamPort,
    upstreamTimeoutMs: 100,
    requestTimeoutMs: 100,
  };
  gateway = createServer(
    { maxHeaderSize: config.maxHeaderBytes },
    createGateway(config),
  );
  port = await listen(gateway);
});
afterEach(async () => {
  for (const server of [gateway, upstream]) {
    if (server) {
      server.closeAllConnections();
      await new Promise<void>((resolve) => server.close(() => resolve()));
    }
  }
});
describe('actual HTTP gateway', () => {
  it.each([false, true])(
    'bounds scheduling at1024 bytes, streamed=%s',
    async (streamed) => {
      const headers = {
        Origin: 'http://127.0.0.1:4173',
        'Content-Type': 'application/json',
        ...(streamed ? { 'Transfer-Encoding': 'chunked' } : {}),
      };
      for (const size of [1024, 1025]) {
        const payload = '{"state":"paused"}' + ' '.repeat(size - 18);
        const framing = streamed
          ? headers
          : { ...headers, 'Content-Length': String(size) };
        const result = await call(
          '/api/monitors/id/scheduling',
          'PUT',
          framing,
          payload,
        );
        expect(result.status).toBe(size === 1024 ? 200 : 413);
        expect(result.headers['cache-control']).toBe('no-store');
        expect(captured).toHaveLength(1);
      }
      expect(captured[0].body).toHaveLength(1024);
    },
  );
  it.each([
    ['', '', 415],
    ['application/json; charset=latin1', '', 415],
    ['application/json; other=1', '', 415],
    ['application/json', 'gzip', 415],
    ['application/json', 'identity', 415],
  ] as const)(
    'rejects PUT media/encoding %s %s',
    async (media, encoding, want) => {
      const result = await call(
        '/api/monitors/id/scheduling',
        'PUT',
        {
          Origin: 'http://127.0.0.1:4173',
          'Content-Type': media,
          'Content-Encoding': encoding,
        },
        '{}',
      );
      expect(result.status).toBe(want);
      expect(captured).toHaveLength(0);
    },
  );
  it('rejects scheduling length before media and preserves creation budget', async () => {
    expect(
      (
        await call(
          '/api/monitors/id/scheduling',
          'PUT',
          { Origin: 'http://127.0.0.1:4173', 'Content-Length': '1025' },
          ' '.repeat(1025),
        )
      ).status,
    ).toBe(413);
    expect(captured).toHaveLength(0);
    expect(
      (
        await call(
          '/api/monitors',
          'POST',
          {
            Origin: 'http://127.0.0.1:4173',
            'Content-Type': 'application/json',
          },
          ' '.repeat(1025),
        )
      ).status,
    ).toBe(200);
    expect(captured[0].body).toHaveLength(1025);
  });
  it.each(['HEAD', 'OPTIONS'])(
    'rejects scheduling %s with exact Allow',
    async (method) => {
      const result = await call('/api/monitors/id/scheduling', method);
      expect(result).toMatchObject({
        status: 405,
        headers: { allow: 'GET, PUT', 'cache-control': 'no-store' },
      });
      if (method === 'HEAD') expect(result.body).toBe('');
      expect(captured).toHaveLength(0);
    },
  );
  it.each([
    '/api/monitors/id/scheduling?',
    '/api/monitors/id/scheduling/',
    '/api/monitors/id/%73cheduling',
    '/api//monitors/id/scheduling',
    '/api/monitors/id/./scheduling',
  ])('rejects scheduling raw alias %s', async (path) => {
    const result = await call(path);
    expect(result.status).toBe(400);
    expect(result.headers.location).toBeUndefined();
    expect(captured).toHaveLength(0);
  });
  it.each([{ 'Content-Length': '2' }, { 'Transfer-Encoding': 'chunked' }])(
    'rejects scheduling GET framing %o',
    async (headers) => {
      expect(
        (await call('/api/monitors/id/scheduling', 'GET', headers, '{}'))
          .status,
      ).toBe(400);
      expect(captured).toHaveLength(0);
    },
  );
  it('forwards explicit scheduling writes with only JSON framing', async () => {
    body = '{"state":"paused"}';
    const result = await call(
      '/api/monitors/id/scheduling',
      'PUT',
      {
        Origin: 'http://127.0.0.1:4173',
        'Content-Type': 'application/json; charset=UTF-8',
        Cookie: 'secret=x',
        Authorization: 'secret',
        'X-Extra': 'secret',
      },
      body,
    );
    expect(result).toMatchObject({
      status: 200,
      body,
      headers: { 'cache-control': 'no-store' },
    });
    expect(captured).toHaveLength(1);
    expect(captured[0]).toMatchObject({
      path: '/monitors/id/scheduling',
      body,
      headers: {
        'content-type': 'application/json',
        'content-length': String(Buffer.byteLength(body)),
      },
    });
    for (const name of ['origin', 'cookie', 'authorization', 'x-extra'])
      expect(captured[0].headers[name]).toBeUndefined();
    expect((await call('/api/monitors/id/scheduling', 'GET')).status).toBe(200);
  });
  it.each([
    {},
    { Origin: 'null' },
    { Origin: 'http://foreign.invalid' },
    { Origin: 'http://127.0.0.1:4173', 'Sec-Fetch-Site': 'cross-site' },
    { Origin: 'http://127.0.0.1:4173', Host: 'foreign.invalid' },
  ])('requires the local browser boundary on PUT %o', async (headers) => {
    expect(
      (
        await call(
          '/api/monitors/id/scheduling',
          'PUT',
          { 'Content-Type': 'application/json', ...headers },
          '{"state":"paused"}',
        )
      ).status,
    ).toBe(403);
    expect(captured).toHaveLength(0);
  });
  it.each(['Host', 'Origin'])('rejects duplicate %s on PUT', async (name) => {
    const headers = [
      'Host',
      '127.0.0.1:4173',
      'Origin',
      'http://127.0.0.1:4173',
      'Content-Type',
      'application/json',
      name,
      name === 'Host' ? '127.0.0.1:4173' : 'http://127.0.0.1:4173',
    ];
    expect(
      (
        await call(
          '/api/monitors/id/scheduling',
          'PUT',
          headers,
          '{"state":"paused"}',
        )
      ).status,
    ).toBe(403);
    expect(captured).toHaveLength(0);
  });
  it('forwards bodyless monitor deletion through the mutation boundary', async () => {
    status = 204;
    body = '';
    const result = await call(
      '/api/monitors/018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2',
      'DELETE',
      { Origin: 'http://127.0.0.1:4173' },
    );
    expect(result.status).toBe(204);
    expect(result.headers['cache-control']).toBe('no-store');
    expect(captured).toHaveLength(1);
    expect(captured[0].path).toBe(
      '/monitors/018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2',
    );
    expect(captured[0].body).toBe('');
    for (const name of ['origin', 'cookie', 'authorization', 'x-extra'])
      expect(captured[0].headers[name]).toBeUndefined();
  });
  it.each([
    {},
    { Origin: 'null' },
    { Origin: 'http://foreign.invalid' },
    { Origin: 'http://127.0.0.1:4173', 'Sec-Fetch-Site': 'cross-site' },
    { Origin: 'http://127.0.0.1:4173', Host: 'foreign.invalid' },
  ] as const)(
    'requires the local browser boundary on DELETE %o',
    async (headers) => {
      expect((await call('/api/monitors/id', 'DELETE', headers)).status).toBe(
        403,
      );
      expect(captured).toHaveLength(0);
    },
  );
  it.each(['Host', 'Origin'])(
    'rejects duplicate %s on DELETE',
    async (name) => {
      const headers = [
        'Host',
        '127.0.0.1:4173',
        'Origin',
        'http://127.0.0.1:4173',
        name,
        name === 'Host' ? '127.0.0.1:4173' : 'http://127.0.0.1:4173',
      ];
      expect((await call('/api/monitors/id', 'DELETE', headers)).status).toBe(
        403,
      );
      expect(captured).toHaveLength(0);
    },
  );
  it.each([
    ['Content-Length', '5'],
    ['Transfer-Encoding', 'chunked'],
  ] as const)('rejects DELETE body framing %s', async (name, value) => {
    const result = await call(
      '/api/monitors/id',
      'DELETE',
      { Origin: 'http://127.0.0.1:4173', [name]: value },
      'hello',
    );
    expect(result.status).toBe(400);
    expect(captured).toHaveLength(0);
  });
  it('keeps internal routes closed to delete at the gateway', async () => {
    expect(
      (
        await call('/api/internal/checks/claim', 'DELETE', {
          Origin: 'http://127.0.0.1:4173',
        })
      ).status,
    ).toBe(404);
    expect(captured).toHaveLength(0);
  });
  it('forwards buffered monitor patches through the mutation boundary', async () => {
    body = '{"targetUrl":"https://example.com/edited"}';
    const result = await call(
      '/api/monitors/018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2',
      'PATCH',
      {
        Origin: 'http://127.0.0.1:4173',
        'Content-Type': 'application/json',
      },
      body,
    );
    expect(result.status).toBe(200);
    expect(result.headers['cache-control']).toBe('no-store');
    expect(captured).toHaveLength(1);
    expect(captured[0].path).toBe(
      '/monitors/018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2',
    );
    expect(captured[0].body).toBe(body);
    expect(captured[0].headers['content-type']).toBe('application/json');
    expect(captured[0].headers['content-length']).toBe(String(body.length));
    expect(captured[0].headers['transfer-encoding']).toBeUndefined();
    for (const name of ['origin', 'cookie', 'authorization', 'x-extra'])
      expect(captured[0].headers[name]).toBeUndefined();
  });
  it.each([false, true])(
    'forwards monitor patches at the exact edit budget, streamed=%s',
    async (streamed) => {
      for (const size of [16384, 16385]) {
        const payload = '{"targetUrl":"https://example.com/x"}';
        const padded = payload + ' '.repeat(Math.max(0, size - payload.length));
        const headers = {
          Origin: 'http://127.0.0.1:4173',
          'Content-Type': 'application/json',
          ...(streamed ? { 'Transfer-Encoding': 'chunked' } : {}),
        };
        const framing = streamed
          ? headers
          : { ...headers, 'Content-Length': String(size) };
        const result = await call('/api/monitors/id', 'PATCH', framing, padded);
        expect(result.status).toBe(size === 16384 ? 200 : 413);
        expect(result.headers['cache-control']).toBe('no-store');
      }
      expect(captured).toHaveLength(1);
      expect(captured[0].body).toHaveLength(16384);
    },
  );
  it.each([
    ['', '', 415, 0],
    ['application/json; charset=latin1', '', 200, 1],
    ['application/json; other=1', '', 415, 0],
    ['application/json', 'gzip', 415, 0],
    ['application/json', 'identity', 415, 0],
  ] as const)(
    'mirrors creation media handling on PATCH %s %s',
    async (media, encoding, want, forwards) => {
      const headers: Record<string, string> = {
        Origin: 'http://127.0.0.1:4173',
        'Content-Type': media,
      };
      if (encoding) headers['Content-Encoding'] = encoding;
      const result = await call('/api/monitors/id', 'PATCH', headers, '{}');
      expect(result.status).toBe(want);
      expect(captured).toHaveLength(forwards);
    },
  );
  it.each([
    {},
    { Origin: 'null' },
    { Origin: 'http://foreign.invalid' },
    { Origin: 'http://127.0.0.1:4173', 'Sec-Fetch-Site': 'cross-site' },
    { Origin: 'http://127.0.0.1:4173', Host: 'foreign.invalid' },
  ] as const)(
    'requires the local browser boundary on PATCH %o',
    async (headers) => {
      expect(
        (await call('/api/monitors/id', 'PATCH', headers, '{}')).status,
      ).toBe(403);
      expect(captured).toHaveLength(0);
    },
  );
  it.each(['HEAD', 'OPTIONS'])(
    'rejects monitor resource %s with the patch allow',
    async (method) => {
      const result = await call('/api/monitors/id', method);
      expect(result).toMatchObject({
        status: 405,
        headers: { allow: 'GET, PATCH, DELETE', 'cache-control': 'no-store' },
      });
      if (method === 'HEAD') expect(result.body).toBe('');
      expect(captured).toHaveLength(0);
    },
  );
  it('keeps internal routes closed to patch at the gateway', async () => {
    expect(
      (
        await call(
          '/api/internal/checks/claim',
          'PATCH',
          {
            Origin: 'http://127.0.0.1:4173',
            'Content-Type': 'application/json',
          },
          '{}',
        )
      ).status,
    ).toBe(404);
    expect(
      (
        await call('/api/monitors/id/history', 'PATCH', {
          Origin: 'http://127.0.0.1:4173',
        })
      ).status,
    ).toBe(405);
    expect(captured).toHaveLength(0);
  });
  it('forwards bounded inventory queries without changing bytes', async () => {
    const cursor = 'A'.repeat(88);
    for (const path of [
      '/api/monitors',
      '/api/monitors?limit=20',
      `/api/monitors?limit=20&cursor=${cursor}`,
      `/api/monitors?cursor=${cursor}&limit=20`,
    ]) {
      expect((await call(path)).body).toBe(body);
      expect(captured.at(-1)?.path).toBe(path.slice(4));
    }
  });
  it.each([
    '/api/monitors?',
    '/api/monitors?limit=020',
    '/api/monitors?limit=20&limit=20',
    '/api/monitors?limit=%32%30',
    '/api/monitors?limit=20+',
    '/api/monitors?limit=20;',
    '/api/monitors?unknown=1',
  ])('rejects inventory query before upstream %s', async (path) => {
    expect((await call(path)).status).toBe(400);
    expect(captured).toHaveLength(0);
  });
  it('keeps inventory body and browser boundary guards', async () => {
    expect(
      (await call('/api/monitors', 'GET', { 'Content-Length': '2' }, '{}'))
        .status,
    ).toBe(400);
    expect(
      (await call('/api/monitors', 'GET', { Origin: 'http://foreign.invalid' }))
        .status,
    ).toBe(403);
    expect(
      (await call('/api/monitors', 'GET', { Host: 'foreign.invalid' })).status,
    ).toBe(403);
    expect(
      (
        await call('/api/monitors', 'GET', [
          'Host',
          '127.0.0.1:4173',
          'Host',
          'foreign.invalid',
        ])
      ).status,
    ).toBe(403);
    expect(captured).toHaveLength(0);
  });
  it('rejects unexpected GET request bodies before upstream work', async () => {
    const result = await call(
      '/api/monitors/id',
      'GET',
      { 'Content-Length': '2' },
      '{}',
    );
    expect(result.status).toBe(400);
    expect(captured).toHaveLength(0);
  });
  it('applies Host checks even on unknown API resources', async () => {
    expect(
      (await call('/api/internal', 'GET', { Host: 'evil.example' })).status,
    ).toBe(403);
  });
  it('forwards all four operations and preserves bytes', async () => {
    for (const path of [
      '/api/monitors/id',
      '/api/monitors/id/latest-result',
      '/api/monitors/id/availability',
    ])
      expect((await call(path)).body).toBe(body);
    status = 201;
    responseHeaders.Location = '/monitors/aa29443e-c597-4e7b-9202-a4762e0e04c0';
    const result = await call(
      '/api/monitors',
      'POST',
      { Origin: 'http://127.0.0.1:4173', 'Content-Type': 'application/json' },
      '{"targetUrl":"http://web/"}',
    );
    expect(result.status).toBe(201);
    expect(result.headers.location).toBe(
      '/api/monitors/aa29443e-c597-4e7b-9202-a4762e0e04c0',
    );
    expect(captured.map((value) => value.path)).toEqual([
      '/monitors/id',
      '/monitors/id/latest-result',
      '/monitors/id/availability',
      '/monitors',
    ]);
  });
  it.each([
    ['/api/internal/checks/claim', 'POST', {}, 404],
    ['/api/monitors/%2e%2e', 'GET', {}, 400],
    ['/api/monitors/id', 'HEAD', {}, 405],
    ['/api/monitors/id', 'GET', { Host: 'evil.example' }, 403],
    ['/api/monitors/id', 'GET', { Origin: 'null' }, 403],
    ['/api/monitors/id', 'GET', { 'Sec-Fetch-Site': 'cross-site' }, 403],
    ['/api/monitors', 'POST', { 'Content-Type': 'application/json' }, 403],
    [
      '/api/monitors',
      'POST',
      { Origin: 'http://evil.example', 'Content-Type': 'application/json' },
      403,
    ],
    [
      '/api/monitors',
      'POST',
      {
        Origin: 'http://127.0.0.1:4173',
        'Content-Type': 'application/x-www-form-urlencoded',
      },
      415,
    ],
  ] as const)(
    'rejects %s %s before forwarding',
    async (path, method, headers, status) => {
      const result = await call(path, method, headers);
      expect(result.status).toBe(status);
      expect(result.headers['cache-control']).toBe('no-store');
      expect(captured).toHaveLength(0);
    },
  );
  it('rejects duplicate Host headers', async () => {
    const result = await call('/api/monitors/id', 'GET', [
      'Host',
      '127.0.0.1:4173',
      'Host',
      'evil.example',
    ]);
    expect(result.status).toBe(403);
    expect(captured).toHaveLength(0);
  });
  it('filters sensitive headers both directions', async () => {
    responseHeaders['Set-Cookie'] = 'secret=x';
    responseHeaders['X-Internal'] = 'api:8080';
    const result = await call('/api/monitors/id', 'GET', {
      Cookie: 'secret=x',
      Authorization: 'secret',
      'X-Forwarded-Host': 'evil',
    });
    expect(captured).toHaveLength(1);
    expect(captured[0].headers.cookie).toBeUndefined();
    expect(captured[0].headers.authorization).toBeUndefined();
    expect(captured[0].headers['x-forwarded-host']).toBeUndefined();
    expect(result.headers['set-cookie']).toBeUndefined();
    expect(result.headers['x-internal']).toBeUndefined();
  });
  it('generates a correlation id shared upstream and downstream', async () => {
    const result = await call('/api/monitors/id', 'GET', {});
    expect(captured).toHaveLength(1);
    const upstreamId = captured[0].headers['x-request-id'];
    expect(upstreamId).toMatch(/^[0-9a-f]{32}$/);
    expect(result.headers['x-request-id']).toBe(upstreamId);
  });
  it('propagates a valid incoming correlation id unchanged', async () => {
    const result = await call('/api/monitors/id', 'GET', {
      'X-Request-Id': 'trace-abc_123',
    });
    expect(captured[0].headers['x-request-id']).toBe('trace-abc_123');
    expect(result.headers['x-request-id']).toBe('trace-abc_123');
  });
  it('replaces an invalid incoming correlation id', async () => {
    const result = await call('/api/monitors/id', 'GET', {
      'X-Request-Id': 'bad/id with spaces',
    });
    const upstreamId = captured[0].headers['x-request-id'];
    expect(upstreamId).toMatch(/^[0-9a-f]{32}$/);
    expect(result.headers['x-request-id']).toBe(upstreamId);
  });
  it('injects the configured public API token upstream only', async () => {
    const token = 'gateway-token-0123456789abcdef0123';
    await new Promise<void>((resolve) => gateway.close(() => resolve()));
    gateway = createServer(createGateway({ ...config, publicApiToken: token }));
    port = await listen(gateway);
    const result = await call('/api/monitors/id', 'GET', {
      Authorization: 'Bearer browser-supplied-token',
    });
    expect(result.status).toBe(200);
    expect(captured).toHaveLength(1);
    expect(captured[0].headers.authorization).toBe('Bearer ' + token);
  });
  it('forwards only the session cookie upstream and Set-Cookie downstream', async () => {
    responseHeaders['Set-Cookie'] =
      'uptime_lab_session=opaque-token; HttpOnly; Path=/';
    const result = await call('/api/auth/me', 'GET', {
      Cookie: 'theme=dark; uptime_lab_session=opaque-token; tracking=1',
    });
    expect(captured).toHaveLength(1);
    expect(captured[0].headers.cookie).toBe('uptime_lab_session=opaque-token');
    expect(result.headers['set-cookie']).toEqual([
      'uptime_lab_session=opaque-token; HttpOnly; Path=/',
    ]);
  });
  it('preserves204 and problem status with no-store', async () => {
    status = 204;
    body = '';
    expect(await call('/api/monitors/id/latest-result')).toMatchObject({
      status: 204,
      body: '',
      headers: { 'cache-control': 'no-store' },
    });
    status = 400;
    body = '{"title":"Invalid monitor ID"}';
    responseHeaders['Content-Type'] = 'application/problem+json';
    expect(await call('/api/monitors/invalid')).toMatchObject({
      status: 400,
      body,
      headers: {
        'content-type': 'application/problem+json',
        'cache-control': 'no-store',
      },
    });
  });
  it.each(['/internal/checks/claim', 'http://evil.example/path'])(
    'rejects invalid creation Location %s',
    async (location) => {
      status = 201;
      responseHeaders.Location = location;
      const result = await call(
        '/api/monitors',
        'POST',
        { Origin: 'http://127.0.0.1:4173', 'Content-Type': 'application/json' },
        '{}',
      );
      expect(result.status).toBe(502);
      expect(result.body).not.toContain(location);
    },
  );
  it('does not follow upstream redirect', async () => {
    status = 302;
    responseHeaders.Location = 'http://evil.example/path';
    expect((await call('/api/monitors/id')).status).toBe(502);
    expect(captured).toHaveLength(1);
  });
  it('bounds chunked request without waiting for end', async () => {
    const result = await new Promise<number>((resolve, reject) => {
      const req = request(
        {
          hostname: '127.0.0.1',
          port,
          path: '/api/monitors',
          method: 'POST',
          headers: {
            Host: '127.0.0.1:4173',
            Origin: 'http://127.0.0.1:4173',
            'Content-Type': 'application/json',
            'Transfer-Encoding': 'chunked',
          },
        },
        (res) => {
          resolve(res.statusCode || 0);
          res.resume();
          req.destroy();
        },
      );
      req.on('error', reject);
      req.write('x'.repeat(65537));
    });
    expect(result).toBe(413);
    expect(captured).toHaveLength(0);
  });
  it('bounds upstream body', async () => {
    body = 'x'.repeat(262145);
    expect((await call('/api/monitors/id')).status).toBe(502);
  });
  it.each([
    ['POST', '/api/monitors'],
    ['PUT', '/api/monitors/id/scheduling'],
  ])(
    'closes an unfinished %s body with408 before forwarding any request',
    async (method, path) => {
      let forwarded = 0;
      upstream.on('request', () => {
        forwarded++;
      });
      const socket = connect({ host: '127.0.0.1', port });
      try {
        const wire = await new Promise<string>((resolve, reject) => {
          let response = '';
          const watchdog = setTimeout(() => {
            reject(
              Error('Unfinished ' + method + ' stayed open beyond 1000ms.'),
            );
            socket.destroy();
          }, 1000);
          socket.on('data', (chunk) => {
            response += chunk.toString();
          });
          socket.once('error', (error) => {
            clearTimeout(watchdog);
            reject(error);
          });
          socket.once('close', () => {
            clearTimeout(watchdog);
            resolve(response);
          });
          socket.once('connect', () =>
            socket.write(
              method +
                ' ' +
                path +
                ' HTTP/1.1\r\nHost: 127.0.0.1:4173\r\nOrigin: http://127.0.0.1:4173\r\nContent-Type: application/json\r\nContent-Length: 64\r\n\r\n{',
            ),
          );
        });
        expect(wire).toMatch(/^HTTP\/1\.1 408 /);
        expect(wire.toLowerCase()).toContain('connection: close');
        expect(wire.toLowerCase()).toContain('cache-control: no-store');
        expect(forwarded).toBe(0);
        expect(captured).toHaveLength(0);
      } finally {
        socket.destroy();
      }
    },
  );
  it('terminates slow upstream with sanitized504', async () => {
    hang = true;
    const result = await call('/api/monitors/id');
    expect(result.status).toBe(504);
    expect(result.body).not.toContain('127.0.0.1');
  });
  it('aborts upstream when browser disconnects', async () => {
    hang = true;
    const disconnected = new Promise<void>((resolve) =>
      upstream.once('request', (_req, res) =>
        res.once('close', () => resolve()),
      ),
    );
    const req = request({
      hostname: '127.0.0.1',
      port,
      path: '/api/monitors/id',
      headers: { Host: '127.0.0.1:4173' },
    });
    req.on('error', () => {});
    req.end();
    await new Promise<void>((resolve) =>
      upstream.once('request', () => resolve()),
    );
    req.destroy();
    await disconnected;
    expect(captured).toHaveLength(1);
  });
  it('incidentsRouteForwarded', async () => {
    const cursor = Buffer.from(
      '3|2026-11-01T12:00:00.123456Z|018f22d3-1d6a-7cc0-a37b-46fc3faff001',
    ).toString('base64url');
    for (const path of [
      '/api/monitors/id/incidents',
      '/api/monitors/id/incidents?limit=7',
      '/api/monitors/id/incidents?cursor=' + cursor,
      '/api/monitors/id/incidents?limit=7&cursor=' + cursor,
    ]) {
      const result = await call(path);
      expect(result.status).toBe(200);
      expect(result.body).toBe(body);
      expect(result.headers['cache-control']).toBe('no-store');
      expect(captured.at(-1)?.path).toBe(path.slice(4));
    }
  });
  it.each([
    '/api/monitors/id/incidents?',
    '/api/monitors/id/incidents?limit=0',
    '/api/monitors/id/incidents?limit=51',
    '/api/monitors/id/incidents?limit=7&limit=7',
    '/api/monitors/id/incidents?unknown=1',
    '/api/monitors/id/incidents?limit=%32%30',
  ])('incidentsQueryValidated before upstream %s', async (path) => {
    expect((await call(path)).status).toBe(400);
    expect(captured).toHaveLength(0);
  });
  it.each(['HEAD', 'OPTIONS', 'POST', 'PUT', 'PATCH', 'DELETE'])(
    'incidentsMethodNotAllowed: %s',
    async (method) => {
      const result = await call('/api/monitors/id/incidents', method);
      expect(result).toMatchObject({
        status: 405,
        headers: { allow: 'GET', 'cache-control': 'no-store' },
      });
      if (method === 'HEAD') expect(result.body).toBe('');
      expect(captured).toHaveLength(0);
    },
  );
  it.each([
    ['/api/monitors/id/incidents/', 400],
    ['/api/monitors/id/incidents/extra', 404],
    ['/api/monitors/%69d/incidents', 400],
    ['/api/monitors/id//incidents', 400],
  ])('incidentsAliasRejected: %s', async (path, status) => {
    expect((await call(path)).status).toBe(status);
    expect(captured).toHaveLength(0);
  });
});
