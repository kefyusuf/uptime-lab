#!/usr/bin/env node

import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { isDeepStrictEqual } from 'node:util';

const checkerPath = fileURLToPath(new URL('./check-public-contract.mjs', import.meta.url));
const tempRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'uptime-lab-contract-'));
process.on('exit', () => fs.rmSync(tempRoot, { recursive: true, force: true }));

let passed = 0;
let failed = 0;

function problemResponse() {
  return {
    description: 'Problem.',
    content: {
      'application/problem+json': {
        schema: { $ref: '#/components/schemas/Problem' },
      },
    },
  };
}

function canonicalPublicFixtures() {
  return {
    ...inventoryFixtures(),
    'monitor-scheduling-active.json': { state: 'active' },
    'monitor-scheduling-paused.json': { state: 'paused' },
    'monitor-delete-confirmed.json': {},
    'open-incidents-page.json': {
      items: [
        {
          incidentId: '018f22d3-1d6a-7cc0-a37b-46fc3faff001',
          monitorId: '018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2',
          openedAt: '2026-11-01T12:00:00.123456Z',
          openingReason: 'unexpected_http_status',
        },
      ],
      nextCursor: null,
    },
    'open-incidents-empty.json': { items: [], nextCursor: null },
    'system-status-ready.json': {
      status: 'ready',
      apiVersion: '0.1.0',
      schemaCompatibility: 'compatible',
    },
    'auth-session-user.json': {
      id: '018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2',
      username: 'operator1',
      role: 'operator',
    },
    'admin-user.json': {
      id: '018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2',
      username: 'operator1',
      role: 'operator',
      disabled: false,
      createdAt: '2026-11-01T12:00:00.123456Z',
    },
    'admin-user-list.json': {
      items: [
        {
          id: '018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2',
          username: 'operator1',
          role: 'operator',
          disabled: false,
          createdAt: '2026-11-01T12:00:00.123456Z',
        },
      ],
    },
    'system-status-not-ready.json': {
      status: 'not_ready',
      apiVersion: '0.1.0',
      schemaCompatibility: 'incompatible',
    },
    'monitor-delete-unknown.json': {
      type: 'about:blank',
      title: 'Not Found',
      status: 404,
      detail: 'The monitor was not found.',
    },
    'monitor-history-empty.json': { items: [], nextCursor: null },
    'monitor-target-edited.json': {
      id: 'aa29443e-c597-4e7b-9202-a4762e0e04c0',
      targetUrl: 'https://example.com/edited-target',
      createdAt: '2026-11-01T12:00:00.123456Z',
    },
    'monitor-target-edit-unknown.json': {
      type: 'about:blank',
      title: 'Not Found',
      status: 404,
      detail: 'The monitor was not found.',
    },
    'monitor-target-edit-invalid.json': {
      type: 'about:blank',
      title: 'Unprocessable Content',
      status: 422,
      detail: 'The request content violates the monitor contract.',
    },
    'monitor-history-page.json': (() => {
      const checkId = '7d9b2eb0-52bb-4dd7-8934-c5ce30d5c675';
      const completedAt = '2026-11-01T12:00:00.123456Z';
      return {
        items: [
          {
            checkId,
            resultKind: 'http_response',
            httpStatus: 204,
            durationMs: 123,
            completedAt,
          },
        ],
        nextCursor: Buffer.from('2|' + completedAt + '|' + checkId).toString(
          'base64url',
        ),
      };
    })(),
    'monitor-history-continuation.json': {
      items: [
        {
          checkId: 'aa29443e-c597-4e7b-9202-a4762e0e04c0',
          resultKind: 'policy_rejected',
          durationMs: 5,
          completedAt: '2026-11-01T11:59:00Z',
        },
      ],
      nextCursor: null,
    },
    ...availabilityFixtures(),
    'latest-result-http-response.json': {
      checkId: '7d9b2eb0-52bb-4dd7-8934-c5ce30d5c675',
      resultKind: 'http_response',
      httpStatus: 204,
      durationMs: 123,
      completedAt: '2026-09-29T12:00:00Z',
    },
    'latest-result-failure.json': {
      checkId: 'aa29443e-c597-4e7b-9202-a4762e0e04c0',
      resultKind: 'policy_rejected',
      durationMs: 0,
      completedAt: '2026-09-29T12:00:01Z',
    },
    'latest-result-worker-timeout.json': {
      checkId: '6d1276e6-f3f7-4897-91a7-20673a5cc277',
      resultKind: 'worker_timeout',
      completedAt: '2026-09-29T12:00:20Z',
    },
    ...incidentFixtures(),
  };
}

function validDocument({ withIncidents = true } = {}) {
  const document = {
    openapi: '3.1.2',
    info: {
      title: 'uptime-lab Public API',
      version: '0.1.0',
    },
    paths: {
      '/monitors': {
        post: {
          operationId: 'registerMonitor',
          requestBody: {
            required: true,
            content: {
              'application/json': {
                schema: { $ref: '#/components/schemas/CreateMonitorRequest' },
              },
            },
          },
          responses: {
            '201': {
              description: 'Created.',
              headers: {
                Location: {
                  schema: { type: 'string', format: 'uri-reference' },
                },
              },
              content: {
                'application/json': {
                  schema: { $ref: '#/components/schemas/Monitor' },
                },
              },
            },
            '400': problemResponse(),
            '403': problemResponse(),
            '413': problemResponse(),
            '415': problemResponse(),
            '422': problemResponse(),
            '500': problemResponse(),
          },
        },
      },
      '/monitors/{monitorId}': {
        get: {
          operationId: 'getMonitor',
          parameters: [
            {
              name: 'monitorId',
              in: 'path',
              required: true,
              schema: { type: 'string', format: 'uuid' },
            },
          ],
          responses: {
            '200': {
              description: 'Found.',
              content: {
                'application/json': {
                  schema: { $ref: '#/components/schemas/Monitor' },
                },
              },
            },
            '400': problemResponse(),
            '404': problemResponse(),
            '500': problemResponse(),
          },
        },
      },
      '/monitors/{monitorId}/latest-result': {
        get: {
          operationId: 'getLatestCheckResult',
          parameters: [
            {
              name: 'monitorId',
              in: 'path',
              required: true,
              schema: { type: 'string', format: 'uuid' },
            },
          ],
          responses: {
            '200': {
              description: 'Latest result.',
              content: {
                'application/json': {
                  schema: { $ref: '#/components/schemas/LatestCheckResult' },
                },
              },
            },
            '204': { description: 'No terminal result.' },
            '405': problemResponse(),
            '400': problemResponse(),
            '404': problemResponse(),
            '500': problemResponse(),
          },
        },
      },
    },
    components: {
      schemas: {
        CreateMonitorRequest: {
          type: 'object',
          additionalProperties: false,
          required: ['targetUrl'],
          properties: {
            targetUrl: { type: 'string' },
          },
        },
        Monitor: {
          type: 'object',
          additionalProperties: false,
          required: ['id', 'targetUrl', 'createdAt'],
          properties: {
            id: {
              type: 'string',
              format: 'uuid',
              description: 'Stable monitor UUID.',
            },
            targetUrl: { type: 'string' },
            createdAt: { type: 'string', format: 'date-time' },
          },
        },
        LatestCheckResult: {
          oneOf: [
            { $ref: '#/components/schemas/LatestHTTPResponseResult' },
            { $ref: '#/components/schemas/LatestFailureResult' },
            { $ref: '#/components/schemas/LatestWorkerTimeoutResult' },
          ],
        },
        LatestHTTPResponseResult: {
          type: 'object',
          additionalProperties: false,
          required: ['checkId', 'resultKind', 'httpStatus', 'durationMs', 'completedAt'],
          properties: {
            checkId: { type: 'string', format: 'uuid' },
            resultKind: { type: 'string', const: 'http_response' },
            httpStatus: { type: 'integer', minimum: 100, maximum: 599 },
            durationMs: { type: 'integer', minimum: 0, maximum: 20000 },
            completedAt: { type: 'string', format: 'date-time' },
          },
        },
        LatestFailureResult: {
          type: 'object',
          additionalProperties: false,
          required: ['checkId', 'resultKind', 'durationMs', 'completedAt'],
          properties: {
            checkId: { type: 'string', format: 'uuid' },
            resultKind: {
              type: 'string',
              enum: [
                'dns_error',
                'policy_rejected',
                'timeout',
                'connect_error',
                'tls_error',
                'protocol_error',
                'internal_error',
              ],
            },
            durationMs: { type: 'integer', minimum: 0, maximum: 20000 },
            completedAt: { type: 'string', format: 'date-time' },
          },
        },
        LatestWorkerTimeoutResult: {
          type: 'object',
          additionalProperties: false,
          required: ['checkId', 'resultKind', 'completedAt'],
          properties: {
            checkId: { type: 'string', format: 'uuid' },
            resultKind: { type: 'string', const: 'worker_timeout' },
            completedAt: { type: 'string', format: 'date-time' },
          },
        },
        Problem: {
          type: 'object',
          required: ['type', 'title', 'status'],
          properties: {
            type: { type: 'string', format: 'uri-reference' },
            title: { type: 'string' },
            status: { type: 'integer', minimum: 100, maximum: 599 },
            detail: { type: 'string' },
            instance: { type: 'string', format: 'uri-reference' },
          },
        },
      },
    },
  };
  document.paths['/monitors/{monitorId}/availability'] = availabilityPath();
  Object.assign(document.components.schemas, availabilitySchemas());
  document.paths['/monitors'].get = inventoryOperation();
  document.components.schemas.MonitorInventoryPage = inventorySchema();
  document.components.schemas.MonitorScheduling = { type: 'object', additionalProperties: false, required: ['state'], properties: { state: { type: 'string', enum: ['active', 'paused'] } } };
  document.paths['/monitors/{monitorId}/scheduling'] = schedulingPath();
  document.paths['/monitors/{monitorId}'].delete = deletionOperation();
  document.paths['/monitors/{monitorId}/history'] = { get: historyOperation() };
  document.paths['/monitors/{monitorId}'].patch = targetEditOperation();
  document.components.schemas.MonitorTargetEditRequest = {
    type: 'object',
    additionalProperties: false,
    required: ['targetUrl'],
    properties: { targetUrl: { type: 'string' } },
  };
  document.components.schemas.MonitorHistoryEntry = {
    oneOf: [
      { $ref: '#/components/schemas/LatestHTTPResponseResult' },
      { $ref: '#/components/schemas/LatestFailureResult' },
      { $ref: '#/components/schemas/LatestWorkerTimeoutResult' },
    ],
  };
  document.components.schemas.MonitorHistoryPage = {
    type: 'object',
    additionalProperties: false,
    required: ['items', 'nextCursor'],
    properties: {
      items: {
        type: 'array',
        maxItems: 50,
        items: { $ref: '#/components/schemas/MonitorHistoryEntry' },
      },
      nextCursor: {
        type: ['string', 'null'],
        minLength: 88,
        maxLength: 88,
        pattern: '^[A-Za-z0-9_-]{88}$',
      },
    },
    allOf: [
      {
        if: { properties: { items: { maxItems: 0 } } },
        then: { properties: { nextCursor: { const: null } } },
      },
    ],
  };
  if (withIncidents) {
    document.paths['/monitors/{monitorId}/incidents'] = { get: incidentsOperation() };
    Object.assign(document.components.schemas, incidentSchemas());
  }
  document.paths['/incidents'] = { get: openIncidentsOperation() };
  document.paths['/system/status'] = { get: systemStatusOperation() };
  document.paths['/auth/login'] = { post: loginOperation() };
  document.paths['/auth/logout'] = { post: logoutOperation() };
  document.paths['/auth/me'] = { get: meOperation() };
  document.paths['/admin/users'] = { get: listUsersOperation(), post: createUserOperation() };
  document.paths['/admin/users/{userId}/role'] = { patch: setUserRoleOperation() };
  document.paths['/admin/users/{userId}/disabled'] = { patch: setUserDisabledOperation() };
  document.paths['/admin/users/{userId}'] = { delete: deleteUserOperation() };
  Object.assign(document.components.schemas, identitySchemas());
  document.components.schemas.SystemStatus = {
    type: 'object',
    additionalProperties: false,
    required: ['status', 'apiVersion', 'schemaCompatibility'],
    properties: {
      status: { type: 'string', enum: ['ready', 'not_ready'] },
      apiVersion: { type: 'string', pattern: '^[0-9]+\\.[0-9]+\\.[0-9]+$' },
      schemaCompatibility: { type: 'string', enum: ['compatible', 'incompatible'] },
    },
  };
  Object.assign(document.components.schemas, openIncidentSchemas());
  document.components.securitySchemes = {
    bearerAuth: { type: 'http', scheme: 'bearer' },
    cookieAuth: { type: 'apiKey', in: 'cookie', name: 'uptime_lab_session' },
  };
  for (const pathItem of Object.values(document.paths)) {
    for (const operation of Object.values(pathItem)) {
      operation.security = [{ cookieAuth: [] }, { bearerAuth: [] }];
      operation.responses['401'] = {
        ...problemResponse(),
        headers: {
          'WWW-Authenticate': { schema: { type: 'string', const: 'Bearer' } },
          'Cache-Control': { schema: { type: 'string', const: 'no-store' } },
        },
      };
    }
  }
  document.paths['/auth/login'].post.security = [];
  return document;
}

function identityResponses(entries) {
  const responses = {};
  for (const [code, value] of Object.entries(entries)) responses[code] = value;
  for (const response of Object.values(responses)) {
    response.headers = {
      ...response.headers,
      'Cache-Control': { schema: { type: 'string', const: 'no-store' } },
    };
  }
  return responses;
}

function identityProblem(statuses) {
  const out = {};
  for (const code of statuses) out[code] = problemResponse();
  return out;
}

function loginOperation() {
  const responses = identityResponses({
    '200': {
      description: 'Authenticated.',
      content: {
        'application/json': {
          schema: { $ref: '#/components/schemas/SessionUser' },
        },
      },
    },
    ...identityProblem(['400', '401', '500']),
    '429': {
      ...problemResponse(),
      headers: { 'Retry-After': { schema: { type: 'integer' } } },
    },
    '405': {
      ...problemResponse(),
      headers: { Allow: { schema: { type: 'string', const: 'POST' } } },
    },
  });
  return {
    operationId: 'login',
    'x-max-request-body-bytes': 4096,
    requestBody: {
      required: true,
      content: {
        'application/json': {
          schema: { $ref: '#/components/schemas/LoginRequest' },
        },
      },
    },
    responses,
  };
}

function logoutOperation() {
  return {
    operationId: 'logout',
    responses: identityResponses({
      '204': { description: 'Logged out.' },
      ...identityProblem(['401', '500']),
      '405': {
        ...problemResponse(),
        headers: { Allow: { schema: { type: 'string', const: 'POST' } } },
      },
    }),
  };
}

function meOperation() {
  return {
    operationId: 'getCurrentIdentity',
    responses: identityResponses({
      '200': {
        description: 'Identity.',
        content: {
          'application/json': {
            schema: { $ref: '#/components/schemas/SessionUser' },
          },
        },
      },
      ...identityProblem(['401', '500']),
      '405': {
        ...problemResponse(),
        headers: { Allow: { schema: { type: 'string', const: 'GET' } } },
      },
    }),
  };
}

const userIdParameter = [
  {
    name: 'userId',
    in: 'path',
    required: true,
    schema: { type: 'string', format: 'uuid' },
  },
];

function listUsersOperation() {
  return {
    operationId: 'listUsers',
    responses: identityResponses({
      '200': {
        description: 'Users.',
        content: {
          'application/json': {
            schema: { $ref: '#/components/schemas/UserListPage' },
          },
        },
      },
      ...identityProblem(['401', '403', '500']),
      '405': {
        ...problemResponse(),
        headers: {
          Allow: { schema: { type: 'string', const: 'GET, POST' } },
        },
      },
    }),
  };
}

function createUserOperation() {
  return {
    operationId: 'createUser',
    'x-max-request-body-bytes': 4096,
    requestBody: {
      required: true,
      content: {
        'application/json': {
          schema: { $ref: '#/components/schemas/CreateUserRequest' },
        },
      },
    },
    responses: identityResponses({
      '201': {
        description: 'Created.',
        content: {
          'application/json': {
            schema: { $ref: '#/components/schemas/UserAdminView' },
          },
        },
      },
      ...identityProblem(['400', '401', '403', '409', '500']),
      '405': {
        ...problemResponse(),
        headers: {
          Allow: { schema: { type: 'string', const: 'GET, POST' } },
        },
      },
    }),
  };
}

function setUserRoleOperation() {
  return {
    operationId: 'setUserRole',
    'x-max-request-body-bytes': 4096,
    parameters: userIdParameter,
    requestBody: {
      required: true,
      content: {
        'application/json': {
          schema: { $ref: '#/components/schemas/SetUserRoleRequest' },
        },
      },
    },
    responses: identityResponses({
      '200': {
        description: 'Updated.',
        content: {
          'application/json': {
            schema: { $ref: '#/components/schemas/UserAdminView' },
          },
        },
      },
      ...identityProblem(['400', '401', '403', '404', '409', '500']),
      '405': {
        ...problemResponse(),
        headers: { Allow: { schema: { type: 'string', const: 'PATCH' } } },
      },
    }),
  };
}

function setUserDisabledOperation() {
  return {
    operationId: 'setUserDisabled',
    'x-max-request-body-bytes': 4096,
    parameters: userIdParameter,
    requestBody: {
      required: true,
      content: {
        'application/json': {
          schema: {
            $ref: '#/components/schemas/SetUserDisabledRequest',
          },
        },
      },
    },
    responses: identityResponses({
      '200': {
        description: 'Updated.',
        content: {
          'application/json': {
            schema: { $ref: '#/components/schemas/UserAdminView' },
          },
        },
      },
      ...identityProblem(['400', '401', '403', '404', '409', '500']),
      '405': {
        ...problemResponse(),
        headers: { Allow: { schema: { type: 'string', const: 'PATCH' } } },
      },
    }),
  };
}

function deleteUserOperation() {
  return {
    operationId: 'deleteUser',
    parameters: userIdParameter,
    responses: identityResponses({
      '204': { description: 'Deleted.' },
      ...identityProblem(['400', '401', '403', '404', '409', '500']),
      '405': {
        ...problemResponse(),
        headers: {
          Allow: { schema: { type: 'string', const: 'DELETE' } },
        },
      },
    }),
  };
}

function identitySchemas() {
  const role = {
    type: 'string',
    enum: ['admin', 'operator', 'viewer'],
  };
  return {
    LoginRequest: {
      type: 'object',
      additionalProperties: false,
      required: ['username', 'password'],
      properties: {
        username: { type: 'string' },
        password: { type: 'string', format: 'password' },
      },
    },
    SessionUser: {
      type: 'object',
      additionalProperties: false,
      required: ['id', 'username', 'role'],
      properties: {
        id: { type: 'string', format: 'uuid' },
        username: { type: 'string' },
        role,
      },
    },
    CreateUserRequest: {
      type: 'object',
      additionalProperties: false,
      required: ['username', 'password', 'role'],
      properties: {
        username: { type: 'string' },
        password: { type: 'string', format: 'password' },
        role,
      },
    },
    SetUserRoleRequest: {
      type: 'object',
      additionalProperties: false,
      required: ['role'],
      properties: { role },
    },
    SetUserDisabledRequest: {
      type: 'object',
      additionalProperties: false,
      required: ['disabled'],
      properties: { disabled: { type: 'boolean' } },
    },
    UserAdminView: {
      type: 'object',
      additionalProperties: false,
      required: ['id', 'username', 'role', 'disabled', 'createdAt'],
      properties: {
        id: { type: 'string', format: 'uuid' },
        username: { type: 'string' },
        role,
        disabled: { type: 'boolean' },
        createdAt: { type: 'string', format: 'date-time' },
      },
    },
    UserListPage: {
      type: 'object',
      additionalProperties: false,
      required: ['items'],
      properties: {
        items: {
          type: 'array',
          maxItems: 10000,
          items: { $ref: '#/components/schemas/UserAdminView' },
        },
      },
    },
  };
}

function systemStatusOperation() {
  const responses = {
    '200': {
      description: 'Status snapshot.',
      content: {
        'application/json': {
          schema: { $ref: '#/components/schemas/SystemStatus' },
        },
      },
    },
    '400': problemResponse(),
    '500': problemResponse(),
    '405': {
      ...problemResponse(),
      headers: { Allow: { schema: { type: 'string', const: 'GET' } } },
    },
  };
  for (const response of Object.values(responses)) {
    response.headers = {
      ...response.headers,
      'Cache-Control': { schema: { type: 'string', const: 'no-store' } },
    };
  }
  return {
    operationId: 'getSystemStatus',
    'x-max-response-body-bytes': 4096,
    responses,
  };
}

function openIncidentsOperation() {
  const responses = {
    '200': {
      description: 'Open incident page.',
      content: {
        'application/json': {
          schema: { $ref: '#/components/schemas/MonitorOpenIncidentsPage' },
        },
      },
    },
    '400': problemResponse(),
    '500': problemResponse(),
    '405': {
      ...problemResponse(),
      headers: { Allow: { schema: { type: 'string', const: 'GET' } } },
    },
  };
  for (const response of Object.values(responses)) {
    response.headers = {
      ...response.headers,
      'Cache-Control': { schema: { type: 'string', const: 'no-store' } },
    };
  }
  return {
    operationId: 'listOpenIncidents',
    'x-max-response-body-bytes': 245760,
    parameters: [
      {
        name: 'limit',
        in: 'query',
        required: false,
        schema: { type: 'integer', minimum: 1, maximum: 50, default: 20 },
      },
      {
        name: 'cursor',
        in: 'query',
        required: false,
        schema: {
          type: 'string',
          minLength: 88,
          maxLength: 88,
          pattern: '^[A-Za-z0-9_-]{88}$',
        },
      },
    ],
    responses,
  };
}

function openIncidentSchemas() {
  return {
    MonitorOpenIncident: {
      type: 'object',
      additionalProperties: false,
      required: ['incidentId', 'monitorId', 'openedAt', 'openingReason'],
      properties: {
        incidentId: { type: 'string', format: 'uuid' },
        monitorId: { type: 'string', format: 'uuid' },
        openedAt: { type: 'string', format: 'date-time' },
        openingReason: { type: 'string', enum: ['unexpected_http_status', 'probe_failure'] },
      },
    },
    MonitorOpenIncidentsPage: {
      type: 'object',
      additionalProperties: false,
      required: ['items', 'nextCursor'],
      properties: {
        items: {
          type: 'array',
          maxItems: 50,
          items: { $ref: '#/components/schemas/MonitorOpenIncident' },
        },
        nextCursor: {
          type: ['string', 'null'],
          minLength: 88,
          maxLength: 88,
          pattern: '^[A-Za-z0-9_-]{88}$',
        },
      },
      allOf: [
        {
          if: { properties: { items: { maxItems: 0 } } },
          then: { properties: { nextCursor: { const: null } } },
        },
      ],
    },
  };
}

function incidentsOperation() {
  const responses = {
    '200': {
      description: 'Incident page.',
      content: {
        'application/json': {
          schema: { $ref: '#/components/schemas/MonitorIncidentPage' },
        },
      },
    },
    '400': problemResponse(),
    '404': problemResponse(),
    '500': problemResponse(),
    '405': {
      ...problemResponse(),
      headers: { Allow: { schema: { type: 'string', const: 'GET' } } },
    },
  };
  for (const response of Object.values(responses)) {
    response.headers = {
      ...response.headers,
      'Cache-Control': { schema: { type: 'string', const: 'no-store' } },
    };
  }
  return {
    operationId: 'getMonitorIncidents',
    'x-max-response-body-bytes': 245760,
    parameters: [
      {
        name: 'monitorId',
        in: 'path',
        required: true,
        schema: { type: 'string', format: 'uuid' },
      },
      {
        name: 'limit',
        in: 'query',
        required: false,
        schema: { type: 'integer', minimum: 1, maximum: 50, default: 20 },
      },
      {
        name: 'cursor',
        in: 'query',
        required: false,
        schema: {
          type: 'string',
          minLength: 88,
          maxLength: 88,
          pattern: '^[A-Za-z0-9_-]{88}$',
        },
      },
    ],
    responses,
  };
}

function incidentSchemas() {
  return {
    MonitorIncident: {
      type: 'object',
      additionalProperties: false,
      required: ['incidentId', 'openedAt', 'openingReason'],
      properties: {
        incidentId: { type: 'string', format: 'uuid' },
        openedAt: { type: 'string', format: 'date-time' },
        resolvedAt: { type: 'string', format: 'date-time' },
        openingReason: { type: 'string', enum: ['unexpected_http_status', 'probe_failure'] },
        openedByCheckId: { type: 'string', format: 'uuid' },
        resolvedByCheckId: { type: 'string', format: 'uuid' },
      },
    },
    MonitorIncidentPage: {
      type: 'object',
      additionalProperties: false,
      required: ['items', 'nextCursor'],
      properties: {
        items: {
          type: 'array',
          maxItems: 50,
          items: { $ref: '#/components/schemas/MonitorIncident' },
        },
        nextCursor: {
          type: ['string', 'null'],
          minLength: 88,
          maxLength: 88,
          pattern: '^[A-Za-z0-9_-]{88}$',
        },
      },
      allOf: [
        {
          if: { properties: { items: { maxItems: 0 } } },
          then: { properties: { nextCursor: { const: null } } },
        },
      ],
    },
  };
}

function incidentFixtures() {
  const resolvedIncidentId = '018f22d3-1d6a-7cc0-a37b-46fc3faff002';
  const resolvedOpenedAt = '2026-11-01T11:00:00.123456Z';
  return {
    'incidents-open.json': {
      items: [
        {
          incidentId: '018f22d3-1d6a-7cc0-a37b-46fc3faff001',
          openedAt: '2026-11-01T12:00:00.123456Z',
          openingReason: 'unexpected_http_status',
          openedByCheckId: '7d9b2eb0-52bb-4dd7-8934-c5ce30d5c675',
        },
      ],
      nextCursor: null,
    },
    'incidents-resolved.json': {
      items: [
        {
          incidentId: resolvedIncidentId,
          openedAt: resolvedOpenedAt,
          resolvedAt: '2026-11-01T11:05:00.123456Z',
          openingReason: 'probe_failure',
          openedByCheckId: '7d9b2eb0-52bb-4dd7-8934-c5ce30d5c676',
          resolvedByCheckId: '7d9b2eb0-52bb-4dd7-8934-c5ce30d5c677',
        },
      ],
      nextCursor: Buffer.from('3|' + resolvedOpenedAt + '|' + resolvedIncidentId).toString('base64url'),
    },
    'incidents-null-evidence.json': {
      items: [
        {
          incidentId: '018f22d3-1d6a-7cc0-a37b-46fc3faff003',
          openedAt: '2026-11-01T10:00:00Z',
          openingReason: 'probe_failure',
        },
      ],
      nextCursor: null,
    },
    'incidents-empty-page.json': { items: [], nextCursor: null },
    'incidents-invalid.json': {
      type: 'about:blank',
      title: 'Bad Request',
      status: 400,
      detail: 'The incident query or cursor is invalid.',
    },
  };
}

function historyOperation() {
  const responses = {
    '200': {
      description: 'History page.',
      content: {
        'application/json': {
          schema: { $ref: '#/components/schemas/MonitorHistoryPage' },
        },
      },
    },
    '400': problemResponse(),
    '404': problemResponse(),
    '500': problemResponse(),
    '405': {
      ...problemResponse(),
      headers: { Allow: { schema: { type: 'string', const: 'GET' } } },
    },
  };
  for (const response of Object.values(responses)) {
    response.headers = {
      ...response.headers,
      'Cache-Control': { schema: { type: 'string', const: 'no-store' } },
    };
  }
  return {
    operationId: 'getMonitorHistory',
    'x-max-response-body-bytes': 245760,
    parameters: [
      {
        name: 'monitorId',
        in: 'path',
        required: true,
        schema: { type: 'string', format: 'uuid' },
      },
      {
        name: 'limit',
        in: 'query',
        required: false,
        schema: { type: 'integer', minimum: 1, maximum: 50, default: 20 },
      },
      {
        name: 'cursor',
        in: 'query',
        required: false,
        schema: {
          type: 'string',
          minLength: 88,
          maxLength: 88,
          pattern: '^[A-Za-z0-9_-]{88}$',
        },
      },
    ],
    responses,
  };
}

function targetEditOperation() {
  const responses = {
    '200': {
      description: 'Edited.',
      content: {
        'application/json': { schema: { $ref: '#/components/schemas/Monitor' } },
      },
    },
    '400': problemResponse(),
    '403': problemResponse(),
    '404': problemResponse(),
    '413': problemResponse(),
    '415': problemResponse(),
    '422': problemResponse(),
    '500': problemResponse(),
    '405': {
      ...problemResponse(),
      headers: { Allow: { schema: { type: 'string', const: 'GET, PATCH, DELETE' } } },
    },
  };
  for (const response of Object.values(responses)) {
    response.headers = {
      ...response.headers,
      'Cache-Control': { schema: { type: 'string', const: 'no-store' } },
    };
  }
  return {
    operationId: 'editMonitorTarget',
    'x-max-request-body-bytes': 16384,
    requestBody: {
      required: true,
      content: {
        'application/json': {
          schema: { $ref: '#/components/schemas/MonitorTargetEditRequest' },
        },
      },
    },
    parameters: [
      {
        name: 'monitorId',
        in: 'path',
        required: true,
        schema: { type: 'string', format: 'uuid' },
      },
    ],
    responses,
  };
}

function deletionOperation() {
  const responses = {
    '204': { description: 'Deleted.' },
    '400': problemResponse(),
    '403': problemResponse(),
    '404': problemResponse(),
    '405': { ...problemResponse(), headers: { Allow: { schema: { type: 'string', const: 'GET, PATCH, DELETE' } } } },
    '500': problemResponse(),
  };
  for (const response of Object.values(responses)) {
    response.headers = { ...response.headers, 'Cache-Control': { schema: { type: 'string', const: 'no-store' } } };
  }
  return {
    operationId: 'deleteMonitor',
    parameters: [{ name: 'monitorId', in: 'path', required: true, schema: { type: 'string', format: 'uuid' } }],
    responses,
  };
}

function schedulingPath() {
  const schema = { $ref: '#/components/schemas/MonitorScheduling' };
  const operation = (method) => {
    const responses = { '200': { description: 'Scheduling.', content: { 'application/json': { schema } } }, '400': problemResponse(), '404': problemResponse(), '500': problemResponse(), '405': { ...problemResponse(), headers: { Allow: { schema: { type: 'string', const: 'GET, PUT' } } } } };
    if (method === 'put') Object.assign(responses, { '403': problemResponse(), '413': problemResponse(), '415': problemResponse() });
    for (const response of Object.values(responses)) response.headers = { ...response.headers, 'Cache-Control': { schema: { type: 'string', const: 'no-store' } } };
    return { operationId: method === 'get' ? 'getMonitorScheduling' : 'setMonitorScheduling', parameters: [{ name: 'monitorId', in: 'path', required: true, schema: { type: 'string', format: 'uuid' } }], responses, ...(method === 'put' ? { 'x-max-request-body-bytes': 1024, requestBody: { required: true, content: { 'application/json': { schema } } } } : {}) };
  };
  return { get: operation('get'), put: operation('put') };
}

function inventoryOperation() {
  const responses = {
    '200': { description: 'Page.', content: { 'application/json': { schema: { $ref: '#/components/schemas/MonitorInventoryPage' } } } },
    '400': problemResponse(), '500': problemResponse(),
    '405': { ...problemResponse(), headers: { Allow: { schema: { type: 'string', const: 'GET, POST' } } } },
  };
  for (const response of Object.values(responses)) {
    response.headers = { ...response.headers, 'Cache-Control': { schema: { type: 'string', const: 'no-store' } } };
  }
  return {
    operationId: 'listMonitors', 'x-max-response-body-bytes': 245760, 'x-max-query-bytes': 128,
    parameters: [
      { name: 'limit', in: 'query', required: false, schema: { type: 'integer', minimum: 1, maximum: 50, default: 20 } },
      { name: 'cursor', in: 'query', required: false, schema: { type: 'string', minLength: 88, maxLength: 88, pattern: '^[A-Za-z0-9_-]{88}$' } },
    ], responses,
  };
}

function inventorySchema() {
  return {
    type: 'object', additionalProperties: false, required: ['items', 'nextCursor'],
    properties: {
      items: { type: 'array', maxItems: 50, items: { $ref: '#/components/schemas/Monitor' } },
      nextCursor: { type: ['string', 'null'], minLength: 88, maxLength: 88, pattern: '^[A-Za-z0-9_-]{88}$' },
    },
    allOf: [{ if: { properties: { items: { maxItems: 0 } } }, then: { properties: { nextCursor: { const: null } } } }],
  };
}

function inventoryFixtures() {
  const monitor = { id: '018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2', targetUrl: 'http://web/', createdAt: '2026-10-05T00:00:00.123456Z' };
  const cursor = Buffer.from('1|' + monitor.createdAt + '|' + monitor.id).toString('base64url');
  return {
    'monitor-inventory-page.json': { items: [monitor], nextCursor: cursor },
    'monitor-inventory-empty.json': { items: [], nextCursor: null },
    'monitor-inventory-final.json': { items: [monitor], nextCursor: null },
  };
}

function availabilityPath() {
  const responses = { '200': { description: 'Assessment.', content: { 'application/json': { schema: { $ref: '#/components/schemas/MonitorAvailability' } } } } };
  for (const code of ['400', '404', '405', '500']) responses[code] = problemResponse();
  for (const response of Object.values(responses)) response.headers = { 'Cache-Control': { schema: { type: 'string', const: 'no-store' } } };
  return { get: { operationId: 'getMonitorAvailability', parameters: [{ name: 'monitorId', in: 'path', required: true, schema: { type: 'string', format: 'uuid' } }], responses } };
}

function availabilitySchemas() {
  const variants = [
    ['AvailableMonitorAvailability', 'available', ['successful_response']],
    ['UnavailableMonitorAvailability', 'unavailable', ['unexpected_http_status', 'probe_failure', 'recovering']],
    ['UnknownMonitorAvailability', 'unknown', ['future_result', 'stale_result', 'policy_rejected', 'execution_failure', 'awaiting_confirmation']],
    ['NoResultMonitorAvailability', 'unknown', ['no_result']],
  ];
  const schemas = { MonitorAvailability: { oneOf: variants.map(([name]) => ({ $ref: `#/components/schemas/${name}` })) }, MonitorAvailabilityEvidence: { type: 'object', additionalProperties: false, required: ['checkId', 'completedAt'], properties: { checkId: { type: 'string', format: 'uuid' }, completedAt: { type: 'string', format: 'date-time' } } } };
  for (const [name, status, reasons] of variants) {
    const properties = { status: { type: 'string', const: status }, reason: reasons.length === 1 ? { type: 'string', const: reasons[0] } : { type: 'string', enum: reasons }, evaluatedAt: { type: 'string', format: 'date-time' } };
    if (name !== 'NoResultMonitorAvailability') properties.evidence = { $ref: '#/components/schemas/MonitorAvailabilityEvidence' };
    schemas[name] = { type: 'object', additionalProperties: false, required: Object.keys(properties), properties };
  }
  return schemas;
}

function availabilityFixtures() {
  return Object.fromEntries([
    ['available', 'available', 'successful_response'], ['unavailable-http', 'unavailable', 'unexpected_http_status'],
    ['unavailable-probe', 'unavailable', 'probe_failure'], ['unavailable-recovering', 'unavailable', 'recovering'],
    ['unknown-no-result', 'unknown', 'no_result'],
    ['unknown-stale', 'unknown', 'stale_result'], ['unknown-future', 'unknown', 'future_result'],
    ['unknown-policy', 'unknown', 'policy_rejected'], ['unknown-execution', 'unknown', 'execution_failure'],
    ['unknown-awaiting-confirmation', 'unknown', 'awaiting_confirmation'],
  ].map(([name, status, reason]) => [`availability-${name}.json`, { status, reason, evaluatedAt: '2026-10-02T12:00:00Z', ...(reason === 'no_result' ? {} : { evidence: { checkId: '7d9b2eb0-52bb-4dd7-8934-c5ce30d5c675', completedAt: reason === 'future_result' ? '2026-10-02T12:00:01Z' : reason === 'stale_result' ? '2026-10-02T11:57:59Z' : '2026-10-02T11:59:59Z' } }) }]));
}

function clone(value) {
  return structuredClone(value);
}

function fixtureRoot(name) {
  const root = path.join(tempRoot, name.replace(/[^a-z0-9]+/gi, '-').toLowerCase());
  fs.mkdirSync(path.join(root, 'contracts', 'openapi'), { recursive: true });
  fs.mkdirSync(path.join(root, 'contracts', 'fixtures', 'public'), { recursive: true });
  fs.writeFileSync(path.join(root, 'contracts', 'openapi', 'public.yaml'), 'fixture\n');
  for (const [filename, payload] of Object.entries(canonicalPublicFixtures())) {
    fs.writeFileSync(
      path.join(root, 'contracts', 'fixtures', 'public', filename),
      JSON.stringify(payload),
    );
  }
  return root;
}

function runChecker(name, document, mutateRoot = () => {}) {
  const root = fixtureRoot(name);
  mutateRoot(root);
  const bundle = path.join(root, 'bundle.json');
  fs.writeFileSync(bundle, JSON.stringify(document));
  return spawnSync(process.execPath, [checkerPath, bundle, root], {
    encoding: 'utf8',
  });
}

function pass(name) {
  console.log(`PASS: ${name}`);
  passed += 1;
}

function fail(name, detail) {
  console.error(`FAIL: ${name}: ${detail}`);
  failed += 1;
}

function expectPass(name, mutate = () => {}) {
  const document = clone(validDocument());
  mutate(document);
  const result = runChecker(name, document);
  if (result.status === 0) pass(name);
  else fail(name, result.stderr.trim() || `exit ${result.status}`);
}

function expectReject(name, mutate, expected) {
  const document = clone(validDocument());
  mutate(document);
  const result = runChecker(name, document);
  const output = `${result.stdout}\n${result.stderr}`;
  if (result.status !== 0 && output.includes(expected)) pass(name);
  else fail(name, `expected rejection containing "${expected}", got exit=${result.status}: ${output.trim()}`);
}

function expectFixtureReject(name, filename, mutate, expected) {
  const document = clone(validDocument());
  const result = runChecker(name, document, (root) => {
    const fixturePath = path.join(root, 'contracts', 'fixtures', 'public', filename);
    const payload = JSON.parse(fs.readFileSync(fixturePath, 'utf8'));
    mutate(payload);
    fs.writeFileSync(fixturePath, JSON.stringify(payload));
  });
  const output = `${result.stdout}\n${result.stderr}`;
  if (result.status !== 0 && output.includes(expected)) pass(name);
  else fail(name, `expected fixture rejection containing "${expected}", got exit=${result.status}: ${output.trim()}`);
}

expectPass('canonical fixture passes');
expectReject('schedulingResourceIsClosed', d => { d.components.schemas.MonitorScheduling.additionalProperties = true; }, 'MonitorScheduling');
expectReject('scheduling state enum excludes alternatives', d => { d.components.schemas.MonitorScheduling.properties.state.enum.push('disabled'); }, 'MonitorScheduling.state');
expectReject('schedulingMethodsAndBodyLimitAreExact', d => { d.paths['/monitors/{monitorId}/scheduling'].put['x-max-request-body-bytes'] = 1025; }, 'scheduling body limit');
expectReject('scheduling has no toggle method', d => { d.paths['/monitors/{monitorId}/scheduling'].post = d.paths['/monitors/{monitorId}/scheduling'].put; }, 'scheduling operations');
expectReject('scheduling response cannot cache', d => { delete d.paths['/monitors/{monitorId}/scheduling'].put.responses['500'].headers; }, 'scheduling Cache-Control');
expectReject('schedulingPreservesExistingOperations', d => { delete d.paths['/monitors'].post; }, '/monitors operations');
expectReject('scheduling request is not immutable Monitor', d => { d.paths['/monitors/{monitorId}/scheduling'].put.requestBody.content['application/json'].schema = { $ref: '#/components/schemas/Monitor' }; }, 'scheduling request');
expectFixtureReject('scheduling fixture cannot contain extra data', 'monitor-scheduling-paused.json', f => { f.available = true; }, 'scheduling fixture');

expectReject('deleteOperationIsClosed', d => { d.paths['/monitors/{monitorId}'].delete.responses['204'].content = { 'application/json': { schema: { type: 'object' } } }; }, 'deletion 204 content must be absent');
expectReject('deleteResponsesAreExact', d => { d.paths['/monitors/{monitorId}'].delete.responses['201'] = problemResponse(); }, 'deletion responses');
expectReject('deletion Allow is exact', d => { d.paths['/monitors/{monitorId}'].delete.responses['405'].headers.Allow.schema.const = 'PATCH'; }, 'deletion Allow');
expectReject('delete no-store is required', d => { delete d.paths['/monitors/{monitorId}'].delete.responses['204'].headers; }, 'deletion Cache-Control');
expectReject('delete must not accept a request body', d => { d.paths['/monitors/{monitorId}'].delete.requestBody = { required: true, content: { 'application/json': { schema: { $ref: '#/components/schemas/MonitorScheduling' } } } }; }, 'deletion must not accept a request body');
expectReject('delete operationId is exact', d => { d.paths['/monitors/{monitorId}'].delete.operationId = 'removeMonitor'; }, 'deletion operationId must be deleteMonitor');
expectReject('delete has no extra method', d => { d.paths['/monitors/{monitorId}'].head = d.paths['/monitors/{monitorId}'].delete; }, '/monitors/{monitorId} operations');
expectReject('deletePreservesExistingOperations', d => { delete d.paths['/monitors/{monitorId}'].delete; }, '/monitors/{monitorId} operations');
expectFixtureReject('delete confirmed fixture must be empty', 'monitor-delete-confirmed.json', f => { f.removed = true; }, 'deletion confirmed fixture');
expectFixtureReject('delete unknown fixture status fails', 'monitor-delete-unknown.json', f => { f.status = 500; }, 'deletion unknown fixture status');
expectReject('editOperationIsClosed', d => { d.components.schemas.MonitorTargetEditRequest.additionalProperties = true; }, 'MonitorTargetEditRequest.additionalProperties');
expectReject('edit request requires targetUrl', d => { d.components.schemas.MonitorTargetEditRequest.required = []; }, 'MonitorTargetEditRequest.required');
expectReject('editResponsesAreExact', d => { d.paths['/monitors/{monitorId}'].patch.responses['201'] = problemResponse(); }, 'target edit responses');
expectReject('edit Allow is exact', d => { d.paths['/monitors/{monitorId}'].patch.responses['405'].headers.Allow.schema.const = 'PATCH'; }, 'target edit Allow');
expectReject('edit budget is exact', d => { d.paths['/monitors/{monitorId}'].patch['x-max-request-body-bytes'] = 65536; }, 'target edit body budget');
expectReject('edit no-store is required', d => { delete d.paths['/monitors/{monitorId}'].patch.responses['500'].headers; }, 'target edit Cache-Control');
expectReject('editPreservesExistingOperations', d => { delete d.paths['/monitors/{monitorId}'].patch; }, '/monitors/{monitorId} operations');
expectReject('edit operationId is exact', d => { d.paths['/monitors/{monitorId}'].patch.operationId = 'editTarget'; }, 'target edit operationId must be editMonitorTarget');
expectFixtureReject('target edit unknown fixture status fails', 'monitor-target-edit-unknown.json', f => { f.status = 500; }, 'target edit unknown fixture status');
expectFixtureReject('target edited fixture shape fails', 'monitor-target-edited.json', f => { f.extra = 1; }, 'target edited fixture');

expectReject('historyOperationIsClosed', d => { d.components.schemas.MonitorHistoryPage.additionalProperties = true; }, 'MonitorHistoryPage.additionalProperties');
expectReject('historyResponsesAreExact', d => { d.paths['/monitors/{monitorId}/history'].get.responses['204'] = {}; }, 'history responses');
expectReject('historyQueryBoundsAreExact', d => { d.paths['/monitors/{monitorId}/history'].get.parameters[1].schema.maximum = 51; }, 'history limit');
expectReject('history default limit is exact', d => { d.paths['/monitors/{monitorId}/history'].get.parameters[1].schema.default = 50; }, 'history limit');
expectReject('history cursor schema is exact', d => { d.paths['/monitors/{monitorId}/history'].get.parameters[2].schema.maxLength = 89; }, 'history cursor');
expectReject('history body budget is exact', d => { d.paths['/monitors/{monitorId}/history'].get['x-max-response-body-bytes'] = 262144; }, 'history body budget');
expectReject('history method set is exact', d => { d.paths['/monitors/{monitorId}/history'].head = d.paths['/monitors/{monitorId}/history'].get; }, '/monitors/{monitorId}/history operations');
expectReject('historyPreservesExistingOperations', d => { delete d.paths['/monitors/{monitorId}/history'].get; }, '/monitors/{monitorId}/history operations');
expectReject('history no-store is required', d => { delete d.paths['/monitors/{monitorId}/history'].get.responses['500'].headers; }, 'history 500 Cache-Control');
expectReject('history Allow is exact', d => { d.paths['/monitors/{monitorId}/history'].get.responses['405'].headers.Allow.schema.const = 'GET, POST'; }, 'history 405 Allow');
expectReject('history status set is exact', d => { d.paths['/monitors/{monitorId}/history'].get.responses['404'] = problemResponse(); delete d.paths['/monitors/{monitorId}/history'].get.responses['404'].headers; }, 'history 404 Cache-Control');
expectReject('history empty continuation schema', d => { delete d.components.schemas.MonitorHistoryPage.allOf; }, 'history empty continuation rule');
expectReject('history item cap is exact', d => { d.components.schemas.MonitorHistoryPage.properties.items.maxItems = 51; }, 'history items cap');
expectReject('history entry schema target fails', d => { d.components.schemas.MonitorHistoryPage.properties.items.items = { $ref: '#/components/schemas/Monitor' }; }, 'history item');
expectFixtureReject('history empty cannot continue', 'monitor-history-empty.json', f => { f.nextCursor = 'A'.repeat(88); }, 'history empty continuation');
expectFixtureReject('history duplicate check IDs rejected', 'monitor-history-page.json', f => { f.items.push({ ...f.items[0] }); }, 'history duplicate check ID');
expectFixtureReject('history continuation names included key', 'monitor-history-page.json', f => { f.nextCursor = Buffer.from('2|2026-11-01T12:00:00.123456Z|aa29443e-c597-4e7b-9202-a4762e0e04c0').toString('base64url'); }, 'history continuation key');
expectFixtureReject('history worker timeout cannot expose status', 'monitor-history-continuation.json', f => { f.items[0].resultKind = 'worker_timeout'; f.items[0].httpStatus = 204; delete f.items[0].durationMs; }, 'history worker timeout shape');

expectReject('inventoryEnvelopeIsClosed', d => { d.components.schemas.MonitorInventoryPage.additionalProperties = true; }, 'MonitorInventoryPage.additionalProperties');
expectReject('inventory nextCursor is required', d => { d.components.schemas.MonitorInventoryPage.required = ['items']; }, 'MonitorInventoryPage.required');
expectReject('inventoryQueryBoundsAreExact', d => { d.paths['/monitors'].get.parameters[0].schema.maximum = 51; }, 'inventory limit');
expectReject('inventory default limit is exact', d => { d.paths['/monitors'].get.parameters[0].schema.default = 50; }, 'inventory limit');
expectReject('inventory cursor length is exact', d => { d.paths['/monitors'].get.parameters[1].schema.maxLength = 89; }, 'inventory cursor');
expectReject('inventory body budget is exact', d => { d.paths['/monitors'].get['x-max-response-body-bytes'] = 262144; }, 'inventory body budget');
expectReject('inventory query budget is exact', d => { d.paths['/monitors'].get['x-max-query-bytes'] = 129; }, 'inventory query budget');
expectReject('inventory method set is exact', d => { d.paths['/monitors'].head = d.paths['/monitors'].get; }, '/monitors operations');
expectReject('inventoryPreservesExistingOperations', d => { delete d.paths['/monitors'].post; }, '/monitors operations');
expectReject('inventory no-store is required', d => { delete d.paths['/monitors'].get.responses['500'].headers; }, 'inventory 500 Cache-Control');
expectReject('inventory Allow is exact', d => { d.paths['/monitors'].get.responses['405'].headers.Allow.schema.const = 'GET'; }, 'inventory 405 Allow');
expectReject('inventory status set is exact', d => { d.paths['/monitors'].get.responses['404'] = problemResponse(); }, 'inventory responses');
expectReject('inventory empty cannot continue schema', d => { delete d.components.schemas.MonitorInventoryPage.allOf; }, 'inventory empty continuation rule');
expectFixtureReject('inventory empty cannot continue', 'monitor-inventory-empty.json', f => { f.nextCursor = inventoryFixtures()['monitor-inventory-page.json'].nextCursor; }, 'inventory empty continuation');
expectFixtureReject('inventory target remains exact shape', 'monitor-inventory-page.json', f => { f.items[0].status = 'available'; }, 'inventory Monitor keys');
expectFixtureReject('inventory continuation names included key', 'monitor-inventory-page.json', f => { f.nextCursor = Buffer.from('1|2026-10-05T00:00:00.123456Z|018f22d3-1d6a-7cc0-a37b-46fc3fafdcb3').toString('base64url'); }, 'inventory continuation key');
expectFixtureReject('inventory duplicate IDs rejected', 'monitor-inventory-page.json', f => { f.items.push({ ...f.items[0] }); }, 'inventory duplicate ID');
expectFixtureReject('inventory cursor representation rejected', 'monitor-inventory-page.json', f => { f.nextCursor += '='; }, 'inventory cursor');

expectReject('incidentsOperationIsClosed', d => { d.components.schemas.MonitorIncidentPage.additionalProperties = true; }, 'MonitorIncidentPage.additionalProperties');
expectReject('incidents item shape is closed', d => { d.components.schemas.MonitorIncident.additionalProperties = true; }, 'MonitorIncident.additionalProperties');
expectReject('incidentPageShapeIsClosed', d => { d.components.schemas.MonitorIncidentPage.required = ['items']; }, 'MonitorIncidentPage.required');
expectReject('incidents responses are exact', d => { d.paths['/monitors/{monitorId}/incidents'].get.responses['204'] = {}; }, 'incidents responses');
expectReject('incidents query bounds are exact', d => { d.paths['/monitors/{monitorId}/incidents'].get.parameters[1].schema.maximum = 51; }, 'incidents limit');
expectReject('incidents default limit is exact', d => { d.paths['/monitors/{monitorId}/incidents'].get.parameters[1].schema.default = 50; }, 'incidents limit');
expectReject('incidents cursor schema is exact', d => { d.paths['/monitors/{monitorId}/incidents'].get.parameters[2].schema.maxLength = 89; }, 'incidents cursor');
expectReject('incidents body budget is exact', d => { d.paths['/monitors/{monitorId}/incidents'].get['x-max-response-body-bytes'] = 262144; }, 'incidents body budget');
expectReject('incidents method set is exact', d => { d.paths['/monitors/{monitorId}/incidents'].head = d.paths['/monitors/{monitorId}/incidents'].get; }, '/monitors/{monitorId}/incidents operations');
expectReject('incidentsPreservesExistingOperations', d => { delete d.paths['/monitors/{monitorId}/incidents'].get; }, '/monitors/{monitorId}/incidents operations');
expectReject('incidents no-store is required', d => { delete d.paths['/monitors/{monitorId}/incidents'].get.responses['500'].headers; }, 'incidents 500 Cache-Control');
expectReject('incidents Allow is exact', d => { d.paths['/monitors/{monitorId}/incidents'].get.responses['405'].headers.Allow.schema.const = 'GET, POST'; }, 'incidents 405 Allow');
expectReject('incidents empty continuation schema', d => { delete d.components.schemas.MonitorIncidentPage.allOf; }, 'incidents empty continuation rule');
expectReject('incidents item cap is exact', d => { d.components.schemas.MonitorIncidentPage.properties.items.maxItems = 51; }, 'incidents items cap');
expectReject('incidents item schema target fails', d => { d.components.schemas.MonitorIncidentPage.properties.items.items = { $ref: '#/components/schemas/Monitor' }; }, 'incidents item');
expectReject('incidents operationId is exact', d => { d.paths['/monitors/{monitorId}/incidents'].get.operationId = 'listIncidents'; }, 'incidents operationId must be getMonitorIncidents');
expectReject('incidents monitorId format fails', d => { delete d.paths['/monitors/{monitorId}/incidents'].get.parameters[0].schema.format; }, 'incidents monitorId.format');
expectReject('incidentReasonEnumIsClosed', d => { d.components.schemas.MonitorIncident.properties.openingReason.enum.push('recovering'); }, 'MonitorIncident.openingReason');
expectReject('incidents reason enum requires both reasons', d => { d.components.schemas.MonitorIncident.properties.openingReason.enum = ['unexpected_http_status']; }, 'MonitorIncident.openingReason');
expectFixtureReject('incidents fixture reason must be closed', 'incidents-open.json', f => { f.items[0].openingReason = 'recovering'; }, 'incidents openingReason');
expectFixtureReject('incidentCursorIsVersion3', 'incidents-resolved.json', f => { f.nextCursor = Buffer.from('2|2026-11-01T11:00:00.123456Z|018f22d3-1d6a-7cc0-a37b-46fc3faff002').toString('base64url'); }, 'incidents continuation key');
expectFixtureReject('incidents continuation names included key', 'incidents-resolved.json', f => { f.nextCursor = Buffer.from('3|2026-11-01T11:00:00.123456Z|018f22d3-1d6a-7cc0-a37b-46fc3faff009').toString('base64url'); }, 'incidents continuation key');
expectFixtureReject('incidents empty cannot continue', 'incidents-empty-page.json', f => { f.nextCursor = 'A'.repeat(88); }, 'incidents empty continuation');
expectFixtureReject('incidents cursor representation rejected', 'incidents-resolved.json', f => { f.nextCursor += '='; }, 'incidents cursor');
expectFixtureReject('optionalEvidenceOmittedWhenNull', 'incidents-null-evidence.json', f => { f.items[0].openedByCheckId = null; }, 'must be omitted when null');
expectFixtureReject('incidents resolvedAt omitted when null', 'incidents-open.json', f => { f.items[0].resolvedAt = null; }, 'must be omitted when null');
expectFixtureReject('incidents resolvedBy omitted when null', 'incidents-resolved.json', f => { f.items[0].resolvedByCheckId = null; }, 'must be omitted when null');
expectFixtureReject('incidents duplicate incident IDs rejected', 'incidents-resolved.json', f => { f.items.push({ ...f.items[0] }); }, 'incidents duplicate incident ID');
expectFixtureReject('incidents resolvedAt cannot precede openedAt', 'incidents-resolved.json', f => { f.items[0].resolvedAt = '2026-11-01T10:00:00.000000Z'; }, 'incidents resolvedAt must not precede openedAt');
expectFixtureReject('incidents resolvedBy requires resolvedAt', 'incidents-resolved.json', f => { delete f.items[0].resolvedAt; }, 'incidents resolvedByCheckId requires resolvedAt');
expectFixtureReject('incidents extra field fails', 'incidents-open.json', f => { f.items[0].extra = 1; }, 'incidents item keys');
expectFixtureReject('incidents missing required field fails', 'incidents-open.json', f => { delete f.items[0].openingReason; }, 'incidents required keys');
expectFixtureReject('incidents invalid timestamp fails', 'incidents-open.json', f => { f.items[0].openedAt = 'yesterday'; }, 'incidents openedAt');
expectFixtureReject('incidents zero incidentId fails', 'incidents-open.json', f => { f.items[0].incidentId = '00000000-0000-0000-0000-000000000000'; }, 'incidents incidentId must be a nonzero UUID');
expectFixtureReject('incidents invalid evidence UUID fails', 'incidents-open.json', f => { f.items[0].openedByCheckId = 'bad'; }, 'incidents openedByCheckId must be a nonzero UUID');
expectFixtureReject('incidents invalid fixture status fails', 'incidents-invalid.json', f => { f.status = 500; }, 'incidents invalid fixture status must be 400');
expectFixtureReject('incidents invalid fixture is closed', 'incidents-invalid.json', f => { f.extra = 1; }, 'incidents invalid fixture');
expectReject('incidents addition preserves availability guards', d => { d.components.schemas.UnavailableMonitorAvailability.properties.reason.enum.push('incident_open'); }, 'UnavailableMonitorAvailability.reason');
expectReject('incidents addition preserves history guards', d => { d.paths['/monitors/{monitorId}/history'].get['x-max-response-body-bytes'] = 262144; }, 'history body budget');
(function availabilityAndExistingOperationsUnchanged() {
  const snapshot = (document) => {
    const paths = {};
    for (const key of Object.keys(document.paths)) {
      if (key !== '/monitors/{monitorId}/incidents') paths[key] = document.paths[key];
    }
    const schemas = {};
    for (const key of Object.keys(document.components.schemas)) {
      if (key !== 'MonitorIncidentPage' && key !== 'MonitorIncident') schemas[key] = document.components.schemas[key];
    }
    return { paths, schemas };
  };
  const baseline = snapshot(validDocument({ withIncidents: false }));
  const extended = snapshot(validDocument({ withIncidents: true }));
  if (isDeepStrictEqual(baseline, extended)) pass('availabilityAndExistingOperationsUnchanged');
  else fail('availabilityAndExistingOperationsUnchanged', 'incidents addition altered availability or an existing operation/schema');
})();

expectReject('availability path missing fails', d => { delete d.paths['/monitors/{monitorId}/availability']; }, 'public path set');
expectReject('availability operation ID fails', d => { d.paths['/monitors/{monitorId}/availability'].get.operationId = 'wrong'; }, 'operationId must be getMonitorAvailability');
expectReject('availability response set fails', d => { d.paths['/monitors/{monitorId}/availability'].get.responses['204'] = {}; }, 'availability responses');
expectReject('availability UUID fails', d => { delete d.paths['/monitors/{monitorId}/availability'].get.parameters[0].schema.format; }, 'availability monitorId.format');
expectReject('availability cache header fails', d => { delete d.paths['/monitors/{monitorId}/availability'].get.responses['404'].headers; }, 'Cache-Control');
expectReject('availability open schema fails', d => { d.components.schemas.AvailableMonitorAvailability.additionalProperties = true; }, 'AvailableMonitorAvailability.additionalProperties');
expectReject('availability schema reason pairing fails', d => { d.components.schemas.AvailableMonitorAvailability.properties.reason.const = 'execution_failure'; }, 'AvailableMonitorAvailability.reason');
expectReject('availability optional evidence fails', d => { d.components.schemas.UnknownMonitorAvailability.required.pop(); }, 'UnknownMonitorAvailability.required');
expectFixtureReject('availability invalid reason pairing fails', 'availability-available.json', p => { p.reason = 'execution_failure'; }, 'status/reason');
expectFixtureReject('availability no-result evidence fails', 'availability-unknown-no-result.json', p => { p.evidence = {}; }, 'keys');
expectFixtureReject('availability missing evidence fails', 'availability-unknown-policy.json', p => { delete p.evidence; }, 'keys');
expectFixtureReject('availability null evidence fails', 'availability-unknown-policy.json', p => { p.evidence = null; }, 'evidence must be an object');
expectFixtureReject('availability extra field fails', 'availability-available.json', p => { p.extra = 1; }, 'keys');
expectFixtureReject('availability extra evidence field fails', 'availability-available.json', p => { p.evidence.extra = 1; }, 'keys');
expectFixtureReject('availability invalid timestamp fails', 'availability-available.json', p => { p.evaluatedAt = 'yesterday'; }, 'UTC timestamp');
expectFixtureReject('availability impossible calendar date fails', 'availability-available.json', p => { p.evaluatedAt = '2026-02-30T12:00:00Z'; }, 'UTC timestamp');
expectFixtureReject('availability invalid check ID fails', 'availability-available.json', p => { p.evidence.checkId = 'bad'; }, 'UUID');
expectReject('availability recovering belongs only to unavailable', d => { d.components.schemas.AvailableMonitorAvailability.properties.reason.const = 'recovering'; }, 'AvailableMonitorAvailability.reason');
expectReject('availability awaiting belongs only to unknown', d => { d.components.schemas.UnavailableMonitorAvailability.properties.reason.enum.push('awaiting_confirmation'); }, 'UnavailableMonitorAvailability.reason');
expectReject('availability recovering is required', d => { d.components.schemas.UnavailableMonitorAvailability.properties.reason.enum = ['unexpected_http_status', 'probe_failure']; }, 'UnavailableMonitorAvailability.reason');
expectReject('availability awaiting is required', d => { d.components.schemas.UnknownMonitorAvailability.properties.reason.enum = ['future_result', 'stale_result', 'policy_rejected', 'execution_failure']; }, 'UnknownMonitorAvailability.reason');
expectFixtureReject('availability recovering fixture pairing fails', 'availability-unavailable-recovering.json', p => { p.reason = 'probe_failure'; }, 'status/reason');
expectFixtureReject('availability recovering fixture needs evidence', 'availability-unavailable-recovering.json', p => { delete p.evidence; }, 'keys');
expectFixtureReject('availability awaiting fixture needs evidence', 'availability-unknown-awaiting-confirmation.json', p => { delete p.evidence; }, 'keys');
expectFixtureReject('availability awaiting fixture is closed', 'availability-unknown-awaiting-confirmation.json', p => { p.extra = 1; }, 'keys');

expectReject('OpenAPI version mismatch fails', (d) => { d.openapi = '3.2.1'; }, 'openapi must be exactly 3.1.2');
expectReject('contract version mismatch fails', (d) => { d.info.version = '0.2.0'; }, 'info.version must be exactly 0.1.0');
expectReject('extra public path fails', (d) => { d.paths['/extra'] = { get: {} }; }, 'public path set');
expectReject('missing latest-result path fails', (d) => {
  delete d.paths['/monitors/{monitorId}/latest-result'];
}, 'public path set');
expectReject('POST latest-result fails', (d) => {
  d.paths['/monitors/{monitorId}/latest-result'].post = {};
}, '/monitors/{monitorId}/latest-result operations');
expectReject('empty inventory GET operation fails', (d) => { d.paths['/monitors'].get = {}; }, 'inventory operationId must be listMonitors');
expectReject('PUT lifecycle mutation fails', (d) => { d.paths['/monitors/{monitorId}'].put = {}; }, '/monitors/{monitorId} operations');
expectReject('empty PATCH operation fails', (d) => { d.paths['/monitors/{monitorId}'].patch = {}; }, 'target edit security must require cookieAuth or bearerAuth');
expectReject('empty DELETE operation fails', (d) => { d.paths['/monitors/{monitorId}'].delete = {}; }, 'deletion security must require cookieAuth or bearerAuth');
expectReject('missing POST fails', (d) => { delete d.paths['/monitors'].post; }, '/monitors operations');
expectReject('missing GET by ID fails', (d) => { delete d.paths['/monitors/{monitorId}'].get; }, '/monitors/{monitorId} operations');
expectReject('wrong register operationId fails', (d) => { d.paths['/monitors'].post.operationId = 'createMonitor'; }, 'operationId must be registerMonitor');
expectReject('wrong get operationId fails', (d) => { d.paths['/monitors/{monitorId}'].get.operationId = 'findMonitor'; }, 'operationId must be getMonitor');
expectReject('wrong latest-result operationId fails', (d) => {
  d.paths['/monitors/{monitorId}/latest-result'].get.operationId = 'getMonitorStatus';
}, 'operationId must be getLatestCheckResult');
expectReject('wrong POST response set fails', (d) => { d.paths['/monitors'].post.responses['202'] = problemResponse(); }, 'POST /monitors responses');
expectReject('wrong GET response set fails', (d) => { d.paths['/monitors/{monitorId}'].get.responses['204'] = {}; }, 'GET /monitors/{monitorId} responses');
expectReject('wrong latest-result response set fails', (d) => {
  d.paths['/monitors/{monitorId}/latest-result'].get.responses['202'] = {};
}, 'GET /monitors/{monitorId}/latest-result responses');
expectReject('latest-result 204 body fails', (d) => {
  d.paths['/monitors/{monitorId}/latest-result'].get.responses['204'].content = {
    'application/json': { schema: { type: 'object' } },
  };
}, 'latest-result 204 content must be absent');
expectReject('missing Location header fails', (d) => { delete d.paths['/monitors'].post.responses['201'].headers.Location; }, 'must define Location header');
expectReject('non URI-reference Location fails', (d) => { d.paths['/monitors'].post.responses['201'].headers.Location.schema.format = 'uri'; }, 'Location schema.format must be uri-reference');
expectReject('optional POST request body fails', (d) => { d.paths['/monitors'].post.requestBody.required = false; }, 'requestBody.required must be true');
expectReject('wrong POST request media fails', (d) => {
  const content = d.paths['/monitors'].post.requestBody.content;
  content['text/plain'] = content['application/json'];
  delete content['application/json'];
}, 'requestBody.content keys');
expectReject('targetUrl RFC uri format fails', (d) => { d.components.schemas.CreateMonitorRequest.properties.targetUrl.format = 'uri'; }, 'CreateMonitorRequest.targetUrl.format must be absent');
expectReject('Monitor id without uuid format fails', (d) => { delete d.components.schemas.Monitor.properties.id.format; }, 'Monitor.id.format must be uuid');
expectReject('Monitor targetUrl RFC uri format fails', (d) => { d.components.schemas.Monitor.properties.targetUrl.format = 'uri'; }, 'Monitor.targetUrl.format must be absent');
expectReject('Monitor createdAt without date-time format fails', (d) => { delete d.components.schemas.Monitor.properties.createdAt.format; }, 'Monitor.createdAt.format must be date-time');
expectReject('UUID v7 public promise fails', (d) => { d.components.schemas.Monitor.properties.id.description = 'UUID v7 identity.'; }, 'must not promise UUID v7');
expectReject('wrong POST success media fails', (d) => {
  const content = d.paths['/monitors'].post.responses['201'].content;
  content['application/problem+json'] = content['application/json'];
  delete content['application/json'];
}, 'POST /monitors 201 content keys');
expectReject('wrong GET success media fails', (d) => {
  const content = d.paths['/monitors/{monitorId}'].get.responses['200'].content;
  content['application/problem+json'] = content['application/json'];
  delete content['application/json'];
}, 'GET /monitors/{monitorId} 200 content keys');
expectReject('missing problem media fails', (d) => {
  const content = d.paths['/monitors'].post.responses['422'].content;
  content['application/json'] = content['application/problem+json'];
  delete content['application/problem+json'];
}, 'POST /monitors 422 content keys');
expectReject('extra request property fails', (d) => { d.components.schemas.CreateMonitorRequest.properties.name = { type: 'string' }; }, 'CreateMonitorRequest.properties keys');
expectReject('request additionalProperties relaxation fails', (d) => { d.components.schemas.CreateMonitorRequest.additionalProperties = true; }, 'CreateMonitorRequest.additionalProperties must be false');
expectReject('Monitor additionalProperties relaxation fails', (d) => { d.components.schemas.Monitor.additionalProperties = true; }, 'Monitor.additionalProperties must be false');
expectReject('extra Monitor field fails', (d) => { d.components.schemas.Monitor.properties.enabled = { type: 'boolean' }; }, 'Monitor.properties keys');
expectReject('missing required Monitor field fails', (d) => { d.components.schemas.Monitor.required = ['id', 'targetUrl']; }, 'Monitor.required');
expectReject('root security fails', (d) => { d.security = []; }, 'root security must be absent');
expectReject('operation security fails', (d) => { d.paths['/monitors'].post.security = []; }, 'POST /monitors security must require cookieAuth or bearerAuth');
expectReject('securitySchemes fails', (d) => { d.components.securitySchemes = {}; }, 'components.securitySchemes keys must be exactly [bearerAuth, cookieAuth]');
expectReject('root servers fails', (d) => { d.servers = [{ url: 'https://example.test' }]; }, 'root servers must be absent');
expectReject('operation servers fails', (d) => { d.paths['/monitors'].post.servers = [{ url: 'https://example.test' }]; }, 'POST /monitors must not define servers');
expectReject('extra component schema fails', (d) => { d.components.schemas.Future = { type: 'object' }; }, 'components.schemas keys');
expectReject('monitorId format mismatch fails', (d) => { d.paths['/monitors/{monitorId}'].get.parameters[0].schema.format = 'string'; }, 'monitorId parameter schema.format must be uuid');
expectReject('latest-result monitorId format mismatch fails', (d) => {
  d.paths['/monitors/{monitorId}/latest-result'].get.parameters[0].schema.format = 'string';
}, 'latest-result monitorId parameter schema.format must be uuid');
expectReject('latest HTTP result missing duration fails', (d) => {
  d.components.schemas.LatestHTTPResponseResult.required =
    d.components.schemas.LatestHTTPResponseResult.required.filter((field) => field !== 'durationMs');
}, 'LatestHTTPResponseResult.required');
expectReject('latest failure exposes httpStatus fails', (d) => {
  d.components.schemas.LatestFailureResult.properties.httpStatus =
    { type: 'integer', minimum: 100, maximum: 599 };
}, 'LatestFailureResult.properties keys');
expectReject('worker timeout exposes duration fails', (d) => {
  d.components.schemas.LatestWorkerTimeoutResult.properties.durationMs =
    { type: 'integer', minimum: 0, maximum: 20000 };
}, 'LatestWorkerTimeoutResult.properties keys');
expectReject('failure enum admits worker_timeout fails', (d) => {
  d.components.schemas.LatestFailureResult.properties.resultKind.enum.push('worker_timeout');
}, 'LatestFailureResult.resultKind.enum');
expectReject('Problem type format mismatch fails', (d) => { d.components.schemas.Problem.properties.type.format = 'uri'; }, 'Problem.type.format must be uri-reference');
expectReject('Problem instance format mismatch fails', (d) => { d.components.schemas.Problem.properties.instance.format = 'uri'; }, 'Problem.instance.format must be uri-reference');
expectReject('Problem status range mismatch fails', (d) => { d.components.schemas.Problem.properties.status.maximum = 999; }, 'Problem.status.maximum must be 599');

expectFixtureReject(
  'HTTP fixture missing httpStatus fails',
  'latest-result-http-response.json',
  (fixture) => { delete fixture.httpStatus; },
  'latest-result-http-response fixture keys',
);
expectFixtureReject(
  'failure fixture exposing httpStatus fails',
  'latest-result-failure.json',
  (fixture) => { fixture.httpStatus = 500; },
  'latest-result-failure fixture keys',
);
expectFixtureReject(
  'worker-timeout fixture exposing duration fails',
  'latest-result-worker-timeout.json',
  (fixture) => { fixture.durationMs = 20000; },
  'latest-result-worker-timeout fixture keys',
);

console.log(`\nPublic contract semantic tests: ${passed} passed, ${failed} failed`);
if (failed !== 0) process.exit(1);
