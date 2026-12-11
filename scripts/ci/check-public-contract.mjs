#!/usr/bin/env node

import fs from 'node:fs';
import path from 'node:path';
import { isDeepStrictEqual } from 'node:util';
import { pathToFileURL } from 'node:url';

export class ContractInvariantError extends Error {}

function fail(message) {
  throw new ContractInvariantError(message);
}

function assert(condition, message) {
  if (!condition) fail(message);
}

function isObject(value) {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function own(object, key) {
  return isObject(object) && Object.prototype.hasOwnProperty.call(object, key);
}

function sorted(values) {
  return [...values].sort();
}

function assertExactKeys(object, expected, label) {
  assert(isObject(object), `${label} must be an object`);
  const actual = sorted(Object.keys(object));
  const wanted = sorted(expected);
  assert(
    isDeepStrictEqual(actual, wanted),
    `${label} keys must be exactly [${wanted.join(', ')}], got [${actual.join(', ')}]`,
  );
}

function assertExactSet(actualValues, expectedValues, label) {
  const actual = sorted(actualValues);
  const expected = sorted(expectedValues);
  assert(
    isDeepStrictEqual(actual, expected),
    `${label} must be exactly [${expected.join(', ')}], got [${actual.join(', ')}]`,
  );
}

function decodePointerToken(token) {
  return token.replaceAll('~1', '/').replaceAll('~0', '~');
}

function resolveLocalRef(document, value, label) {
  if (!isObject(value) || typeof value.$ref !== 'string') return value;

  const ref = value.$ref;
  assert(ref.startsWith('#/'), `${label} must use a local JSON Pointer reference`);

  let current = document;
  for (const rawToken of ref.slice(2).split('/')) {
    const token = decodePointerToken(rawToken);
    assert(isObject(current) && own(current, token), `${label} has unresolved reference ${ref}`);
    current = current[token];
  }
  return current;
}

function assertSchemaTarget(document, value, expectedName, label) {
  const expected = document.components.schemas[expectedName];
  const resolved = resolveLocalRef(document, value, label);
  assert(
    isDeepStrictEqual(resolved, expected),
    `${label} must resolve to components.schemas.${expectedName}`,
  );
}

function operationMethods(pathItem) {
  const methods = new Set(['get', 'put', 'post', 'delete', 'options', 'head', 'patch', 'trace']);
  return Object.keys(pathItem).filter((key) => methods.has(key));
}

function assertOperationSecurity(operation, label) {
  assert(!own(operation, 'servers'), `${label} must not define servers`);
  assert(
    isDeepStrictEqual(operation.security, [{ cookieAuth: [] }, { bearerAuth: [] }]),
    `${label} security must require cookieAuth or bearerAuth`,
  );
}

function assertResponseContent(document, response, mediaType, schemaName, label) {
  assert(isObject(response), `${label} response must be an object`);
  assertExactKeys(response.content, [mediaType], `${label} content`);
  assertSchemaTarget(
    document,
    response.content[mediaType].schema,
    schemaName,
    `${label} schema`,
  );
}

function assertProblemResponses(document, operation, statuses, label) {
  for (const status of statuses) {
    const response = operation.responses[status];
    assert(response, `${label} must define response ${status}`);
    assertResponseContent(
      document,
      response,
      'application/problem+json',
      'Problem',
      `${label} ${status}`,
    );
  }
}

function assertStringFormat(schema, format, label) {
  assert(isObject(schema), `${label} must be an object`);
  assert(schema.type === 'string', `${label}.type must be string`);
  assert(schema.format === format, `${label}.format must be ${format}`);
}

function assertStringWithoutFormat(schema, label) {
  assert(isObject(schema), `${label} must be an object`);
  assert(schema.type === 'string', `${label}.type must be string`);
  assert(!own(schema, 'format'), `${label}.format must be absent`);
}

function assertObjectShape(schema, properties, required, label) {
  assert(isObject(schema), `${label} must be an object`);
  assert(schema.type === 'object', `${label}.type must be object`);
  assert(schema.additionalProperties === false, `${label}.additionalProperties must be false`);
  assertExactKeys(schema.properties, properties, `${label}.properties`);
  assert(Array.isArray(schema.required), `${label}.required must be an array`);
  assertExactSet(schema.required, required, `${label}.required`);
}

function assertIntegerRange(schema, minimum, maximum, label) {
  assert(isObject(schema), `${label} must be an object`);
  assert(schema.type === 'integer', `${label}.type must be integer`);
  assert(schema.minimum === minimum, `${label}.minimum must be ${minimum}`);
  assert(schema.maximum === maximum, `${label}.maximum must be ${maximum}`);
}

function assertStringConst(schema, value, label) {
  assert(isObject(schema), `${label} must be an object`);
  assert(schema.type === 'string', `${label}.type must be string`);
  assert(schema.const === value, `${label}.const must be ${value}`);
}

function assertStringEnum(schema, values, label) {
  assert(isObject(schema), `${label} must be an object`);
  assert(schema.type === 'string', `${label}.type must be string`);
  assert(Array.isArray(schema.enum), `${label}.enum must be an array`);
  assertExactSet(schema.enum, values, `${label}.enum`);
}

function assertOneOfRefs(schema, refs, label) {
  assert(isObject(schema), `${label} must be an object`);
  assertExactKeys(schema, ['oneOf'], label);
  assert(Array.isArray(schema.oneOf), `${label}.oneOf must be an array`);
  const actual = schema.oneOf.map((entry) => {
    assert(isObject(entry) && typeof entry.$ref === 'string', `${label}.oneOf entries must be refs`);
    return entry.$ref;
  });
  assertExactSet(actual, refs, `${label}.oneOf refs`);
}

function readJSONFixture(repositoryRoot, filename) {
  const fixturePath = path.join(repositoryRoot, 'contracts', 'fixtures', 'public', filename);
  assert(fs.existsSync(fixturePath), `public fixture ${filename} must exist`);
  try {
    return JSON.parse(fs.readFileSync(fixturePath, 'utf8'));
  } catch (error) {
    fail(`public fixture ${filename} must be valid JSON: ${error.message}`);
  }
}

function assertFixtureString(value, label) {
  assert(typeof value === 'string' && value.length > 0, `${label} must be a non-empty string`);
}

function validateLatestResultFixtures(repositoryRoot) {
  const fixtureDir = path.join(repositoryRoot, 'contracts', 'fixtures', 'public');
  assert(fs.existsSync(fixtureDir), 'contracts/fixtures/public must exist');
  assertExactSet(
    fs.readdirSync(fixtureDir).filter((name) => name.endsWith('.json')),
    [
      'latest-result-failure.json',
      'latest-result-http-response.json',
      'latest-result-worker-timeout.json',
      'monitor-delete-confirmed.json',
      'monitor-delete-unknown.json',
      'monitor-target-edited.json',
      'open-incidents-empty.json',
      'open-incidents-page.json',
      'system-status-not-ready.json',
      'system-status-ready.json',
      'auth-session-user.json',
      'admin-user.json',
      'admin-user-list.json',
      'monitor-target-edit-unknown.json',
      'monitor-target-edit-invalid.json',
      'monitor-history-empty.json',
      'monitor-history-page.json',
      'monitor-history-continuation.json',
      'incidents-open.json',
      'incidents-resolved.json',
      'incidents-null-evidence.json',
      'incidents-empty-page.json',
      'incidents-invalid.json',
      'monitor-inventory-page.json',
      'monitor-scheduling-active.json', 'monitor-scheduling-paused.json',
      'monitor-inventory-empty.json',
      'monitor-inventory-final.json',
      ...availabilityFixtureCases.map(([name]) => `availability-${name}.json`),
    ],
    'public fixture file set',
  );

  const httpResult = readJSONFixture(repositoryRoot, 'latest-result-http-response.json');
  assertExactKeys(
    httpResult,
    ['checkId', 'resultKind', 'httpStatus', 'durationMs', 'completedAt'],
    'latest-result-http-response fixture',
  );
  assertFixtureString(httpResult.checkId, 'latest-result-http-response.checkId');
  assert(httpResult.resultKind === 'http_response', 'latest-result-http-response.resultKind must be http_response');
  assert(Number.isInteger(httpResult.httpStatus) && httpResult.httpStatus >= 100 && httpResult.httpStatus <= 599,
    'latest-result-http-response.httpStatus must be 100..599');
  assert(Number.isInteger(httpResult.durationMs) && httpResult.durationMs >= 0 && httpResult.durationMs <= 20000,
    'latest-result-http-response.durationMs must be 0..20000');
  assertFixtureString(httpResult.completedAt, 'latest-result-http-response.completedAt');

  const failure = readJSONFixture(repositoryRoot, 'latest-result-failure.json');
  assertExactKeys(
    failure,
    ['checkId', 'resultKind', 'durationMs', 'completedAt'],
    'latest-result-failure fixture',
  );
  assertFixtureString(failure.checkId, 'latest-result-failure.checkId');
  assert(
    ['dns_error', 'policy_rejected', 'timeout', 'connect_error', 'tls_error', 'protocol_error', 'internal_error']
      .includes(failure.resultKind),
    'latest-result-failure.resultKind must be a classified failure',
  );
  assert(Number.isInteger(failure.durationMs) && failure.durationMs >= 0 && failure.durationMs <= 20000,
    'latest-result-failure.durationMs must be 0..20000');
  assertFixtureString(failure.completedAt, 'latest-result-failure.completedAt');

  const workerTimeout = readJSONFixture(repositoryRoot, 'latest-result-worker-timeout.json');
  assertExactKeys(
    workerTimeout,
    ['checkId', 'resultKind', 'completedAt'],
    'latest-result-worker-timeout fixture',
  );
  assertFixtureString(workerTimeout.checkId, 'latest-result-worker-timeout.checkId');
  assert(workerTimeout.resultKind === 'worker_timeout',
    'latest-result-worker-timeout.resultKind must be worker_timeout');
  assertFixtureString(workerTimeout.completedAt, 'latest-result-worker-timeout.completedAt');
}

export function validatePublicContract(document, repositoryRoot = '.') {
  assert(isObject(document), 'document must be a JSON object');

  assert(document.openapi === '3.1.2', 'openapi must be exactly 3.1.2');
  assert(isObject(document.info), 'info must be an object');
  assert(document.info.version === '0.1.0', 'info.version must be exactly 0.1.0');
  assert(!own(document, 'servers'), 'root servers must be absent');
  assert(!own(document, 'security'), 'root security must be absent');

  assert(isObject(document.components), 'components must be an object');
  assert(isObject(document.components.securitySchemes), 'components.securitySchemes must be an object');
  assertExactKeys(document.components.securitySchemes, ['bearerAuth', 'cookieAuth'], 'components.securitySchemes');
  assert(document.components.securitySchemes.bearerAuth?.type === 'http', 'bearerAuth.type must be http');
  assert(document.components.securitySchemes.bearerAuth?.scheme === 'bearer', 'bearerAuth.scheme must be bearer');
  assert(document.components.securitySchemes.cookieAuth?.type === 'apiKey', 'cookieAuth.type must be apiKey');
  assert(document.components.securitySchemes.cookieAuth?.in === 'cookie', 'cookieAuth.in must be cookie');
  assert(document.components.securitySchemes.cookieAuth?.name === 'uptime_lab_session', 'cookieAuth.name must be uptime_lab_session');
  assert(isObject(document.components.schemas), 'components.schemas must be an object');
  assertExactKeys(
    document.components.schemas,
    [
      'CreateMonitorRequest',
      'LatestCheckResult',
      'LatestFailureResult',
      'LatestHTTPResponseResult',
      'LatestWorkerTimeoutResult',
      'Monitor',
      'MonitorTargetEditRequest',
      'MonitorHistoryEntry',
      'MonitorHistoryPage',
      'MonitorIncident',
      'MonitorIncidentPage',
      'MonitorOpenIncident',
      'MonitorOpenIncidentsPage',
      'SystemStatus',
      'LoginRequest',
      'SessionUser',
      'CreateUserRequest',
      'SetUserRoleRequest',
      'SetUserDisabledRequest',
      'UserAdminView',
      'UserListPage',
      'MonitorInventoryPage',
      'MonitorScheduling',
      'Problem',
      'MonitorAvailability', 'AvailableMonitorAvailability', 'UnavailableMonitorAvailability',
      'UnknownMonitorAvailability', 'NoResultMonitorAvailability', 'MonitorAvailabilityEvidence',
    ],
    'components.schemas',
  );

  assert(isObject(document.paths), 'paths must be an object');
  const publicPaths = Object.keys(document.paths).filter((key) => key.startsWith('/'));
  assertExactSet(
    publicPaths,
    ['/monitors', '/monitors/{monitorId}', '/monitors/{monitorId}/latest-result', '/monitors/{monitorId}/availability', '/monitors/{monitorId}/scheduling', '/monitors/{monitorId}/history', '/monitors/{monitorId}/incidents', '/incidents', '/system/status', '/auth/login', '/auth/logout', '/auth/me', '/admin/users', '/admin/users/{userId}/role', '/admin/users/{userId}/disabled', '/admin/users/{userId}'],
    'public path set',
  );

  const createPath = document.paths['/monitors'];
  const getPath = document.paths['/monitors/{monitorId}'];
  const latestResultPath = document.paths['/monitors/{monitorId}/latest-result'];
  assert(isObject(createPath), '/monitors path item must be an object');
  assert(isObject(getPath), '/monitors/{monitorId} path item must be an object');
  assert(isObject(latestResultPath), '/monitors/{monitorId}/latest-result path item must be an object');
  assert(!own(createPath, 'servers'), '/monitors path item must not define servers');
  assert(!own(getPath, 'servers'), '/monitors/{monitorId} path item must not define servers');
  assert(!own(latestResultPath, 'servers'), '/monitors/{monitorId}/latest-result path item must not define servers');
  assertExactSet(operationMethods(createPath), ['get', 'post'], '/monitors operations');
  assertExactSet(operationMethods(getPath), ['get', 'patch', 'delete'], '/monitors/{monitorId} operations');
  assertExactSet(operationMethods(latestResultPath), ['get'], '/monitors/{monitorId}/latest-result operations');

  const register = createPath.post;
  const getMonitor = getPath.get;
  const getLatestResult = latestResultPath.get;
  assert(isObject(register), 'POST /monitors must exist');
  assert(isObject(getMonitor), 'GET /monitors/{monitorId} must exist');
  assert(isObject(getLatestResult), 'GET /monitors/{monitorId}/latest-result must exist');
  assert(register.operationId === 'registerMonitor', 'POST /monitors operationId must be registerMonitor');
  assert(getMonitor.operationId === 'getMonitor', 'GET /monitors/{monitorId} operationId must be getMonitor');
  assert(
    getLatestResult.operationId === 'getLatestCheckResult',
    'GET /monitors/{monitorId}/latest-result operationId must be getLatestCheckResult',
  );
  assertOperationSecurity(register, 'POST /monitors');
  assertOperationSecurity(getMonitor, 'GET /monitors/{monitorId}');
  assertOperationSecurity(getLatestResult, 'GET /monitors/{monitorId}/latest-result');

  assert(isObject(register.requestBody), 'POST /monitors requestBody must exist');
  assert(register.requestBody.required === true, 'POST /monitors requestBody.required must be true');
  assertExactKeys(register.requestBody.content, ['application/json'], 'POST /monitors requestBody.content');
  assertSchemaTarget(
    document,
    register.requestBody.content['application/json'].schema,
    'CreateMonitorRequest',
    'POST /monitors request schema',
  );

  assertExactKeys(
    register.responses,
    ['201', '400', '401', '403', '413', '415', '422', '500'],
    'POST /monitors responses',
  );
  assertResponseContent(
    document,
    register.responses['201'],
    'application/json',
    'Monitor',
    'POST /monitors 201',
  );
  assert(isObject(register.responses['201'].headers), 'POST /monitors 201 headers must be an object');
  assert(own(register.responses['201'].headers, 'Location'), 'POST /monitors 201 must define Location header');
  const locationSchema = register.responses['201'].headers.Location?.schema;
  assertStringFormat(locationSchema, 'uri-reference', 'POST /monitors 201 Location schema');
  assertProblemResponses(document, register, ['400', '401', '403', '413', '415', '422', '500'], 'POST /monitors');

  assert(Array.isArray(getMonitor.parameters), 'GET /monitors/{monitorId} parameters must be an array');
  assert(getMonitor.parameters.length === 1, 'GET /monitors/{monitorId} must define exactly one parameter');
  const monitorId = getMonitor.parameters[0];
  assert(isObject(monitorId), 'monitorId parameter must be an object');
  assert(monitorId.name === 'monitorId', 'path parameter name must be monitorId');
  assert(monitorId.in === 'path', 'monitorId parameter must be in path');
  assert(monitorId.required === true, 'monitorId path parameter must be required');
  assertStringFormat(monitorId.schema, 'uuid', 'monitorId parameter schema');

  assertExactKeys(
    getMonitor.responses,
    ['200', '400', '401', '404', '500'],
    'GET /monitors/{monitorId} responses',
  );
  assertResponseContent(
    document,
    getMonitor.responses['200'],
    'application/json',
    'Monitor',
    'GET /monitors/{monitorId} 200',
  );
  assertProblemResponses(document, getMonitor, ['400', '404', '500'], 'GET /monitors/{monitorId}');

  assert(
    Array.isArray(getLatestResult.parameters),
    'GET /monitors/{monitorId}/latest-result parameters must be an array',
  );
  assert(
    getLatestResult.parameters.length === 1,
    'GET /monitors/{monitorId}/latest-result must define exactly one parameter',
  );
  const latestMonitorId = getLatestResult.parameters[0];
  assert(isObject(latestMonitorId), 'latest-result monitorId parameter must be an object');
  assert(latestMonitorId.name === 'monitorId', 'latest-result path parameter name must be monitorId');
  assert(latestMonitorId.in === 'path', 'latest-result monitorId parameter must be in path');
  assert(latestMonitorId.required === true, 'latest-result monitorId path parameter must be required');
  assertStringFormat(latestMonitorId.schema, 'uuid', 'latest-result monitorId parameter schema');

  assertExactKeys(
    getLatestResult.responses,
    ['200', '204', '400', '401', '404', '405', '500'],
    'GET /monitors/{monitorId}/latest-result responses',
  );
  assertResponseContent(
    document,
    getLatestResult.responses['200'],
    'application/json',
    'LatestCheckResult',
    'GET /monitors/{monitorId}/latest-result 200',
  );
  const noResult = getLatestResult.responses['204'];
  assert(isObject(noResult), 'GET /monitors/{monitorId}/latest-result 204 response must be an object');
  assert(!own(noResult, 'content'), 'GET /monitors/{monitorId}/latest-result 204 content must be absent');
  assertProblemResponses(
    document,
    getLatestResult,
    ['400', '401', '404', '405', '500'],
    'GET /monitors/{monitorId}/latest-result',
  );

  const createSchema = document.components.schemas.CreateMonitorRequest;
  assertObjectShape(createSchema, ['targetUrl'], ['targetUrl'], 'CreateMonitorRequest');
  assertStringWithoutFormat(createSchema.properties.targetUrl, 'CreateMonitorRequest.targetUrl');

  const monitorSchema = document.components.schemas.Monitor;
  assertObjectShape(
    monitorSchema,
    ['id', 'targetUrl', 'createdAt'],
    ['id', 'targetUrl', 'createdAt'],
    'Monitor',
  );
  assertStringFormat(monitorSchema.properties.id, 'uuid', 'Monitor.id');
  assertStringWithoutFormat(monitorSchema.properties.targetUrl, 'Monitor.targetUrl');
  assertStringFormat(monitorSchema.properties.createdAt, 'date-time', 'Monitor.createdAt');

  const idDescription = String(monitorSchema.properties.id.description ?? '');
  assert(
    !/(?:uuid\s*)?v7\b|version\s*7\b/i.test(idDescription),
    'Monitor.id must not promise UUID v7',
  );

  const latestResultSchema = document.components.schemas.LatestCheckResult;
  assertOneOfRefs(
    latestResultSchema,
    [
      '#/components/schemas/LatestHTTPResponseResult',
      '#/components/schemas/LatestFailureResult',
      '#/components/schemas/LatestWorkerTimeoutResult',
    ],
    'LatestCheckResult',
  );

  const latestHTTP = document.components.schemas.LatestHTTPResponseResult;
  assertObjectShape(
    latestHTTP,
    ['checkId', 'resultKind', 'httpStatus', 'durationMs', 'completedAt'],
    ['checkId', 'resultKind', 'httpStatus', 'durationMs', 'completedAt'],
    'LatestHTTPResponseResult',
  );
  assertStringFormat(latestHTTP.properties.checkId, 'uuid', 'LatestHTTPResponseResult.checkId');
  assertStringConst(latestHTTP.properties.resultKind, 'http_response', 'LatestHTTPResponseResult.resultKind');
  assertIntegerRange(latestHTTP.properties.httpStatus, 100, 599, 'LatestHTTPResponseResult.httpStatus');
  assertIntegerRange(latestHTTP.properties.durationMs, 0, 20000, 'LatestHTTPResponseResult.durationMs');
  assertStringFormat(latestHTTP.properties.completedAt, 'date-time', 'LatestHTTPResponseResult.completedAt');

  const latestFailure = document.components.schemas.LatestFailureResult;
  assertObjectShape(
    latestFailure,
    ['checkId', 'resultKind', 'durationMs', 'completedAt'],
    ['checkId', 'resultKind', 'durationMs', 'completedAt'],
    'LatestFailureResult',
  );
  assertStringFormat(latestFailure.properties.checkId, 'uuid', 'LatestFailureResult.checkId');
  assertStringEnum(
    latestFailure.properties.resultKind,
    ['dns_error', 'policy_rejected', 'timeout', 'connect_error', 'tls_error', 'protocol_error', 'internal_error'],
    'LatestFailureResult.resultKind',
  );
  assertIntegerRange(latestFailure.properties.durationMs, 0, 20000, 'LatestFailureResult.durationMs');
  assertStringFormat(latestFailure.properties.completedAt, 'date-time', 'LatestFailureResult.completedAt');

  const latestWorkerTimeout = document.components.schemas.LatestWorkerTimeoutResult;
  assertObjectShape(
    latestWorkerTimeout,
    ['checkId', 'resultKind', 'completedAt'],
    ['checkId', 'resultKind', 'completedAt'],
    'LatestWorkerTimeoutResult',
  );
  assertStringFormat(latestWorkerTimeout.properties.checkId, 'uuid', 'LatestWorkerTimeoutResult.checkId');
  assertStringConst(
    latestWorkerTimeout.properties.resultKind,
    'worker_timeout',
    'LatestWorkerTimeoutResult.resultKind',
  );
  assertStringFormat(
    latestWorkerTimeout.properties.completedAt,
    'date-time',
    'LatestWorkerTimeoutResult.completedAt',
  );

  const problemSchema = document.components.schemas.Problem;
  assert(isObject(problemSchema), 'Problem must be an object');
  assert(problemSchema.type === 'object', 'Problem.type must be object');
  assert(problemSchema.additionalProperties !== false, 'Problem.additionalProperties must permit RFC 9457 extensions');
  assert(Array.isArray(problemSchema.required), 'Problem.required must be an array');
  assertExactSet(problemSchema.required, ['type', 'title', 'status'], 'Problem.required');
  assertExactKeys(
    problemSchema.properties,
    ['type', 'title', 'status', 'detail', 'instance'],
    'Problem.properties',
  );
  assertStringFormat(problemSchema.properties.type, 'uri-reference', 'Problem.type');
  assert(problemSchema.properties.title?.type === 'string', 'Problem.title.type must be string');
  assert(problemSchema.properties.status?.type === 'integer', 'Problem.status.type must be integer');
  assert(problemSchema.properties.status?.minimum === 100, 'Problem.status.minimum must be 100');
  assert(problemSchema.properties.status?.maximum === 599, 'Problem.status.maximum must be 599');
  assert(problemSchema.properties.detail?.type === 'string', 'Problem.detail.type must be string');
  assertStringFormat(problemSchema.properties.instance, 'uri-reference', 'Problem.instance');

  validateLatestResultFixtures(repositoryRoot);
  validateAvailability(document, repositoryRoot);
  validateInventory(document, repositoryRoot);
  validateScheduling(document, repositoryRoot);
  validateDeletion(document, repositoryRoot);
  validateTargetEdit(document, repositoryRoot);
  validateHistory(document, repositoryRoot);
  validateIncidents(document, repositoryRoot);
  validateOpenIncidents(document, repositoryRoot);
  validateSystemStatus(document, repositoryRoot);
  validateIdentity(document, repositoryRoot);
}

function validateTargetEdit(document, repositoryRoot) {
  const label = 'target edit';
  const pathItem = document.paths['/monitors/{monitorId}'];
  const operation = pathItem.patch;
  assert(isObject(operation), 'target edit operation must exist');
  assertOperationSecurity(operation, label);
  assert(operation.operationId === 'editMonitorTarget', 'target edit operationId must be editMonitorTarget');
  assert(operation['x-max-request-body-bytes'] === 16384, 'target edit body budget must be 16384');
  assert(Array.isArray(operation.parameters) && operation.parameters.length === 1, 'target edit requires one parameter');
  const monitorIdParameter = operation.parameters[0];
  assert(monitorIdParameter.name === 'monitorId' && monitorIdParameter.in === 'path' && monitorIdParameter.required === true, 'target edit monitorId must be a required path parameter');
  assertStringFormat(monitorIdParameter.schema, 'uuid', 'target edit monitorId');
  assert(isObject(operation.requestBody) && operation.requestBody.required === true, 'target edit requestBody must be required');
  assertExactKeys(operation.requestBody.content, ['application/json'], 'target edit request content');
  assertSchemaTarget(document, operation.requestBody.content['application/json'].schema, 'MonitorTargetEditRequest', 'target edit request schema');
  assertExactKeys(operation.responses, ['200', '400', '401', '403', '404', '413', '415', '422', '405', '500'], 'target edit responses');
  assertResponseContent(document, operation.responses['200'], 'application/json', 'Monitor', 'target edit 200');
  assertProblemResponses(document, operation, ['400', '401', '403', '404', '413', '415', '422', '405', '500'], label);
    assertStringConst(operation.responses['405'].headers?.Allow?.schema, 'GET, PATCH, DELETE', 'target edit Allow');
  for (const response of Object.values(operation.responses)) {
    assertStringConst(response.headers?.['Cache-Control']?.schema, 'no-store', 'target edit Cache-Control');
  }
  const requestSchema = document.components.schemas.MonitorTargetEditRequest;
  assertObjectShape(requestSchema, ['targetUrl'], ['targetUrl'], 'MonitorTargetEditRequest');
  assertStringWithoutFormat(requestSchema.properties.targetUrl, 'MonitorTargetEditRequest.targetUrl');
  const edited = readJSONFixture(repositoryRoot, 'monitor-target-edited.json');
  assertExactKeys(edited, ['id', 'targetUrl', 'createdAt'], 'target edited fixture');
  assertFixtureString(edited.id, 'target edited fixture id');
  assertFixtureString(edited.targetUrl, 'target edited fixture targetUrl');
  assertFixtureString(edited.createdAt, 'target edited fixture createdAt');
  const unknown = readJSONFixture(repositoryRoot, 'monitor-target-edit-unknown.json');
  assertExactKeys(unknown, ['type', 'title', 'status', 'detail'], 'target edit unknown fixture');
  assert(unknown.status === 404, 'target edit unknown fixture status must be 404');
  const invalid = readJSONFixture(repositoryRoot, 'monitor-target-edit-invalid.json');
  assertExactKeys(invalid, ['type', 'title', 'status', 'detail'], 'target edit invalid fixture');
  assert(invalid.status === 422, 'target edit invalid fixture status must be 422');
}

function validateHistory(document, repositoryRoot) {
  const pathItem = document.paths['/monitors/{monitorId}/history'];
  assert(isObject(pathItem), 'history path item must be an object');
  assertExactSet(operationMethods(pathItem), ['get'], '/monitors/{monitorId}/history operations');
  const operation = pathItem.get;
  assert(isObject(operation) && operation.operationId === 'getMonitorHistory', 'history operationId must be getMonitorHistory');
  assertOperationSecurity(operation, 'history');
  assert(operation['x-max-response-body-bytes'] === 245760, 'history body budget must be 245760');
  assert(Array.isArray(operation.parameters) && operation.parameters.length === 3, 'history requires monitorId/limit/cursor parameters');
  const monitorIdParameter = operation.parameters[0];
  assert(monitorIdParameter.name === 'monitorId' && monitorIdParameter.in === 'path' && monitorIdParameter.required === true, 'history monitorId must be a required path parameter');
  assertStringFormat(monitorIdParameter.schema, 'uuid', 'history monitorId');
  const [limit, cursor] = [operation.parameters[1], operation.parameters[2]];
  assert(limit.name === 'limit' && limit.in === 'query' && limit.required === false, 'history limit parameter');
  assertIntegerRange(limit.schema, 1, 50, 'history limit');
  assert(limit.schema.default === 20, 'history limit default must be 20');
  assert(cursor.name === 'cursor' && cursor.in === 'query' && cursor.required === false, 'history cursor parameter');
  assert(isDeepStrictEqual(cursor.schema, { type: 'string', minLength: 88, maxLength: 88, pattern: '^[A-Za-z0-9_-]{88}$' }), 'history cursor schema must be exact');
  assertExactKeys(operation.responses, ['200', '400', '401', '404', '405', '500'], 'history responses');
  assertResponseContent(document, operation.responses['200'], 'application/json', 'MonitorHistoryPage', 'history 200');
  assertProblemResponses(document, operation, ['400', '401', '404', '405', '500'], 'history');
    assertStringConst(operation.responses['405'].headers?.Allow?.schema, 'GET', 'history 405 Allow');
  for (const [code, response] of Object.entries(operation.responses)) {
    assertStringConst(response.headers?.['Cache-Control']?.schema, 'no-store', 'history ' + code + ' Cache-Control');
  }
  const page = document.components.schemas.MonitorHistoryPage;
  assertObjectShape(page, ['items', 'nextCursor'], ['items', 'nextCursor'], 'MonitorHistoryPage');
  assert(page.properties.items.type === 'array' && page.properties.items.maxItems === 50, 'history items cap must be 50');
  assertSchemaTarget(document, page.properties.items.items, 'MonitorHistoryEntry', 'history item');
  const { description: cursorDescription, ...cursorShape } = page.properties.nextCursor;
  assert(isDeepStrictEqual(cursorShape, { type: ['string', 'null'], minLength: 88, maxLength: 88, pattern: '^[A-Za-z0-9_-]{88}$' }), 'history cursor nullable schema must be exact');
  assert(isDeepStrictEqual(page.allOf, [{ if: { properties: { items: { maxItems: 0 } } }, then: { properties: { nextCursor: { const: null } } } }]), 'history empty continuation rule must be exact');
  const entry = document.components.schemas.MonitorHistoryEntry;
  assertOneOfRefs(
    entry,
    [
      '#/components/schemas/LatestHTTPResponseResult',
      '#/components/schemas/LatestFailureResult',
      '#/components/schemas/LatestWorkerTimeoutResult',
    ],
    'MonitorHistoryEntry',
  );
  for (const name of ['empty', 'page', 'continuation']) {
    const value = readJSONFixture(repositoryRoot, 'monitor-history-' + name + '.json');
    assertExactKeys(value, ['items', 'nextCursor'], 'history page fixture');
    assert(Array.isArray(value.items) && value.items.length <= 50, 'history item count');
    assert(value.nextCursor === null || (typeof value.nextCursor === 'string' && /^[A-Za-z0-9_-]{88}$/.test(value.nextCursor)), 'history cursor representation');
    assert(value.items.length > 0 || value.nextCursor === null, 'history empty continuation must be null');
    const seen = new Set();
    for (const item of value.items) {
      assertFixtureString(item.checkId, 'history checkId');
      assert(typeof item.checkId === 'string' && /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/.test(item.checkId) && item.checkId !== '00000000-0000-0000-0000-000000000000', 'history checkId must be a nonzero UUID');
      assert(!seen.has(item.checkId), 'history duplicate check ID');
      seen.add(item.checkId);
      assertFixtureString(item.completedAt, 'history completedAt');
      assertUTCTimestamp(item.completedAt, 'history completedAt');
      if (item.resultKind === 'http_response') {
        assert(Number.isInteger(item.httpStatus) && item.httpStatus >= 100 && item.httpStatus <= 599, 'history httpStatus range');
        assert(Number.isInteger(item.durationMs) && item.durationMs >= 0 && item.durationMs <= 20000, 'history durationMs range');
      } else if (item.resultKind === 'worker_timeout') {
        assert(item.httpStatus === undefined && item.durationMs === undefined, 'history worker timeout shape');
      } else {
        assert(
          ['dns_error', 'policy_rejected', 'timeout', 'connect_error', 'tls_error', 'protocol_error', 'internal_error'].includes(item.resultKind),
          'history resultKind must be a classified failure',
        );
        assert(Number.isInteger(item.durationMs) && item.durationMs >= 0 && item.durationMs <= 20000, 'history durationMs range');
        assert(item.httpStatus === undefined, 'history failure cannot expose httpStatus');
      }
    }
    if (value.nextCursor !== null) {
      const last = value.items.at(-1);
      const match = /^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,6}))?Z$/.exec(last.completedAt);
      assert(match, 'history persisted microsecond time');
      const payload = '2|' + match[1] + '.' + (match[2] || '').padEnd(6, '0') + 'Z|' + last.checkId;
      assert(value.nextCursor === Buffer.from(payload).toString('base64url'), 'history continuation key must equal last included CheckRun');
    }
  }
}

function validateIdentity(document, repositoryRoot) {
  const nonzeroUuid = (value) => typeof value === 'string'
    && /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/.test(value)
    && value !== '00000000-0000-0000-0000-0000-000000000000';
  const cacheControlAll = (operation, label) => {
    for (const [code, response] of Object.entries(operation.responses)) {
      assertStringConst(response.headers?.['Cache-Control']?.schema, 'no-store', label + ' ' + code + ' Cache-Control');
    }
  };

  const loginPath = document.paths['/auth/login'];
  assert(isObject(loginPath), 'login path item must be an object');
  assertExactSet(operationMethods(loginPath), ['post'], '/auth/login operations');
  const login = loginPath.post;
  assert(isObject(login) && login.operationId === 'login', 'login operationId must be login');
  assert(own(login, 'security') && isDeepStrictEqual(login.security, []), 'login security must be explicitly empty');
  assert(login['x-max-request-body-bytes'] === 4096, 'login body budget must be 4096');
  assert(isObject(login.requestBody) && login.requestBody.required === true, 'login requestBody must exist');
  assertSchemaTarget(document, login.requestBody.content['application/json'].schema, 'LoginRequest', 'login request schema');
  assertExactKeys(login.responses, ['200', '400', '401', '405', '429', '500'], 'login responses');
  assertResponseContent(document, login.responses['200'], 'application/json', 'SessionUser', 'login 200');
  assertProblemResponses(document, login, ['400', '401', '405', '429', '500'], 'login');
  assertStringConst(login.responses['405'].headers?.Allow?.schema, 'POST', 'login 405 Allow');
  assert(login.responses['429'].headers?.['Retry-After']?.schema?.type === 'integer', 'login 429 must define Retry-After');
  cacheControlAll(login, 'login');

  const logoutPath = document.paths['/auth/logout'];
  assert(isObject(logoutPath), 'logout path item must be an object');
  assertExactSet(operationMethods(logoutPath), ['post'], '/auth/logout operations');
  const logout = logoutPath.post;
  assert(isObject(logout) && logout.operationId === 'logout', 'logout operationId must be logout');
  assertOperationSecurity(logout, 'logout');
  assertExactKeys(logout.responses, ['204', '401', '405', '500'], 'logout responses');
  assert(!own(logout.responses['204'], 'content'), 'logout 204 content must be absent');
  assertProblemResponses(document, logout, ['401', '405', '500'], 'logout');
  assertStringConst(logout.responses['405'].headers?.Allow?.schema, 'POST', 'logout 405 Allow');
  cacheControlAll(logout, 'logout');

  const mePath = document.paths['/auth/me'];
  assert(isObject(mePath), 'me path item must be an object');
  assertExactSet(operationMethods(mePath), ['get'], '/auth/me operations');
  const me = mePath.get;
  assert(isObject(me) && me.operationId === 'getCurrentIdentity', 'me operationId must be getCurrentIdentity');
  assertOperationSecurity(me, 'me');
  assertExactKeys(me.responses, ['200', '401', '405', '500'], 'me responses');
  assertResponseContent(document, me.responses['200'], 'application/json', 'SessionUser', 'me 200');
  assertProblemResponses(document, me, ['401', '405', '500'], 'me');
  assertStringConst(me.responses['405'].headers?.Allow?.schema, 'GET', 'me 405 Allow');
  cacheControlAll(me, 'me');

  const usersPath = document.paths['/admin/users'];
  assert(isObject(usersPath), 'admin users path item must be an object');
  assertExactSet(operationMethods(usersPath), ['get', 'post'], '/admin/users operations');
  const listUsers = usersPath.get;
  assert(isObject(listUsers) && listUsers.operationId === 'listUsers', 'listUsers operationId must be listUsers');
  assertOperationSecurity(listUsers, 'list users');
  assertExactKeys(listUsers.responses, ['200', '401', '403', '405', '500'], 'list users responses');
  assertResponseContent(document, listUsers.responses['200'], 'application/json', 'UserListPage', 'list users 200');
  assertProblemResponses(document, listUsers, ['401', '403', '405', '500'], 'list users');
  assertStringConst(listUsers.responses['405'].headers?.Allow?.schema, 'GET, POST', 'list users 405 Allow');
  cacheControlAll(listUsers, 'list users');
  const createUser = usersPath.post;
  assert(isObject(createUser) && createUser.operationId === 'createUser', 'createUser operationId must be createUser');
  assertOperationSecurity(createUser, 'create user');
  assert(createUser['x-max-request-body-bytes'] === 4096, 'create user body budget must be 4096');
  assert(isObject(createUser.requestBody) && createUser.requestBody.required === true, 'create user requestBody must exist');
  assertSchemaTarget(document, createUser.requestBody.content['application/json'].schema, 'CreateUserRequest', 'create user request schema');
  assertExactKeys(createUser.responses, ['201', '400', '401', '403', '405', '409', '500'], 'create user responses');
  assertResponseContent(document, createUser.responses['201'], 'application/json', 'UserAdminView', 'create user 201');
  assertProblemResponses(document, createUser, ['400', '401', '403', '405', '409', '500'], 'create user');
  assertStringConst(createUser.responses['405'].headers?.Allow?.schema, 'GET, POST', 'create user 405 Allow');
  cacheControlAll(createUser, 'create user');

  const assertUserIDParameter = (operation, label) => {
    assert(Array.isArray(operation.parameters) && operation.parameters.length === 1, label + ' requires one parameter');
    const parameter = operation.parameters[0];
    assert(parameter.name === 'userId' && parameter.in === 'path' && parameter.required === true, label + ' userId must be a required path parameter');
    assertStringFormat(parameter.schema, 'uuid', label + ' userId');
  };
  const rolePath = document.paths['/admin/users/{userId}/role'];
  assert(isObject(rolePath), 'set role path item must be an object');
  assertExactSet(operationMethods(rolePath), ['patch'], '/admin/users/{userId}/role operations');
  const setRole = rolePath.patch;
  assert(isObject(setRole) && setRole.operationId === 'setUserRole', 'setUserRole operationId must be setUserRole');
  assertOperationSecurity(setRole, 'set user role');
  assertUserIDParameter(setRole, 'set user role');
  assertSchemaTarget(document, setRole.requestBody.content['application/json'].schema, 'SetUserRoleRequest', 'set user role request schema');
  assertExactKeys(setRole.responses, ['200', '400', '401', '403', '404', '405', '409', '500'], 'set user role responses');
  assertResponseContent(document, setRole.responses['200'], 'application/json', 'UserAdminView', 'set user role 200');
  assertProblemResponses(document, setRole, ['400', '401', '403', '404', '405', '409', '500'], 'set user role');
  assertStringConst(setRole.responses['405'].headers?.Allow?.schema, 'PATCH', 'set user role 405 Allow');
  cacheControlAll(setRole, 'set user role');

  const disabledPath = document.paths['/admin/users/{userId}/disabled'];
  assert(isObject(disabledPath), 'set disabled path item must be an object');
  assertExactSet(operationMethods(disabledPath), ['patch'], '/admin/users/{userId}/disabled operations');
  const setDisabled = disabledPath.patch;
  assert(isObject(setDisabled) && setDisabled.operationId === 'setUserDisabled', 'setUserDisabled operationId must be setUserDisabled');
  assertOperationSecurity(setDisabled, 'set user disabled');
  assertUserIDParameter(setDisabled, 'set user disabled');
  assertSchemaTarget(document, setDisabled.requestBody.content['application/json'].schema, 'SetUserDisabledRequest', 'set user disabled request schema');
  assertExactKeys(setDisabled.responses, ['200', '400', '401', '403', '404', '405', '409', '500'], 'set user disabled responses');
  assertResponseContent(document, setDisabled.responses['200'], 'application/json', 'UserAdminView', 'set user disabled 200');
  assertProblemResponses(document, setDisabled, ['400', '401', '403', '404', '405', '409', '500'], 'set user disabled');
  assertStringConst(setDisabled.responses['405'].headers?.Allow?.schema, 'PATCH', 'set user disabled 405 Allow');
  cacheControlAll(setDisabled, 'set user disabled');

  const deletePath = document.paths['/admin/users/{userId}'];
  assert(isObject(deletePath), 'delete user path item must be an object');
  assertExactSet(operationMethods(deletePath), ['delete'], '/admin/users/{userId} operations');
  const deleteUser = deletePath.delete;
  assert(isObject(deleteUser) && deleteUser.operationId === 'deleteUser', 'deleteUser operationId must be deleteUser');
  assertOperationSecurity(deleteUser, 'delete user');
  assertUserIDParameter(deleteUser, 'delete user');
  assertExactKeys(deleteUser.responses, ['204', '400', '401', '403', '404', '405', '409', '500'], 'delete user responses');
  assert(!own(deleteUser.responses['204'], 'content'), 'delete user 204 content must be absent');
  assertProblemResponses(document, deleteUser, ['400', '401', '403', '404', '405', '409', '500'], 'delete user');
  assertStringConst(deleteUser.responses['405'].headers?.Allow?.schema, 'DELETE', 'delete user 405 Allow');
  cacheControlAll(deleteUser, 'delete user');

  const schemas = document.components.schemas;
  assertObjectShape(schemas.LoginRequest, ['username', 'password'], ['username', 'password'], 'LoginRequest');
  assert(schemas.LoginRequest.properties.username.type === 'string', 'LoginRequest.username must be string');
  assertStringFormat(schemas.LoginRequest.properties.password, 'password', 'LoginRequest.password');
  assertObjectShape(schemas.SessionUser, ['id', 'username', 'role'], ['id', 'username', 'role'], 'SessionUser');
  assertStringFormat(schemas.SessionUser.properties.id, 'uuid', 'SessionUser.id');
  assertStringEnum(schemas.SessionUser.properties.role, ['admin', 'operator', 'viewer'], 'SessionUser.role');
  assertObjectShape(schemas.CreateUserRequest, ['username', 'password', 'role'], ['username', 'password', 'role'], 'CreateUserRequest');
  assertStringFormat(schemas.CreateUserRequest.properties.password, 'password', 'CreateUserRequest.password');
  assertStringEnum(schemas.CreateUserRequest.properties.role, ['admin', 'operator', 'viewer'], 'CreateUserRequest.role');
  assertObjectShape(schemas.SetUserRoleRequest, ['role'], ['role'], 'SetUserRoleRequest');
  assertStringEnum(schemas.SetUserRoleRequest.properties.role, ['admin', 'operator', 'viewer'], 'SetUserRoleRequest.role');
  assertObjectShape(schemas.SetUserDisabledRequest, ['disabled'], ['disabled'], 'SetUserDisabledRequest');
  assert(schemas.SetUserDisabledRequest.properties.disabled.type === 'boolean', 'SetUserDisabledRequest.disabled must be boolean');
  assertObjectShape(schemas.UserAdminView, ['id', 'username', 'role', 'disabled', 'createdAt'], ['id', 'username', 'role', 'disabled', 'createdAt'], 'UserAdminView');
  assertStringFormat(schemas.UserAdminView.properties.id, 'uuid', 'UserAdminView.id');
  assertStringEnum(schemas.UserAdminView.properties.role, ['admin', 'operator', 'viewer'], 'UserAdminView.role');
  assert(schemas.UserAdminView.properties.disabled.type === 'boolean', 'UserAdminView.disabled must be boolean');
  assertStringFormat(schemas.UserAdminView.properties.createdAt, 'date-time', 'UserAdminView.createdAt');
  assertObjectShape(schemas.UserListPage, ['items'], ['items'], 'UserListPage');
  assertSchemaTarget(document, schemas.UserListPage.properties.items.items, 'UserAdminView', 'user list item');

  const sessionUser = readJSONFixture(repositoryRoot, 'auth-session-user.json');
  assertExactKeys(sessionUser, ['id', 'username', 'role'], 'session user fixture');
  assert(nonzeroUuid(sessionUser.id), 'session user id must be a nonzero UUID');
  assert(typeof sessionUser.username === 'string' && sessionUser.username.length > 0, 'session user username must be present');
  assert(['admin', 'operator', 'viewer'].includes(sessionUser.role), 'session user role must be closed');

  const assertAdminView = (value, label) => {
    assertExactKeys(value, ['id', 'username', 'role', 'disabled', 'createdAt'], label);
    assert(nonzeroUuid(value.id), label + ' id must be a nonzero UUID');
    assert(['admin', 'operator', 'viewer'].includes(value.role), label + ' role must be closed');
    assert(typeof value.disabled === 'boolean', label + ' disabled must be boolean');
    assertFixtureString(value.createdAt, label + ' createdAt');
    assertUTCTimestamp(value.createdAt, label + ' createdAt');
  };
  assertAdminView(readJSONFixture(repositoryRoot, 'admin-user.json'), 'admin user fixture');
  const list = readJSONFixture(repositoryRoot, 'admin-user-list.json');
  assertExactKeys(list, ['items'], 'user list fixture');
  assert(Array.isArray(list.items) && list.items.length > 0, 'user list fixture items must be a non-empty array');
  for (const item of list.items) assertAdminView(item, 'user list item fixture');
}

function validateSystemStatus(document, repositoryRoot) {
  const pathItem = document.paths['/system/status'];
  assert(isObject(pathItem), 'system status path item must be an object');
  assertExactSet(operationMethods(pathItem), ['get'], '/system/status operations');
  const operation = pathItem.get;
  assert(isObject(operation) && operation.operationId === 'getSystemStatus', 'system status operationId must be getSystemStatus');
  assertOperationSecurity(operation, 'system status');
  assert(operation['x-max-response-body-bytes'] === 4096, 'system status body budget must be 4096');
  assert(!own(operation, 'parameters') || (Array.isArray(operation.parameters) && operation.parameters.length === 0), 'system status must not define parameters');
  assertExactKeys(operation.responses, ['200', '400', '401', '405', '500'], 'system status responses');
  assertResponseContent(document, operation.responses['200'], 'application/json', 'SystemStatus', 'system status 200');
  assertProblemResponses(document, operation, ['400', '401', '405', '500'], 'system status');
  assertStringConst(operation.responses['405'].headers?.Allow?.schema, 'GET', 'system status 405 Allow');
  for (const [code, response] of Object.entries(operation.responses)) {
    assertStringConst(response.headers?.['Cache-Control']?.schema, 'no-store', 'system status ' + code + ' Cache-Control');
  }
  const status = document.components.schemas.SystemStatus;
  assertObjectShape(status, ['status', 'apiVersion', 'schemaCompatibility'], ['status', 'apiVersion', 'schemaCompatibility'], 'SystemStatus');
  assertStringEnum(status.properties.status, ['ready', 'not_ready'], 'SystemStatus.status');
  assert(status.properties.apiVersion?.pattern === '^[0-9]+\\.[0-9]+\\.[0-9]+$', 'SystemStatus.apiVersion pattern must be exact');
  assertStringEnum(status.properties.schemaCompatibility, ['compatible', 'incompatible'], 'SystemStatus.schemaCompatibility');
  for (const name of ['ready', 'not-ready']) {
    const value = readJSONFixture(repositoryRoot, 'system-status-' + name + '.json');
    assertExactKeys(value, ['status', 'apiVersion', 'schemaCompatibility'], 'system status fixture');
    assert(value.status === (name === 'ready' ? 'ready' : 'not_ready'), 'system status fixture status');
    assert(value.apiVersion === '0.1.0', 'system status fixture apiVersion must be 0.1.0');
    assert(/^[0-9]+\.[0-9]+\.[0-9]+$/.test(value.apiVersion), 'system status fixture apiVersion shape');
    assert(value.schemaCompatibility === (name === 'ready' ? 'compatible' : 'incompatible'), 'system status fixture schemaCompatibility');
  }
}

function validateOpenIncidents(document, repositoryRoot) {
  const pathItem = document.paths['/incidents'];
  assert(isObject(pathItem), 'open incidents path item must be an object');
  assertExactSet(operationMethods(pathItem), ['get'], '/incidents operations');
  const operation = pathItem.get;
  assert(isObject(operation) && operation.operationId === 'listOpenIncidents', 'open incidents operationId must be listOpenIncidents');
  assertOperationSecurity(operation, 'open incidents');
  assert(operation['x-max-response-body-bytes'] === 245760, 'open incidents body budget must be 245760');
  assert(Array.isArray(operation.parameters) && operation.parameters.length === 2, 'open incidents requires limit/cursor parameters');
  const [limit, cursor] = operation.parameters;
  assert(limit.name === 'limit' && limit.in === 'query' && limit.required === false, 'open incidents limit parameter');
  assertIntegerRange(limit.schema, 1, 50, 'open incidents limit');
  assert(limit.schema.default === 20, 'open incidents limit default must be 20');
  assert(cursor.name === 'cursor' && cursor.in === 'query' && cursor.required === false, 'open incidents cursor parameter');
  assert(isDeepStrictEqual(cursor.schema, { type: 'string', minLength: 88, maxLength: 88, pattern: '^[A-Za-z0-9_-]{88}$' }), 'open incidents cursor schema must be exact');
  assertExactKeys(operation.responses, ['200', '400', '401', '405', '500'], 'open incidents responses');
  assertResponseContent(document, operation.responses['200'], 'application/json', 'MonitorOpenIncidentsPage', 'open incidents 200');
  assertProblemResponses(document, operation, ['400', '401', '405', '500'], 'open incidents');
  assertStringConst(operation.responses['405'].headers?.Allow?.schema, 'GET', 'open incidents 405 Allow');
  for (const [code, response] of Object.entries(operation.responses)) {
    assertStringConst(response.headers?.['Cache-Control']?.schema, 'no-store', 'open incidents ' + code + ' Cache-Control');
  }
  const page = document.components.schemas.MonitorOpenIncidentsPage;
  assertObjectShape(page, ['items', 'nextCursor'], ['items', 'nextCursor'], 'MonitorOpenIncidentsPage');
  assert(page.properties.items.type === 'array' && page.properties.items.maxItems === 50, 'open incidents items cap must be 50');
  assertSchemaTarget(document, page.properties.items.items, 'MonitorOpenIncident', 'open incidents item');
  const { description: cursorDescription, ...cursorShape } = page.properties.nextCursor;
  assert(isDeepStrictEqual(cursorShape, { type: ['string', 'null'], minLength: 88, maxLength: 88, pattern: '^[A-Za-z0-9_-]{88}$' }), 'open incidents cursor nullable schema must be exact');
  assert(isDeepStrictEqual(page.allOf, [{ if: { properties: { items: { maxItems: 0 } } }, then: { properties: { nextCursor: { const: null } } } }]), 'open incidents empty continuation rule must be exact');
  const incident = document.components.schemas.MonitorOpenIncident;
  assertObjectShape(incident, ['incidentId', 'monitorId', 'openedAt', 'openingReason'], ['incidentId', 'monitorId', 'openedAt', 'openingReason'], 'MonitorOpenIncident');
  assertStringFormat(incident.properties.incidentId, 'uuid', 'MonitorOpenIncident.incidentId');
  assertStringFormat(incident.properties.monitorId, 'uuid', 'MonitorOpenIncident.monitorId');
  assertStringFormat(incident.properties.openedAt, 'date-time', 'MonitorOpenIncident.openedAt');
  assertStringEnum(incident.properties.openingReason, ['unexpected_http_status', 'probe_failure'], 'MonitorOpenIncident.openingReason');
  const nonzeroUuid = (value) => typeof value === 'string'
    && /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/.test(value)
    && value !== '00000000-0000-0000-0000-0000-000000000000';
  for (const name of ['page', 'empty']) {
    const value = readJSONFixture(repositoryRoot, 'open-incidents-' + name + '.json');
    assertExactKeys(value, ['items', 'nextCursor'], 'open incidents page fixture');
    assert(Array.isArray(value.items) && value.items.length <= 50, 'open incidents item count');
    assert(value.nextCursor === null || (typeof value.nextCursor === 'string' && /^[A-Za-z0-9_-]{88}$/.test(value.nextCursor)), 'open incidents cursor representation');
    assert(value.items.length > 0 || value.nextCursor === null, 'open incidents empty continuation must be null');
    const seen = new Set();
    for (const item of value.items) {
      assert(isObject(item), 'open incidents item must be an object');
      assertExactKeys(item, ['incidentId', 'monitorId', 'openedAt', 'openingReason'], 'open incidents item');
      assert(nonzeroUuid(item.incidentId), 'open incidents incidentId must be a nonzero UUID');
      assert(nonzeroUuid(item.monitorId), 'open incidents monitorId must be a nonzero UUID');
      assert(!seen.has(item.incidentId), 'open incidents duplicate incident ID');
      seen.add(item.incidentId);
      assertFixtureString(item.openedAt, 'open incidents openedAt');
      assertUTCTimestamp(item.openedAt, 'open incidents openedAt');
      assert(['unexpected_http_status', 'probe_failure'].includes(item.openingReason), 'open incidents openingReason must be a closed reason');
    }
  }
}

function validateIncidents(document, repositoryRoot) {
  const pathItem = document.paths['/monitors/{monitorId}/incidents'];
  assert(isObject(pathItem), 'incidents path item must be an object');
  assertExactSet(operationMethods(pathItem), ['get'], '/monitors/{monitorId}/incidents operations');
  const operation = pathItem.get;
  assert(isObject(operation) && operation.operationId === 'getMonitorIncidents', 'incidents operationId must be getMonitorIncidents');
  assertOperationSecurity(operation, 'incidents');
  assert(operation['x-max-response-body-bytes'] === 245760, 'incidents body budget must be 245760');
  assert(Array.isArray(operation.parameters) && operation.parameters.length === 3, 'incidents requires monitorId/limit/cursor parameters');
  const monitorIdParameter = operation.parameters[0];
  assert(monitorIdParameter.name === 'monitorId' && monitorIdParameter.in === 'path' && monitorIdParameter.required === true, 'incidents monitorId must be a required path parameter');
  assertStringFormat(monitorIdParameter.schema, 'uuid', 'incidents monitorId');
  const [limit, cursor] = [operation.parameters[1], operation.parameters[2]];
  assert(limit.name === 'limit' && limit.in === 'query' && limit.required === false, 'incidents limit parameter');
  assertIntegerRange(limit.schema, 1, 50, 'incidents limit');
  assert(limit.schema.default === 20, 'incidents limit default must be 20');
  assert(cursor.name === 'cursor' && cursor.in === 'query' && cursor.required === false, 'incidents cursor parameter');
  assert(isDeepStrictEqual(cursor.schema, { type: 'string', minLength: 88, maxLength: 88, pattern: '^[A-Za-z0-9_-]{88}$' }), 'incidents cursor schema must be exact');
  assertExactKeys(operation.responses, ['200', '400', '401', '404', '405', '500'], 'incidents responses');
  assertResponseContent(document, operation.responses['200'], 'application/json', 'MonitorIncidentPage', 'incidents 200');
  assertProblemResponses(document, operation, ['400', '401', '404', '405', '500'], 'incidents');
    assertStringConst(operation.responses['405'].headers?.Allow?.schema, 'GET', 'incidents 405 Allow');
  for (const [code, response] of Object.entries(operation.responses)) {
    assertStringConst(response.headers?.['Cache-Control']?.schema, 'no-store', 'incidents ' + code + ' Cache-Control');
  }
  const page = document.components.schemas.MonitorIncidentPage;
  assertObjectShape(page, ['items', 'nextCursor'], ['items', 'nextCursor'], 'MonitorIncidentPage');
  assert(page.properties.items.type === 'array' && page.properties.items.maxItems === 50, 'incidents items cap must be 50');
  assertSchemaTarget(document, page.properties.items.items, 'MonitorIncident', 'incidents item');
  const { description: cursorDescription, ...cursorShape } = page.properties.nextCursor;
  assert(isDeepStrictEqual(cursorShape, { type: ['string', 'null'], minLength: 88, maxLength: 88, pattern: '^[A-Za-z0-9_-]{88}$' }), 'incidents cursor nullable schema must be exact');
  assert(isDeepStrictEqual(page.allOf, [{ if: { properties: { items: { maxItems: 0 } } }, then: { properties: { nextCursor: { const: null } } } }]), 'incidents empty continuation rule must be exact');
  const incident = document.components.schemas.MonitorIncident;
  assertObjectShape(incident, ['incidentId', 'openedAt', 'resolvedAt', 'openingReason', 'openedByCheckId', 'resolvedByCheckId'], ['incidentId', 'openedAt', 'openingReason'], 'MonitorIncident');
  assertStringFormat(incident.properties.incidentId, 'uuid', 'MonitorIncident.incidentId');
  assertStringFormat(incident.properties.openedAt, 'date-time', 'MonitorIncident.openedAt');
  assertStringFormat(incident.properties.resolvedAt, 'date-time', 'MonitorIncident.resolvedAt');
  assertStringEnum(incident.properties.openingReason, ['unexpected_http_status', 'probe_failure'], 'MonitorIncident.openingReason');
  assertStringFormat(incident.properties.openedByCheckId, 'uuid', 'MonitorIncident.openedByCheckId');
  assertStringFormat(incident.properties.resolvedByCheckId, 'uuid', 'MonitorIncident.resolvedByCheckId');
  const nonzeroUuid = (value) => typeof value === 'string'
    && /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/.test(value)
    && value !== '00000000-0000-0000-0000-000000000000';
  for (const name of ['open', 'resolved', 'null-evidence', 'empty-page']) {
    const value = readJSONFixture(repositoryRoot, 'incidents-' + name + '.json');
    assertExactKeys(value, ['items', 'nextCursor'], 'incidents page fixture');
    assert(Array.isArray(value.items) && value.items.length <= 50, 'incidents item count');
    assert(value.nextCursor === null || (typeof value.nextCursor === 'string' && /^[A-Za-z0-9_-]{88}$/.test(value.nextCursor)), 'incidents cursor representation');
    assert(value.items.length > 0 || value.nextCursor === null, 'incidents empty continuation must be null');
    const seen = new Set();
    for (const item of value.items) {
      assert(isObject(item), 'incidents item must be an object');
      const allowed = ['incidentId', 'openedAt', 'resolvedAt', 'openingReason', 'openedByCheckId', 'resolvedByCheckId'];
      assert(Object.keys(item).every((key) => allowed.includes(key)), 'incidents item keys must be contracted');
      assert(['incidentId', 'openedAt', 'openingReason'].every((key) => own(item, key)), 'incidents required keys must be present');
      assert(nonzeroUuid(item.incidentId), 'incidents incidentId must be a nonzero UUID');
      assert(!seen.has(item.incidentId), 'incidents duplicate incident ID');
      seen.add(item.incidentId);
      assertFixtureString(item.openedAt, 'incidents openedAt');
      assertUTCTimestamp(item.openedAt, 'incidents openedAt');
      assert(['unexpected_http_status', 'probe_failure'].includes(item.openingReason), 'incidents openingReason must be a closed reason');
      for (const key of ['resolvedAt', 'openedByCheckId', 'resolvedByCheckId']) {
        if (own(item, key)) assert(item[key] !== null, 'incidents ' + key + ' must be omitted when null');
      }
      if (own(item, 'resolvedAt')) {
        assertUTCTimestamp(item.resolvedAt, 'incidents resolvedAt');
        assert(Date.parse(item.resolvedAt) >= Date.parse(item.openedAt), 'incidents resolvedAt must not precede openedAt');
      }
      if (own(item, 'openedByCheckId')) assert(nonzeroUuid(item.openedByCheckId), 'incidents openedByCheckId must be a nonzero UUID');
      if (own(item, 'resolvedByCheckId')) {
        assert(nonzeroUuid(item.resolvedByCheckId), 'incidents resolvedByCheckId must be a nonzero UUID');
        assert(own(item, 'resolvedAt'), 'incidents resolvedByCheckId requires resolvedAt');
      }
    }
    if (value.nextCursor !== null) {
      const last = value.items.at(-1);
      const match = /^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,6}))?Z$/.exec(last.openedAt);
      assert(match, 'incidents persisted microsecond time');
      const payload = '3|' + match[1] + '.' + (match[2] || '').padEnd(6, '0') + 'Z|' + last.incidentId;
      assert(value.nextCursor === Buffer.from(payload).toString('base64url'), 'incidents continuation key must equal last included incident');
    }
  }
  const invalid = readJSONFixture(repositoryRoot, 'incidents-invalid.json');
  assertExactKeys(invalid, ['type', 'title', 'status', 'detail'], 'incidents invalid fixture');
  assert(invalid.status === 400, 'incidents invalid fixture status must be 400');
}

function validateDeletion(document, repositoryRoot) {
  const label = 'deletion';
  const pathItem = document.paths['/monitors/{monitorId}'];
  const operation = pathItem.delete;
  assert(isObject(operation), 'deletion operation must exist');
  assertOperationSecurity(operation, label);
  assert(operation.operationId === 'deleteMonitor', 'deletion operationId must be deleteMonitor');
  assert(Array.isArray(operation.parameters) && operation.parameters.length === 1, 'deletion requires one parameter');
  const parameter = operation.parameters[0];
  assert(parameter.name === 'monitorId' && parameter.in === 'path' && parameter.required === true, 'deletion MonitorID');
  assertStringFormat(parameter.schema, 'uuid', 'deletion MonitorID');
  assert(!own(operation, 'requestBody'), 'deletion must not accept a request body');
  assertExactKeys(operation.responses, ['204', '400', '401', '403', '404', '405', '500'], 'deletion responses');
  assert(!own(operation.responses['204'], 'content'), 'deletion 204 content must be absent');
  assertProblemResponses(document, operation, ['400', '401', '403', '404', '405', '500'], label);
  assertStringConst(operation.responses['405'].headers?.Allow?.schema, 'GET, PATCH, DELETE', 'deletion Allow');
  for (const response of Object.values(operation.responses)) {
    assertStringConst(response.headers?.['Cache-Control']?.schema, 'no-store', 'deletion Cache-Control');
  }
  const confirmed = readJSONFixture(repositoryRoot, 'monitor-delete-confirmed.json');
  assert(isDeepStrictEqual(confirmed, {}), 'deletion confirmed fixture must be the empty object');
  const unknown = readJSONFixture(repositoryRoot, 'monitor-delete-unknown.json');
  assertExactKeys(unknown, ['type', 'title', 'status', 'detail'], 'deletion unknown fixture');
  assert(unknown.status === 404, 'deletion unknown fixture status must be 404');
}

function validateScheduling(document, repositoryRoot) {
  const label = 'scheduling';
  const pathItem = document.paths['/monitors/{monitorId}/scheduling'];
  assert(!own(pathItem, 'servers'), 'scheduling path servers must be absent');
  assertExactSet(operationMethods(pathItem), ['get', 'put'], 'scheduling operations');
  const schema = document.components.schemas.MonitorScheduling;
  assertObjectShape(schema, ['state'], ['state'], 'MonitorScheduling');
  assertStringEnum(schema.properties.state, ['active', 'paused'], 'MonitorScheduling.state');
  for (const method of ['get', 'put']) {
    const operation = pathItem[method];
    assertOperationSecurity(operation, label);
    assert(operation.operationId === (method === 'get' ? 'getMonitorScheduling' : 'setMonitorScheduling'), 'scheduling operationId');
    assert(Array.isArray(operation.parameters) && operation.parameters.length === 1, 'scheduling requires one parameter');
    const parameter = operation.parameters[0];
    assert(parameter.name === 'monitorId' && parameter.in === 'path' && parameter.required === true, 'scheduling MonitorID');
    assertStringFormat(parameter.schema, 'uuid', 'scheduling MonitorID');
    const errors = method === 'get' ? ['400', '401', '404', '405', '500'] : ['400', '401', '403', '404', '405', '413', '415', '500'];
    assertExactKeys(operation.responses, ['200', ...errors], 'scheduling responses');
    assertResponseContent(document, operation.responses['200'], 'application/json', 'MonitorScheduling', 'scheduling 200');
    assertProblemResponses(document, operation, errors, label);
    assertStringConst(operation.responses['405'].headers?.Allow?.schema, 'GET, PUT', 'scheduling Allow');
    for (const response of Object.values(operation.responses)) assertStringConst(response.headers?.['Cache-Control']?.schema, 'no-store', 'scheduling Cache-Control');
    if (method === 'put') {
      assert(operation['x-max-request-body-bytes'] === 1024, 'scheduling body limit');
      assert(operation.requestBody?.required === true, 'scheduling body required');
      assertExactKeys(operation.requestBody.content, ['application/json'], 'scheduling media');
      assertSchemaTarget(document, operation.requestBody.content['application/json'].schema, 'MonitorScheduling', 'scheduling request');
    } else assert(!own(operation, 'requestBody'), 'scheduling GET must not have body');
  }
  for (const state of ['active', 'paused']) {
    const fixture = readJSONFixture(repositoryRoot, `monitor-scheduling-${state}.json`);
    assertExactKeys(fixture, ['state'], 'scheduling fixture');
    assert(fixture.state === state, 'scheduling fixture state');
  }
}

function validateInventory(document, repositoryRoot) {
  const operation = document.paths['/monitors'].get;
  assert(isObject(operation) && operation.operationId === 'listMonitors', 'inventory operationId must be listMonitors');
  assertOperationSecurity(operation, 'inventory');
  assert(operation['x-max-response-body-bytes'] === 245760, 'inventory body budget must be 245760');
  assert(operation['x-max-query-bytes'] === 128, 'inventory query budget must be 128');
  assert(Array.isArray(operation.parameters) && operation.parameters.length === 2, 'inventory requires limit/cursor parameters');
  const [limit, cursor] = operation.parameters;
  assert(limit.name === 'limit' && limit.in === 'query' && limit.required === false, 'inventory limit parameter');
  assertIntegerRange(limit.schema, 1, 50, 'inventory limit');
  assert(limit.schema.default === 20, 'inventory limit default must be 20');
  assert(cursor.name === 'cursor' && cursor.in === 'query' && cursor.required === false, 'inventory cursor parameter');
  assert(isDeepStrictEqual(cursor.schema, { type: 'string', minLength: 88, maxLength: 88, pattern: '^[A-Za-z0-9_-]{88}$' }), 'inventory cursor schema must be exact');
  assertExactKeys(operation.responses, ['200', '400', '401', '405', '500'], 'inventory responses');
  assertResponseContent(document, operation.responses['200'], 'application/json', 'MonitorInventoryPage', 'inventory 200');
  assertProblemResponses(document, operation, ['400', '401', '405', '500'], 'inventory');
    assertStringConst(operation.responses['405'].headers?.Allow?.schema, 'GET, POST', 'inventory 405 Allow');
  for (const [code, response] of Object.entries(operation.responses)) {
    assertStringConst(response.headers?.['Cache-Control']?.schema, 'no-store', 'inventory ' + code + ' Cache-Control');
  }
  const page = document.components.schemas.MonitorInventoryPage;
  assertObjectShape(page, ['items', 'nextCursor'], ['items', 'nextCursor'], 'MonitorInventoryPage');
  assert(page.properties.items.type === 'array' && page.properties.items.maxItems === 50, 'inventory items cap must be 50');
  assertSchemaTarget(document, page.properties.items.items, 'Monitor', 'inventory item');
  const { description: cursorDescription, ...cursorShape } = page.properties.nextCursor;
  assert(isDeepStrictEqual(cursorShape, { type: ['string', 'null'], minLength: 88, maxLength: 88, pattern: '^[A-Za-z0-9_-]{88}$' }), 'inventory cursor nullable schema must be exact');
  assert(isDeepStrictEqual(page.allOf, [{ if: { properties: { items: { maxItems: 0 } } }, then: { properties: { nextCursor: { const: null } } } }]), 'inventory empty continuation rule must be exact');
  for (const name of ['page', 'empty', 'final']) {
    const value = readJSONFixture(repositoryRoot, 'monitor-inventory-' + name + '.json');
    assertExactKeys(value, ['items', 'nextCursor'], 'inventory page fixture');
    assert(Array.isArray(value.items) && value.items.length <= 50, 'inventory item count');
    assert(value.nextCursor === null || (typeof value.nextCursor === 'string' && /^[A-Za-z0-9_-]{88}$/.test(value.nextCursor)), 'inventory cursor representation');
    assert(value.items.length > 0 || value.nextCursor === null, 'inventory empty continuation must be null');
    const ids = new Set();
    for (const monitor of value.items) {
      assertExactKeys(monitor, ['id', 'targetUrl', 'createdAt'], 'inventory Monitor');
      assert(typeof monitor.id === 'string' && /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/.test(monitor.id) && monitor.id !== '00000000-0000-0000-0000-000000000000', 'inventory Monitor ID');
      assert(!ids.has(monitor.id), 'inventory duplicate ID');
      ids.add(monitor.id);
      assert(typeof monitor.targetUrl === 'string' && /^https?:\/\//i.test(monitor.targetUrl), 'inventory target text');
      assertUTCTimestamp(monitor.createdAt, 'inventory createdAt');
    }
    if (value.nextCursor !== null) {
      const last = value.items.at(-1);
      const match = /^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,6}))?Z$/.exec(last.createdAt);
      assert(match, 'inventory persisted microsecond time');
      const payload = '1|' + match[1] + '.' + (match[2] || '').padEnd(6, '0') + 'Z|' + last.id;
      assert(value.nextCursor === Buffer.from(payload).toString('base64url'), 'inventory continuation key must equal last included Monitor');
    }
  }
}

const availabilityFixtureCases = [
  ['available', 'available', 'successful_response'], ['unavailable-http', 'unavailable', 'unexpected_http_status'],
  ['unavailable-probe', 'unavailable', 'probe_failure'], ['unavailable-recovering', 'unavailable', 'recovering'],
  ['unknown-no-result', 'unknown', 'no_result'],
  ['unknown-stale', 'unknown', 'stale_result'], ['unknown-future', 'unknown', 'future_result'],
  ['unknown-policy', 'unknown', 'policy_rejected'], ['unknown-execution', 'unknown', 'execution_failure'],
  ['unknown-awaiting-confirmation', 'unknown', 'awaiting_confirmation'],
];

function assertUTCTimestamp(value, label) {
  assert(typeof value === 'string' && /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?Z$/.test(value)
    && Number.isFinite(Date.parse(value))
    && new Date(value).toISOString().slice(0, 19) === value.slice(0, 19), `${label} must be a UTC timestamp`);
}

function validateAvailability(document, repositoryRoot) {
  const pathItem = document.paths['/monitors/{monitorId}/availability'];
  assert(isObject(pathItem), 'availability path item must be an object');
  assert(!own(pathItem, 'servers'), 'availability path item must not define servers');
  assertExactSet(operationMethods(pathItem), ['get'], 'availability operations');
  const operation = pathItem.get;
  assert(operation.operationId === 'getMonitorAvailability', 'operationId must be getMonitorAvailability');
  assertOperationSecurity(operation, 'availability');
  assert(Array.isArray(operation.parameters) && operation.parameters.length === 1, 'availability requires one parameter');
  const parameter = operation.parameters[0];
  assert(parameter.name === 'monitorId' && parameter.in === 'path' && parameter.required === true, 'availability monitorId must be a required path parameter');
  assertStringFormat(parameter.schema, 'uuid', 'availability monitorId');
  assertExactKeys(operation.responses, ['200', '400', '401', '404', '405', '500'], 'availability responses');
  assertResponseContent(document, operation.responses['200'], 'application/json', 'MonitorAvailability', 'availability 200');
  assertProblemResponses(document, operation, ['400', '401', '404', '405', '500'], 'availability');
  for (const [code, response] of Object.entries(operation.responses)) {
    assert(isObject(response.headers?.['Cache-Control']), `availability ${code} must define Cache-Control`);
    assertStringConst(response.headers['Cache-Control'].schema, 'no-store', `availability ${code} Cache-Control`);
  }
  const schemas = document.components.schemas;
  const variants = [
    ['AvailableMonitorAvailability', 'available', ['successful_response']],
    ['UnavailableMonitorAvailability', 'unavailable', ['unexpected_http_status', 'probe_failure', 'recovering']],
    ['UnknownMonitorAvailability', 'unknown', ['future_result', 'stale_result', 'policy_rejected', 'execution_failure', 'awaiting_confirmation']],
    ['NoResultMonitorAvailability', 'unknown', ['no_result']],
  ];
  assertOneOfRefs(schemas.MonitorAvailability, variants.map(([name]) => `#/components/schemas/${name}`), 'MonitorAvailability');
  for (const [name, status, reasons] of variants) {
    const schema = schemas[name];
    const keys = ['status', 'reason', 'evaluatedAt', ...(name === 'NoResultMonitorAvailability' ? [] : ['evidence'])];
    assertObjectShape(schema, keys, keys, name);
    assertStringConst(schema.properties.status, status, `${name}.status`);
    if (reasons.length === 1) assertStringConst(schema.properties.reason, reasons[0], `${name}.reason`);
    else assertStringEnum(schema.properties.reason, reasons, `${name}.reason`);
    assertStringFormat(schema.properties.evaluatedAt, 'date-time', `${name}.evaluatedAt`);
    if (name !== 'NoResultMonitorAvailability') assertSchemaTarget(document, schema.properties.evidence, 'MonitorAvailabilityEvidence', `${name}.evidence`);
  }
  const evidence = schemas.MonitorAvailabilityEvidence;
  assertObjectShape(evidence, ['checkId', 'completedAt'], ['checkId', 'completedAt'], 'MonitorAvailabilityEvidence');
  assertStringFormat(evidence.properties.checkId, 'uuid', 'MonitorAvailabilityEvidence.checkId');
  assertStringFormat(evidence.properties.completedAt, 'date-time', 'MonitorAvailabilityEvidence.completedAt');
  for (const [name, status, reason] of availabilityFixtureCases) {
    const payload = readJSONFixture(repositoryRoot, `availability-${name}.json`);
    assertExactKeys(payload, ['status', 'reason', 'evaluatedAt', ...(reason === 'no_result' ? [] : ['evidence'])], `availability-${name} fixture`);
    assert(payload.status === status && payload.reason === reason, `availability-${name} status/reason must match its variant`);
    assertUTCTimestamp(payload.evaluatedAt, `availability-${name}.evaluatedAt`);
    if (reason !== 'no_result') {
      assertExactKeys(payload.evidence, ['checkId', 'completedAt'], `availability-${name}.evidence`);
      assert(typeof payload.evidence.checkId === 'string' && /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(payload.evidence.checkId), `availability-${name}.checkId must be a UUID`);
      assertUTCTimestamp(payload.evidence.completedAt, `availability-${name}.completedAt`);
    }
  }
}

function main() {
  const [bundlePath, repositoryRoot = '.'] = process.argv.slice(2);
  if (!bundlePath) {
    console.error('Usage: check-public-contract.mjs <bundled-json> [repository-root]');
    process.exit(2);
  }

  try {
    const raw = fs.readFileSync(bundlePath, 'utf8');
    const document = JSON.parse(raw);
    validatePublicContract(document, repositoryRoot);
    console.log('Public contract semantic check: PASS');
  } catch (error) {
    if (error instanceof ContractInvariantError) {
      console.error(`Public contract invariant failed: ${error.message}`);
      process.exit(1);
    }
    console.error(`Public contract check failed: ${error.message}`);
    process.exit(1);
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  main();
}
