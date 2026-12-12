import { requestJson } from '../../shared/api/http';
import { decodeMonitorScheduling } from './scheduling';
import { decodeInventoryPage, decodeInventoryProblem } from './inventory';
import {
  decodeIncidentPage,
  decodeMonitorHistoryPage,
  decodeOpenIncidentPage,
  decodeSessionUser,
  decodeSystemStatus,
  decodeUserAdminView,
  decodeUserListPage,
} from './decode';
import {
  decodeAvailability,
  decodeLatestResult,
  decodeMonitor,
  ResponseDecodeError,
} from './decode';
import type { MonitorClient, ReadResult } from './model';
import type { components } from '../../shared/api/public.generated';

const uncertain = {
  kind: 'uncertain',
  message:
    'The Monitor may have been created. Retrying can create a duplicate.',
} as const;

// Server problem details for user administration are fixed safe strings;
// surface the known ones verbatim so guards (duplicate username, last
// admin) read clearly, and keep everything else generic.
const knownUserDetails = new Set([
  'The username is already taken.',
  'The last admin cannot be removed or demoted.',
  'The last admin cannot be disabled.',
  'The last admin cannot be deleted.',
  'The user was not found.',
  'The user request is invalid.',
]);

function userProblemMessage(value: unknown, status: number): string {
  if (
    value !== null &&
    typeof value === 'object' &&
    !Array.isArray(value) &&
    typeof (value as { detail?: unknown }).detail === 'string' &&
    knownUserDetails.has((value as { detail: string }).detail)
  )
    return (value as { detail: string }).detail;
  if (status === 403) return 'The admin role is required.';
  if (status === 404) return 'The user was not found.';
  return 'The user request failed.';
}

async function userMutation<T>(
  fetchImpl: typeof fetch,
  path: string,
  method: 'PATCH',
  body: unknown,
  signal: AbortSignal,
  decode: (value: unknown) => T,
): Promise<ReadResult<T>> {
  try {
    const response = await requestJson(fetchImpl, path, {
      method,
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
      signal,
    });
    if (response.status !== 200)
      return {
        kind: 'error',
        error: {
          kind: 'http',
          status: response.status,
          message: userProblemMessage(response.value, response.status),
        },
      };
    return { kind: 'success', data: decode(response.value) };
  } catch (error) {
    return {
      kind: 'error',
      error: {
        kind:
          error instanceof ResponseDecodeError || error instanceof SyntaxError
            ? 'invalid_response'
            : 'transport',
        message: 'Unable to update the user.',
      },
    };
  }
}
export function createMonitorClient(fetchImpl: typeof fetch): MonitorClient {
  async function read<T>(
    path: string,
    signal: AbortSignal,
    decode: (value: unknown) => T,
    empty?: () => T,
  ): Promise<ReadResult<T>> {
    try {
      const response = await requestJson(fetchImpl, path, {
        method: 'GET',
        signal,
      });
      if (response.status !== 200 && response.status !== 204)
        return {
          kind: 'error',
          error: {
            kind: 'http',
            status: response.status,
            message:
              response.status === 404
                ? 'Monitor not found.'
                : 'The read request failed.',
          },
        };
      return {
        kind: 'success',
        data:
          response.status === 204 && empty ? empty() : decode(response.value),
      };
    } catch (error) {
      return {
        kind: 'error',
        error: {
          kind:
            error instanceof ResponseDecodeError || error instanceof SyntaxError
              ? 'invalid_response'
              : 'transport',
          message: 'Unable to read a valid server response.',
        },
      };
    }
  }
  const resource = (id: string) => '/api/monitors/' + encodeURIComponent(id);
  return {
    getScheduling: (id, signal) =>
      read(resource(id) + '/scheduling', signal, decodeMonitorScheduling),
    async setScheduling(id, state, signal) {
      try {
        const response = await requestJson(
          fetchImpl,
          resource(id) + '/scheduling',
          {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ state }),
            signal,
          },
        );
        if ([400, 404, 413, 415].includes(response.status))
          return {
            kind: 'rejected',
            error: {
              kind: 'http',
              status: response.status,
              message:
                'Scheduling request rejected. Refresh scheduling state before another change.',
            },
          };
        if (response.status !== 200)
          return {
            kind: 'uncertain',
            error: {
              kind: 'http',
              status: response.status,
              message:
                'The scheduling write may have completed. Refresh scheduling state.',
            },
          };
        const data = decodeMonitorScheduling(response.value);
        if (data.state !== state) throw new ResponseDecodeError();
        return { kind: 'confirmed', data };
      } catch {
        return {
          kind: 'uncertain',
          error: {
            kind: 'transport',
            message:
              'The scheduling write may have completed. Refresh scheduling state.',
          },
        };
      }
    },
    async listMonitors(input, signal) {
      if (
        !Number.isInteger(input.limit) ||
        input.limit < 1 ||
        input.limit > 50 ||
        (input.cursor !== null &&
          (typeof input.cursor !== 'string' ||
            input.cursor.length !== 88 ||
            !/^[A-Za-z0-9_-]{88}$/.test(input.cursor)))
      )
        return {
          kind: 'error',
          error: {
            kind: 'invalid_response',
            message: 'The inventory query is invalid.',
          },
        };
      const path =
        '/api/monitors?limit=' +
        input.limit +
        (input.cursor === null ? '' : '&cursor=' + input.cursor);
      try {
        const response = await requestJson(fetchImpl, path, {
          method: 'GET',
          signal,
        });
        if (response.status === 204) throw new ResponseDecodeError();
        if (response.status !== 200)
          return {
            kind: 'error',
            error: {
              kind: 'http',
              status: response.status,
              message:
                response.status === 500 &&
                decodeInventoryProblem(response.value) === 'oversized'
                  ? 'A registered monitor exceeds the inventory response limit.'
                  : 'The inventory read request failed.',
            },
          };
        return {
          kind: 'success',
          data: decodeInventoryPage(response.value, input.limit),
        };
      } catch (error) {
        return {
          kind: 'error',
          error: {
            kind:
              error instanceof ResponseDecodeError ||
              error instanceof SyntaxError
                ? 'invalid_response'
                : 'transport',
            message: 'Unable to read a valid server response.',
          },
        };
      }
    },
    async createMonitor(targetUrl, signal) {
      const body: components['schemas']['CreateMonitorRequest'] = { targetUrl };
      try {
        const response = await requestJson(fetchImpl, '/api/monitors', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(body),
          signal,
        });
        if ([400, 403, 405, 413, 415, 422].includes(response.status))
          return {
            kind: 'rejected',
            message:
              'The request was rejected. Check the target URL and local access.',
          };
        if (response.status !== 201) return uncertain;
        return { kind: 'created', monitor: decodeMonitor(response.value) };
      } catch {
        return uncertain;
      }
    },
    async getHistory(id, cursor, signal) {
      try {
        const path =
          resource(id) +
          '/history' +
          (cursor ? '?cursor=' + encodeURIComponent(cursor) : '');
        const response = await requestJson(fetchImpl, path, {
          method: 'GET',
          signal,
        });
        if (response.status !== 200)
          return {
            kind: 'error',
            error: {
              kind: 'http',
              status: response.status,
              message:
                response.status === 404
                  ? 'Monitor not found.'
                  : 'The history read failed.',
            },
          };
        return {
          kind: 'success',
          data: decodeMonitorHistoryPage(response.value),
        };
      } catch (error) {
        return {
          kind: 'error',
          error: {
            kind:
              error instanceof ResponseDecodeError ||
              error instanceof SyntaxError
                ? 'invalid_response'
                : 'transport',
            message: 'Unable to read a valid server response.',
          },
        };
      }
    },
    async getIncidents(id, cursor, signal) {
      try {
        const path =
          resource(id) +
          '/incidents' +
          (cursor ? '?cursor=' + encodeURIComponent(cursor) : '');
        const response = await requestJson(fetchImpl, path, {
          method: 'GET',
          signal,
        });
        if (response.status !== 200)
          return {
            kind: 'error',
            error: {
              kind: 'http',
              status: response.status,
              message:
                response.status === 404
                  ? 'Monitor not found.'
                  : 'The incident read failed.',
            },
          };
        return {
          kind: 'success',
          data: decodeIncidentPage(response.value),
        };
      } catch (error) {
        return {
          kind: 'error',
          error: {
            kind:
              error instanceof ResponseDecodeError ||
              error instanceof SyntaxError
                ? 'invalid_response'
                : 'transport',
            message: 'Unable to read a valid server response.',
          },
        };
      }
    },
    async listOpenIncidents(cursor, signal) {
      try {
        const path =
          '/api/incidents' +
          (cursor ? '?cursor=' + encodeURIComponent(cursor) : '');
        const response = await requestJson(fetchImpl, path, {
          method: 'GET',
          signal,
        });
        if (response.status !== 200)
          return {
            kind: 'error',
            error: {
              kind: 'http',
              status: response.status,
              message: 'The open incident read failed.',
            },
          };
        return {
          kind: 'success',
          data: decodeOpenIncidentPage(response.value),
        };
      } catch (error) {
        return {
          kind: 'error',
          error: {
            kind:
              error instanceof ResponseDecodeError ||
              error instanceof SyntaxError
                ? 'invalid_response'
                : 'transport',
            message: 'Unable to read a valid server response.',
          },
        };
      }
    },
    async login(username, password, signal) {
      try {
        const response = await requestJson(fetchImpl, '/api/auth/login', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ username, password }),
          signal,
        });
        if (response.status === 200)
          return {
            kind: 'success',
            data: decodeSessionUser(response.value),
          };
        return {
          kind: 'error',
          error: {
            kind: 'http',
            status: response.status,
            message:
              response.status === 401
                ? 'Invalid username or password.'
                : response.status === 429
                  ? 'Too many failed attempts. Try again later.'
                  : 'Unable to log in. Check that the API is reachable.',
          },
        };
      } catch (error) {
        return {
          kind: 'error',
          error: {
            kind:
              error instanceof ResponseDecodeError ||
              error instanceof SyntaxError
                ? 'invalid_response'
                : 'transport',
            message: 'Unable to log in. Check that the API is reachable.',
          },
        };
      }
    },
    async logout(signal) {
      try {
        const response = await requestJson(fetchImpl, '/api/auth/logout', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          signal,
        });
        if (response.status !== 204)
          return {
            kind: 'error',
            error: {
              kind: 'http',
              status: response.status,
              message: 'Unable to log out.',
            },
          };
        return { kind: 'success', data: null };
      } catch (error) {
        return {
          kind: 'error',
          error: {
            kind:
              error instanceof ResponseDecodeError ||
              error instanceof SyntaxError
                ? 'invalid_response'
                : 'transport',
            message: 'Unable to log out.',
          },
        };
      }
    },
    me: (signal) => read('/api/auth/me', signal, decodeSessionUser),
    async listUsers(signal) {
      try {
        const response = await requestJson(fetchImpl, '/api/admin/users', {
          method: 'GET',
          signal,
        });
        if (response.status !== 200)
          return {
            kind: 'error',
            error: {
              kind: 'http',
              status: response.status,
              message:
                response.status === 403
                  ? 'The admin role is required.'
                  : 'The user list read failed.',
            },
          };
        return {
          kind: 'success',
          data: decodeUserListPage(response.value),
        };
      } catch (error) {
        return {
          kind: 'error',
          error: {
            kind:
              error instanceof ResponseDecodeError ||
              error instanceof SyntaxError
                ? 'invalid_response'
                : 'transport',
            message: 'Unable to read a valid server response.',
          },
        };
      }
    },
    async createUser(input, signal) {
      try {
        const response = await requestJson(fetchImpl, '/api/admin/users', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(input),
          signal,
        });
        if (response.status !== 201)
          return {
            kind: 'error',
            error: {
              kind: 'http',
              status: response.status,
              message: userProblemMessage(response.value, response.status),
            },
          };
        return {
          kind: 'success',
          data: decodeUserAdminView(response.value),
        };
      } catch (error) {
        return {
          kind: 'error',
          error: {
            kind:
              error instanceof ResponseDecodeError ||
              error instanceof SyntaxError
                ? 'invalid_response'
                : 'transport',
            message: 'Unable to create the user.',
          },
        };
      }
    },
    async setUserRole(id, role, signal) {
      return userMutation(
        fetchImpl,
        `/api/admin/users/${encodeURIComponent(id)}/role`,
        'PATCH',
        { role },
        signal,
        decodeUserAdminView,
      );
    },
    async setUserDisabled(id, disabled, signal) {
      return userMutation(
        fetchImpl,
        `/api/admin/users/${encodeURIComponent(id)}/disabled`,
        'PATCH',
        { disabled },
        signal,
        decodeUserAdminView,
      );
    },
    async deleteUser(id, signal) {
      try {
        const response = await requestJson(
          fetchImpl,
          `/api/admin/users/${encodeURIComponent(id)}`,
          { method: 'DELETE', signal },
        );
        if (response.status !== 204)
          return {
            kind: 'error',
            error: {
              kind: 'http',
              status: response.status,
              message: userProblemMessage(response.value, response.status),
            },
          };
        return { kind: 'success', data: null };
      } catch (error) {
        return {
          kind: 'error',
          error: {
            kind:
              error instanceof ResponseDecodeError ||
              error instanceof SyntaxError
                ? 'invalid_response'
                : 'transport',
            message: 'Unable to delete the user.',
          },
        };
      }
    },
    getSystemStatus: (signal) =>
      read('/api/system/status', signal, decodeSystemStatus),
    getMonitor: (id, signal) => read(resource(id), signal, decodeMonitor),
    async editTarget(id, targetUrl, signal) {
      const body: components['schemas']['MonitorTargetEditRequest'] = {
        targetUrl,
      };
      try {
        const response = await requestJson(fetchImpl, resource(id), {
          method: 'PATCH',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(body),
          signal,
        });
        if ([400, 404, 413, 415, 422].includes(response.status))
          return {
            kind: 'rejected',
            error: {
              kind: 'http',
              status: response.status,
              message:
                'The target edit was rejected. Refresh the monitor before another change.',
            },
          };
        if (response.status !== 200)
          return {
            kind: 'uncertain',
            error: {
              kind: 'http',
              status: response.status,
              message: 'The target edit outcome is unknown. Refresh to check.',
            },
          };
        const data = decodeMonitor(response.value);
        return { kind: 'edited', data };
      } catch {
        return {
          kind: 'uncertain',
          error: {
            kind: 'transport',
            message: 'The target edit outcome is unknown. Refresh to check.',
          },
        };
      }
    },
    async deleteMonitor(id, signal) {
      try {
        const response = await requestJson(fetchImpl, resource(id), {
          method: 'DELETE',
          signal,
        });
        if (response.status === 204 || response.status === 404)
          return { kind: 'deleted' };
        return {
          kind: 'uncertain',
          error: {
            kind: 'http',
            status: response.status,
            message: 'The deletion outcome is unknown. Refresh to check.',
          },
        };
      } catch {
        return {
          kind: 'uncertain',
          error: {
            kind: 'transport',
            message: 'The deletion outcome is unknown. Refresh to check.',
          },
        };
      }
    },
    getLatestResult: (id, signal) =>
      read<import('./model').LatestResult | null>(
        resource(id) + '/latest-result',
        signal,
        decodeLatestResult,
        () => null,
      ),
    getAvailability: (id, signal) =>
      read(resource(id) + '/availability', signal, decodeAvailability),
  };
}
