import { useEffect, useRef, useState } from 'react';
import type {
  ClientError,
  MonitorClient,
  UserListPage,
} from '../../entities/monitor';

export type UsersView =
  | { kind: 'loading' }
  | { kind: 'ready'; data: UserListPage }
  | { kind: 'read-error'; error: ClientError };
const failedRead: ClientError = {
  kind: 'transport',
  message: 'Unable to read a valid server response.',
};
export function useUsers(client: MonitorClient) {
  const [generation, setGeneration] = useState(0);
  const [snapshot, setSnapshot] = useState<{
    client: MonitorClient;
    generation: number;
    state: UsersView;
  }>({
    client,
    generation: -1,
    state: { kind: 'loading' },
  });
  const serial = useRef(0),
    active = useRef<AbortController | null>(null);
  useEffect(() => {
    const controller = new AbortController(),
      token = ++serial.current;
    active.current = controller;
    const current = () =>
      serial.current === token && !controller.signal.aborted;
    async function load() {
      let state: UsersView;
      try {
        const result = await client.listUsers(controller.signal);
        state =
          result.kind === 'success'
            ? { kind: 'ready', data: result.data }
            : { kind: 'read-error', error: result.error };
      } catch {
        state = { kind: 'read-error', error: failedRead };
      }
      if (current())
        setSnapshot({
          client,
          generation,
          state,
        });
    }
    void load();
    return () => {
      controller.abort();
      if (active.current === controller) active.current = null;
    };
  }, [client, generation]);
  const state: UsersView =
    snapshot.client === client && snapshot.generation === generation
      ? snapshot.state
      : { kind: 'loading' };
  return {
    state,
    refresh() {
      if (state.kind !== 'loading') {
        serial.current++;
        active.current?.abort();
        setGeneration((previous) => previous + 1);
      }
    },
  };
}
