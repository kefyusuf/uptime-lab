import { createServer, request, type Server } from 'node:http';
import { once } from 'node:events';
import { connect } from 'node:net';
import { mkdtempSync, mkdirSync, writeFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { afterEach, beforeEach, expect, it } from 'vitest';
import { loadAssets } from './assets.js';
import { loadWebConfig } from './config.js';
import { createWebServer, shutdownWebServer } from './server.js';
import type { WebLog } from './server.js';
let root: string, server: Server, port: number;
beforeEach(async () => {
  root = mkdtempSync(join(tmpdir(), 'uptime-server-'));
  mkdirSync(join(root, '.vite'));
  mkdirSync(join(root, 'assets'));
  writeFileSync(join(root, 'index.html'), '<h1>Web</h1>');
  writeFileSync(join(root, 'assets/main.js'), 'console.log("built");');
  writeFileSync(
    join(root, '.vite/manifest.json'),
    JSON.stringify({ 'index.html': { file: 'assets/main.js', isEntry: true } }),
  );
  server = createWebServer(loadWebConfig({}), loadAssets(root), () => {});
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const address = server.address();
  if (!address || typeof address === 'string') throw Error('address');
  port = address.port;
});
afterEach(async () => {
  if (server) {
    server.closeAllConnections();
    await new Promise<void>((resolve) => server.close(() => resolve()));
  }
  if (root) rmSync(root, { recursive: true, force: true });
});
async function call(path: string, host = '127.0.0.1:4173') {
  return new Promise<{
    status: number;
    body: string;
    headers: Record<string, unknown>;
  }>((resolve, reject) => {
    const req = request(
      { hostname: '127.0.0.1', port, path, headers: { Host: host } },
      (res) => {
        let body = '';
        res.on('data', (chunk) => {
          body += chunk;
        });
        res.on('end', () =>
          resolve({ status: res.statusCode || 0, body, headers: res.headers }),
        );
      },
    );
    req.on('error', reject);
    req.end();
  });
}
it('logs scheduling PUT with bounded metadata only', async () => {
  await new Promise<void>((resolve) => server.close(() => resolve()));
  const logs: WebLog[] = [];
  server = createWebServer(loadWebConfig({}), loadAssets(root), (entry) =>
    logs.push(entry),
  );
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const address = server.address();
  if (!address || typeof address === 'string') throw Error('address');
  await new Promise<void>((resolve, reject) => {
    const req = request(
      {
        hostname: '127.0.0.1',
        port: address.port,
        path: '/api/monitors/id/scheduling',
        method: 'PUT',
        headers: { Host: '127.0.0.1:4173' },
      },
      (res) => {
        res.resume();
        res.once('end', resolve);
      },
    );
    req.on('error', reject);
    req.end();
  });
  expect(logs).toHaveLength(1);
  expect(logs[0]).toMatchObject({
    category: 'api',
    method: 'PUT',
    status: 403,
  });
  expect(Object.keys(logs[0]).sort()).toEqual([
    'category',
    'durationMs',
    'method',
    'requestId',
    'status',
  ]);
});
it('logs monitor DELETE with bounded metadata only', async () => {
  await new Promise<void>((resolve) => server.close(() => resolve()));
  const logs: WebLog[] = [];
  server = createWebServer(loadWebConfig({}), loadAssets(root), (entry) =>
    logs.push(entry),
  );
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const address = server.address();
  if (!address || typeof address === 'string') throw Error('address');
  await new Promise<void>((resolve, reject) => {
    const req = request(
      {
        hostname: '127.0.0.1',
        port: address.port,
        path: '/api/monitors/id/scheduling',
        method: 'DELETE',
        headers: { Host: '127.0.0.1:4173', Origin: 'http://127.0.0.1:4173' },
      },
      (res) => {
        res.resume();
        res.once('end', resolve);
      },
    );
    req.on('error', reject);
    req.end();
  });
  expect(logs).toHaveLength(1);
  expect(logs[0]).toMatchObject({
    category: 'api',
    method: 'DELETE',
    status: 405,
  });
  expect(logs[0].requestId).toMatch(/^[0-9a-f]{32}$/);
  expect(Object.keys(logs[0]).sort()).toEqual([
    'category',
    'durationMs',
    'method',
    'requestId',
    'status',
  ]);
});
it('logs monitor PATCH with bounded metadata only', async () => {
  await new Promise<void>((resolve) => server.close(() => resolve()));
  const logs: WebLog[] = [];
  server = createWebServer(loadWebConfig({}), loadAssets(root), (entry) =>
    logs.push(entry),
  );
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const address = server.address();
  if (!address || typeof address === 'string') throw Error('address');
  await new Promise<void>((resolve, reject) => {
    const req = request(
      {
        hostname: '127.0.0.1',
        port: address.port,
        path: '/api/monitors/id/latest-result',
        method: 'PATCH',
        headers: { Host: '127.0.0.1:4173', Origin: 'http://127.0.0.1:4173' },
      },
      (res) => {
        res.resume();
        res.once('end', resolve);
      },
    );
    req.on('error', reject);
    req.end();
  });
  expect(logs).toHaveLength(1);
  expect(logs[0]).toMatchObject({
    category: 'api',
    method: 'PATCH',
    status: 405,
  });
  expect(Object.keys(logs[0]).sort()).toEqual([
    'category',
    'durationMs',
    'method',
    'requestId',
    'status',
  ]);
});
it.each(['/monitors', '/incidents', '/system', '/users', '/login'])(
  'serves the app shell for direct navigation to %s',
  async (path) => {
    const html = await call(path);
    expect(html.status).toBe(200);
    expect(html.body).toContain('<h1>Web');
  },
);
it('serves recognized pages and manifest assets with security headers', async () => {
  const html = await call('/monitors/id');
  expect(html.status).toBe(200);
  expect(html.body).toContain('<h1>Web');
  expect(html.headers).toMatchObject({
    'cache-control': 'no-store',
    'x-content-type-options': 'nosniff',
    'referrer-policy': 'no-referrer',
    'x-frame-options': 'DENY',
    'cross-origin-opener-policy': 'same-origin',
  });
  expect(String(html.headers['permissions-policy'])).toContain('camera=()');
  const policy = String(html.headers['content-security-policy']);
  expect(policy).toContain("script-src 'self'");
  expect(policy).toContain("object-src 'none'");
  expect(policy).toContain("frame-ancestors 'none'");
  expect(policy).toContain("form-action 'self'");
  expect(policy).not.toContain('unsafe-inline');
  const asset = await call('/assets/main.js');
  expect(asset.status).toBe(200);
  expect(asset.headers['cache-control']).toContain('immutable');
});
it.each([
  '/api/internal/checks/claim',
  '/internal/checks/claim',
  '/readyz',
  '/livez',
  '/assets/missing.js',
  '/secret',
  '/assets/%2e%2e/secret',
  '/assets/../secret',
])('does not use shell fallback for %s', async (path) =>
  expect((await call(path)).status).toBeGreaterThanOrEqual(400),
);
it('allows only process/assets health outside browser Host rule', async () => {
  expect(await call('/healthz', 'web:8080')).toMatchObject({
    status: 200,
    body: 'ok\n',
  });
  expect((await call('/', 'web:8080')).status).toBe(403);
  // Assets are preloaded into memory at startup; deleting build output
  // afterwards does not change readiness (immutable built assets).
  rmSync(join(root, 'assets/main.js'));
  expect((await call('/healthz', 'web:8080')).status).toBe(200);
});
it('rejects oversized headers with no-store', async () => {
  const result = await new Promise<{ status: number; cache: unknown }>(
    (resolve, reject) => {
      const req = request(
        {
          hostname: '127.0.0.1',
          port,
          path: '/',
          headers: { Host: '127.0.0.1:4173', 'X-Large': 'x'.repeat(16384) },
        },
        (res) => {
          res.resume();
          resolve({
            status: res.statusCode || 0,
            cache: res.headers['cache-control'],
          });
        },
      );
      req.on('error', reject);
      req.end();
    },
  );
  expect(result).toEqual({ status: 431, cache: 'no-store' });
});
it('closes incomplete inbound headers within a bounded deadline without forwarding', async () => {
  await new Promise<void>((resolve) => server.close(() => resolve()));
  let forwarded = 0;
  const upstream = createServer((_req, res) => {
    forwarded++;
    res.end();
  });
  upstream.listen(0, '127.0.0.1');
  await once(upstream, 'listening');
  const upstreamAddress = upstream.address();
  if (!upstreamAddress || typeof upstreamAddress === 'string')
    throw Error('address');
  server = createWebServer(
    {
      ...loadWebConfig({}),
      headerTimeoutMs: 100,
      requestTimeoutMs: 2000,
      upstreamOrigin: 'http://127.0.0.1:' + upstreamAddress.port,
    },
    loadAssets(root),
    () => {},
  );
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const address = server.address();
  if (!address || typeof address === 'string') throw Error('address');
  const socket = connect({ host: '127.0.0.1', port: address.port });
  try {
    const wire = await new Promise<string>((resolve, reject) => {
      let response = '';
      const watchdog = setTimeout(() => {
        reject(Error('Incomplete headers stayed open beyond 1000ms.'));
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
          'GET /api/monitors/id HTTP/1.1\r\nHost: 127.0.0.1:4173\r\nX-Unfinished: ',
        ),
      );
    });
    expect(wire.toLowerCase()).toContain('connection: close');
    expect(wire.toLowerCase()).toContain('cache-control: no-store');
    expect(forwarded).toBe(0);
  } finally {
    socket.destroy();
    upstream.closeAllConnections();
    await new Promise<void>((resolve) => upstream.close(() => resolve()));
  }
});
it('closes active requests after bounded shutdown grace', async () => {
  const hanging = createServer(() => {});
  hanging.listen(0, '127.0.0.1');
  await once(hanging, 'listening');
  const address = hanging.address();
  if (!address || typeof address === 'string') throw Error('address');
  const req = request({ hostname: '127.0.0.1', port: address.port });
  req.on('error', () => {});
  req.end();
  await once(hanging, 'request');
  await shutdownWebServer(hanging, 20);
  expect(hanging.listening).toBe(false);
  req.destroy();
});
