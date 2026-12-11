import type {
  Availability,
  Evidence,
  LatestResult,
  Monitor,
  MonitorHistoryPage,
  MonitorIncident,
  MonitorIncidentPage,
  MonitorOpenIncident,
  MonitorOpenIncidentPage,
  SessionUser,
  SystemStatus,
  UserAdminView,
  UserListPage,
} from './model';

export class ResponseDecodeError extends Error {
  constructor() {
    super('The server returned an invalid response.');
    this.name = 'ResponseDecodeError';
  }
}
function fail(): never {
  throw new ResponseDecodeError();
}
function record(
  value: unknown,
  keys: readonly string[],
): Record<string, unknown> {
  if (value === null || typeof value !== 'object' || Array.isArray(value))
    return fail();
  const object = value as Record<string, unknown>;
  if (Object.keys(object).some((key) => !keys.includes(key))) return fail();
  return object;
}
function uuid(value: unknown): string {
  if (
    typeof value !== 'string' ||
    !/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(
      value,
    )
  )
    return fail();
  return value;
}
function timestamp(value: unknown): string {
  if (
    typeof value !== 'string' ||
    !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z$/.test(value)
  )
    return fail();
  const date = new Date(value);
  if (
    !Number.isFinite(date.getTime()) ||
    date.toISOString().slice(0, 19) !== value.slice(0, 19)
  )
    return fail();
  return value;
}
function integer(value: unknown, min: number, max: number): number {
  if (
    typeof value !== 'number' ||
    !Number.isInteger(value) ||
    value < min ||
    value > max
  )
    return fail();
  return value;
}
function evidence(value: unknown): Evidence {
  const object = record(value, ['checkId', 'completedAt']);
  return {
    checkId: uuid(object.checkId),
    completedAt: timestamp(object.completedAt),
  };
}
export function decodeMonitor(value: unknown): Monitor {
  const object = record(value, ['id', 'targetUrl', 'createdAt']);
  if (typeof object.targetUrl !== 'string') return fail();
  return {
    id: uuid(object.id),
    targetUrl: object.targetUrl,
    createdAt: timestamp(object.createdAt),
  };
}
export function decodeLatestResult(value: unknown): LatestResult {
  const object = record(value, [
    'checkId',
    'completedAt',
    'resultKind',
    'httpStatus',
    'durationMs',
  ]);
  const fact = {
    checkId: uuid(object.checkId),
    completedAt: timestamp(object.completedAt),
  };
  if (object.resultKind === 'worker_timeout') {
    if (
      Object.hasOwn(object, 'httpStatus') ||
      Object.hasOwn(object, 'durationMs')
    )
      return fail();
    return { ...fact, resultKind: 'worker_timeout' };
  }
  const durationMs = integer(object.durationMs, 0, 20000);
  if (object.resultKind === 'http_response')
    return {
      ...fact,
      resultKind: 'http_response',
      durationMs,
      httpStatus: integer(object.httpStatus, 100, 599),
    };
  if (Object.hasOwn(object, 'httpStatus')) return fail();
  switch (object.resultKind) {
    case 'dns_error':
    case 'policy_rejected':
    case 'timeout':
    case 'connect_error':
    case 'tls_error':
    case 'protocol_error':
    case 'internal_error':
      return { ...fact, resultKind: object.resultKind, durationMs };
    default:
      return fail();
  }
}
export function decodeAvailability(value: unknown): Availability {
  const object = record(value, ['status', 'reason', 'evaluatedAt', 'evidence']);
  const evaluatedAt = timestamp(object.evaluatedAt);
  if (object.reason === 'no_result') {
    if (object.status !== 'unknown' || Object.hasOwn(object, 'evidence'))
      return fail();
    return { status: 'unknown', reason: 'no_result', evaluatedAt };
  }
  const proof = evidence(object.evidence);
  if (object.status === 'available' && object.reason === 'successful_response')
    return {
      status: 'available',
      reason: 'successful_response',
      evaluatedAt,
      evidence: proof,
    };
  if (
    object.status === 'unavailable' &&
    (object.reason === 'unexpected_http_status' ||
      object.reason === 'probe_failure' ||
      object.reason === 'recovering')
  )
    return {
      status: 'unavailable',
      reason: object.reason,
      evaluatedAt,
      evidence: proof,
    };
  if (object.status === 'unknown') {
    switch (object.reason) {
      case 'policy_rejected':
      case 'execution_failure':
      case 'stale_result':
      case 'future_result':
      case 'awaiting_confirmation':
        return {
          status: 'unknown',
          reason: object.reason,
          evaluatedAt,
          evidence: proof,
        };
    }
  }
  return fail();
}

export function decodeMonitorHistoryPage(value: unknown): MonitorHistoryPage {
  const page = record(value, ['items', 'nextCursor']);
  if (!Array.isArray(page.items) || page.items.length > 50) return fail();
  const items = page.items.map((item) => decodeLatestResult(item));
  const seen = new Set<string>();
  for (const item of items) {
    if (seen.has(item.checkId)) return fail();
    seen.add(item.checkId);
  }
  if (
    page.nextCursor !== null &&
    (typeof page.nextCursor !== 'string' ||
      !/^[A-Za-z0-9_-]{88}$/.test(page.nextCursor))
  )
    return fail();
  if (items.length === 0 && page.nextCursor !== null) return fail();
  return { items, nextCursor: page.nextCursor };
}

export function decodeIncident(value: unknown): MonitorIncident {
  const object = record(value, [
    'incidentId',
    'openedAt',
    'resolvedAt',
    'openingReason',
    'openedByCheckId',
    'resolvedByCheckId',
  ]);
  const incidentId = uuid(object.incidentId);
  const openedAt = timestamp(object.openedAt);
  if (
    object.openingReason !== 'unexpected_http_status' &&
    object.openingReason !== 'probe_failure'
  )
    return fail();
  const incident: MonitorIncident = {
    incidentId,
    openedAt,
    openingReason: object.openingReason,
  };
  if (Object.hasOwn(object, 'openedByCheckId'))
    incident.openedByCheckId = uuid(object.openedByCheckId);
  if (Object.hasOwn(object, 'resolvedAt')) {
    const resolvedAt = timestamp(object.resolvedAt);
    if (new Date(resolvedAt).getTime() < new Date(openedAt).getTime())
      return fail();
    incident.resolvedAt = resolvedAt;
  }
  if (Object.hasOwn(object, 'resolvedByCheckId')) {
    if (!Object.hasOwn(object, 'resolvedAt')) return fail();
    incident.resolvedByCheckId = uuid(object.resolvedByCheckId);
  }
  return incident;
}

export function decodeIncidentPage(value: unknown): MonitorIncidentPage {
  const page = record(value, ['items', 'nextCursor']);
  if (!Array.isArray(page.items) || page.items.length > 50) return fail();
  const items = page.items.map((item) => decodeIncident(item));
  const seen = new Set<string>();
  for (const item of items) {
    if (seen.has(item.incidentId)) return fail();
    seen.add(item.incidentId);
  }
  if (
    page.nextCursor !== null &&
    (typeof page.nextCursor !== 'string' ||
      !/^[A-Za-z0-9_-]{88}$/.test(page.nextCursor))
  )
    return fail();
  if (items.length === 0 && page.nextCursor !== null) return fail();
  return { items, nextCursor: page.nextCursor };
}

export function decodeOpenIncident(value: unknown): MonitorOpenIncident {
  const object = record(value, [
    'incidentId',
    'monitorId',
    'openedAt',
    'openingReason',
  ]);
  for (const key of ['incidentId', 'monitorId', 'openedAt', 'openingReason']) {
    if (!Object.hasOwn(object, key)) return fail();
  }
  const incidentId = uuid(object.incidentId);
  const monitorId = uuid(object.monitorId);
  const openedAt = timestamp(object.openedAt);
  if (
    object.openingReason !== 'unexpected_http_status' &&
    object.openingReason !== 'probe_failure'
  )
    return fail();
  return {
    incidentId,
    monitorId,
    openedAt,
    openingReason: object.openingReason,
  };
}

export function decodeOpenIncidentPage(
  value: unknown,
): MonitorOpenIncidentPage {
  const page = record(value, ['items', 'nextCursor']);
  if (!Array.isArray(page.items) || page.items.length > 50) return fail();
  const items = page.items.map((item) => decodeOpenIncident(item));
  const seen = new Set<string>();
  for (const item of items) {
    if (seen.has(item.incidentId)) return fail();
    seen.add(item.incidentId);
  }
  if (
    page.nextCursor !== null &&
    (typeof page.nextCursor !== 'string' ||
      !/^[A-Za-z0-9_-]{88}$/.test(page.nextCursor))
  )
    return fail();
  if (items.length === 0 && page.nextCursor !== null) return fail();
  return { items, nextCursor: page.nextCursor };
}

export function decodeSystemStatus(value: unknown): SystemStatus {
  const object = record(value, ['status', 'apiVersion', 'schemaCompatibility']);
  for (const key of ['status', 'apiVersion', 'schemaCompatibility']) {
    if (!Object.hasOwn(object, key)) return fail();
  }
  if (object.status !== 'ready' && object.status !== 'not_ready') return fail();
  if (
    typeof object.apiVersion !== 'string' ||
    !/^[0-9]+\.[0-9]+\.[0-9]+$/.test(object.apiVersion)
  )
    return fail();
  if (
    object.schemaCompatibility !== 'compatible' &&
    object.schemaCompatibility !== 'incompatible'
  )
    return fail();
  return {
    status: object.status,
    apiVersion: object.apiVersion,
    schemaCompatibility: object.schemaCompatibility,
  };
}

export function decodeSessionUser(value: unknown): SessionUser {
  const object = record(value, ['id', 'username', 'role']);
  for (const key of ['id', 'username', 'role']) {
    if (!Object.hasOwn(object, key)) return fail();
  }
  const id = uuid(object.id);
  if (
    typeof object.username !== 'string' ||
    object.username.length === 0 ||
    object.username.length > 64
  )
    return fail();
  if (
    object.role !== 'admin' &&
    object.role !== 'operator' &&
    object.role !== 'viewer'
  )
    return fail();
  return {
    id,
    username: object.username,
    role: object.role,
  };
}

export function decodeUserAdminView(value: unknown): UserAdminView {
  const object = record(value, [
    'id',
    'username',
    'role',
    'disabled',
    'createdAt',
  ]);
  for (const key of ['id', 'username', 'role', 'disabled', 'createdAt']) {
    if (!Object.hasOwn(object, key)) return fail();
  }
  const id = uuid(object.id);
  if (
    typeof object.username !== 'string' ||
    object.username.length === 0 ||
    object.username.length > 64
  )
    return fail();
  if (
    object.role !== 'admin' &&
    object.role !== 'operator' &&
    object.role !== 'viewer'
  )
    return fail();
  if (typeof object.disabled !== 'boolean') return fail();
  const createdAt = timestamp(object.createdAt);
  return {
    id,
    username: object.username,
    role: object.role,
    disabled: object.disabled,
    createdAt,
  };
}

export function decodeUserListPage(value: unknown): UserListPage {
  const page = record(value, ['items']);
  if (!Object.hasOwn(page, 'items')) return fail();
  if (!Array.isArray(page.items) || page.items.length > 10000) return fail();
  const items = page.items.map((item) => decodeUserAdminView(item));
  const seen = new Set<string>();
  for (const item of items) {
    if (seen.has(item.id)) return fail();
    seen.add(item.id);
  }
  return { items };
}
