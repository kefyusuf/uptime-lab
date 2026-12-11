import { validateInventoryQuery } from './inventory-query.js';
export type RouteDecision =
  | {
      kind: 'forward';
      path: string;
      method: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE';
    }
  | { kind: 'reject'; status: number; allow?: string }
  | { kind: 'not_api' };
export function matchApiRoute(
  rawTarget: string,
  method: string,
): RouteDecision {
  const queryAt = rawTarget.indexOf('?');
  const rawPath = queryAt === -1 ? rawTarget : rawTarget.slice(0, queryAt);
  if (
    !rawTarget.startsWith('/') ||
    /[%\\#]/.test(rawTarget) ||
    rawPath.includes('//') ||
    rawPath.split('/').some((segment) => segment === '.' || segment === '..')
  )
    return { kind: 'reject', status: 400 };
  if (queryAt !== -1 && !validQueryFor(rawPath, method, rawTarget, queryAt))
    return { kind: 'reject', status: 400 };
  if (rawPath === '/api/monitors') {
    if (method !== 'GET' && method !== 'POST')
      return { kind: 'reject', status: 405, allow: 'GET, POST' };
    return { kind: 'forward', path: rawTarget.slice(4), method };
  }
  if (rawTarget !== '/api' && !rawTarget.startsWith('/api/'))
    return { kind: 'not_api' };
  if (rawTarget.endsWith('/')) return { kind: 'reject', status: 400 };
  if (rawPath === '/api/auth/login' || rawPath === '/api/auth/logout') {
    if (method !== 'POST')
      return { kind: 'reject', status: 405, allow: 'POST' };
    return { kind: 'forward', path: rawTarget.slice(4), method };
  }
  if (rawPath === '/api/auth/me') {
    if (method !== 'GET') return { kind: 'reject', status: 405, allow: 'GET' };
    return { kind: 'forward', path: rawTarget.slice(4), method };
  }
  if (rawPath === '/api/admin/users') {
    if (method !== 'GET' && method !== 'POST')
      return { kind: 'reject', status: 405, allow: 'GET, POST' };
    return { kind: 'forward', path: rawTarget.slice(4), method };
  }
  if (/^\/api\/admin\/users\/[A-Za-z0-9-]+\/(?:role|disabled)$/.test(rawPath)) {
    if (method !== 'PATCH')
      return { kind: 'reject', status: 405, allow: 'PATCH' };
    return { kind: 'forward', path: rawTarget.slice(4), method };
  }
  if (/^\/api\/admin\/users\/[A-Za-z0-9-]+$/.test(rawPath)) {
    if (method !== 'DELETE')
      return { kind: 'reject', status: 405, allow: 'DELETE' };
    return { kind: 'forward', path: rawTarget.slice(4), method };
  }
  if (rawPath === '/api/system/status') {
    if (method !== 'GET') return { kind: 'reject', status: 405, allow: 'GET' };
    return { kind: 'forward', path: rawTarget.slice(4), method };
  }
  if (rawPath === '/api/incidents') {
    if (method !== 'GET') return { kind: 'reject', status: 405, allow: 'GET' };
    return { kind: 'forward', path: rawTarget.slice(4), method };
  }
  if (/^\/api\/monitors\/[A-Za-z0-9-]+\/scheduling$/.test(rawTarget)) {
    if (method !== 'GET' && method !== 'PUT')
      return { kind: 'reject', status: 405, allow: 'GET, PUT' };
    return { kind: 'forward', path: rawTarget.slice(4), method };
  }
  if (/^\/api\/monitors\/[A-Za-z0-9-]+$/.test(rawTarget)) {
    if (method !== 'GET' && method !== 'PATCH' && method !== 'DELETE')
      return { kind: 'reject', status: 405, allow: 'GET, PATCH, DELETE' };
    return { kind: 'forward', path: rawTarget.slice(4), method };
  }
  const allowed =
    /^\/api\/monitors\/[A-Za-z0-9-]+\/(?:latest-result|availability|history|incidents)$/.test(
      rawPath,
    )
      ? 'GET'
      : null;
  if (!allowed) return { kind: 'reject', status: 404 };
  if (method !== allowed)
    return { kind: 'reject', status: 405, allow: allowed };
  return { kind: 'forward', path: rawTarget.slice(4), method: allowed };
}

function validQueryFor(
  rawPath: string,
  method: string,
  rawTarget: string,
  queryAt: number,
): boolean {
  if (queryAt === rawTarget.length - 1) return false;
  const query = rawTarget.slice(queryAt + 1);
  if (
    rawPath === '/api/monitors' &&
    method === 'GET' &&
    validateInventoryQuery(query)
  )
    return true;
  if (
    /^\/api\/monitors\/[A-Za-z0-9-]+\/history$/.test(rawPath) &&
    method === 'GET' &&
    validateInventoryQuery(query)
  )
    return true;
  if (
    /^\/api\/monitors\/[A-Za-z0-9-]+\/incidents$/.test(rawPath) &&
    method === 'GET' &&
    validateInventoryQuery(query)
  )
    return true;
  if (
    rawPath === '/api/incidents' &&
    method === 'GET' &&
    validateInventoryQuery(query)
  )
    return true;
  return false;
}
