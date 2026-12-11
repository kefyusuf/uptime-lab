import { randomUUID } from 'node:crypto';
import {
  Agent,
  request,
  type IncomingMessage,
  type ServerResponse,
} from 'node:http';
import type { WebConfig } from './config.js';
import type { RouteDecision } from './routes.js';

export function gatewayError(
  res: ServerResponse,
  status: number,
  allow?: string,
): void {
  if (res.writableEnded || res.destroyed) return;
  res.writeHead(status, {
    'Content-Type': 'application/problem+json',
    'Cache-Control': 'no-store',
    Connection: 'close',
    ...(allow ? { Allow: allow } : {}),
  });
  res.end(
    JSON.stringify({
      title:
        status === 504
          ? 'The API request timed out.'
          : 'The request could not be completed.',
      status,
    }),
  );
}
// Correlation IDs are minted (or safely echoed) once per browser request and
// memoized so the access log and the upstream API call share the same ID the
// Go access log will record.
const requestIds = new WeakMap<IncomingMessage, string>();
export function gatewayRequestId(req: IncomingMessage): string {
  const existing = requestIds.get(req);
  if (existing) return existing;
  const incoming = req.headers['x-request-id'];
  const id =
    typeof incoming === 'string' && /^[A-Za-z0-9_-]{1,128}$/.test(incoming)
      ? incoming
      : randomUUID().replaceAll('-', '');
  requestIds.set(req, id);
  return id;
}
// Only the operator session cookie is ever forwarded upstream (never any
// other browser cookie), and login's Set-Cookie is the single response
// cookie passed back downstream.
function sessionCookieHeader(req: IncomingMessage): string | undefined {
  const raw = req.headers.cookie;
  if (!raw) return undefined;
  for (const part of raw.split(';')) {
    const trimmed = part.trim();
    if (trimmed.startsWith('uptime_lab_session=')) return trimmed;
  }
  return undefined;
}
// One shared upstream agent for the process lifetime: per-request agents
// threw away connection reuse (and their cleanup destroyed the socket being
// returned to the pool). Idle sockets expire after the agent timeout.
const upstreamAgent = new Agent({
  keepAlive: true,
  maxSockets: 32,
  timeout: 10_000,
});

export function forwardApi(
  req: IncomingMessage,
  res: ServerResponse,
  route: Extract<RouteDecision, { kind: 'forward' }>,
  body: Buffer,
  config: WebConfig,
): void {
  const upstreamOrigin = new URL(config.upstreamOrigin);
  let completed = false;
  const upstream = request({
    protocol: upstreamOrigin.protocol,
    hostname: upstreamOrigin.hostname,
    port: upstreamOrigin.port,
    path: route.path,
    method: route.method,
    agent: upstreamAgent,
    headers: {
      Accept: 'application/json',
      'X-Request-Id': gatewayRequestId(req),
      ...(sessionCookieHeader(req) ? { Cookie: sessionCookieHeader(req) } : {}),
      ...(config.publicApiToken
        ? { Authorization: 'Bearer ' + config.publicApiToken }
        : {}),
      ...(route.method === 'POST' ||
      route.method === 'PUT' ||
      route.method === 'PATCH'
        ? { 'Content-Type': 'application/json', 'Content-Length': body.length }
        : {}),
    },
  });
  const cleanup = () => {
    clearTimeout(timer);
    res.off('close', disconnect);
    req.off('aborted', disconnect);
  };
  const fail = (status: number) => {
    if (completed) return;
    completed = true;
    gatewayError(res, status);
    upstream.destroy();
    cleanup();
  };
  const disconnect = () => {
    if (!res.writableFinished) {
      completed = true;
      upstream.destroy();
      cleanup();
    }
  };
  const timer = setTimeout(() => fail(504), config.upstreamTimeoutMs);
  req.once('aborted', disconnect);
  res.once('close', disconnect);
  upstream.on('error', () => fail(502));
  upstream.on('response', (source) => {
    const status = source.statusCode || 502;
    if (status >= 300 && status < 400) {
      source.destroy();
      fail(502);
      return;
    }
    const location = source.headers.location;
    if (
      location &&
      (route.method !== 'POST' ||
        status !== 201 ||
        !/^\/monitors\/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(
          location,
        ))
    ) {
      source.destroy();
      fail(502);
      return;
    }
    const parts: Buffer[] = [];
    let size = 0;
    source.on('data', (chunk: Buffer) => {
      size += chunk.length;
      if (size > config.maxResponseBytes) {
        source.destroy();
        fail(502);
      } else parts.push(chunk);
    });
    source.on('error', () => fail(502));
    source.on('aborted', () => fail(502));
    source.on('end', () => {
      if (completed) return;
      completed = true;
      const headers: Record<string, string> = {
        'Cache-Control': 'no-store',
        'X-Request-Id': gatewayRequestId(req),
      };
      if (source.headers['content-type'])
        headers['Content-Type'] = source.headers['content-type'];
      const setCookie = source.headers['set-cookie'];
      const sessionSetCookie = (
        Array.isArray(setCookie) ? setCookie : setCookie ? [setCookie] : []
      ).find((value) => value.startsWith('uptime_lab_session='));
      if (sessionSetCookie) headers['Set-Cookie'] = sessionSetCookie;
      if (source.headers.allow) headers.Allow = source.headers.allow;
      if (location) headers.Location = '/api' + location;
      res.writeHead(status, headers);
      res.end(Buffer.concat(parts));
      cleanup();
    });
  });
  upstream.end(body);
}
