import { useEffect, useRef } from 'react';
import type { MonitorClient } from '../../entities/monitor';
import { useMonitorDelete } from './useMonitorDelete';
export function DeleteMonitorControl({
  id,
  client,
  onDeleted,
}: {
  id: string;
  client: MonitorClient;
  onDeleted: () => void;
}) {
  const { state, requestDelete, confirmDelete, cancel, refresh } =
    useMonitorDelete(id, client);
  const cancelRef = useRef<HTMLButtonElement>(null);
  const deleteRef = useRef<HTMLButtonElement>(null);
  const previousKind = useRef(state.kind);
  useEffect(() => {
    if (state.kind === 'deleted') onDeleted();
  }, [state, onDeleted]);
  useEffect(() => {
    const previous = previousKind.current;
    previousKind.current = state.kind;
    if (state.kind === 'confirming') {
      cancelRef.current?.focus();
    } else if (
      state.kind === 'idle' &&
      (previous === 'confirming' || previous === 'uncertain')
    ) {
      deleteRef.current?.focus();
    }
  }, [state.kind]);
  return (
    <section className="panel" aria-label="Monitor deletion">
      <h2>Danger zone</h2>
      <p>
        Deleting removes the Monitor and all of its check evidence permanently.
      </p>
      {state.kind === 'deleted' ? (
        <p role="status">Monitor deleted.</p>
      ) : state.kind === 'confirming' ? (
        <>
          <p role="alert">
            This cannot be undone. The Monitor and its evidence are removed
            permanently.
          </p>
          <button data-testid="confirm-delete" onClick={confirmDelete}>
            Delete permanently
          </button>
          <button ref={cancelRef} onClick={cancel}>
            Cancel
          </button>
        </>
      ) : (
        <>
          {state.kind === 'uncertain' && (
            <p role="alert">{state.error.message}</p>
          )}
          {state.kind === 'deleting' && <p role="status">Deleting monitor…</p>}
          <button
            ref={deleteRef}
            disabled={state.kind === 'deleting'}
            onClick={requestDelete}
          >
            Delete monitor
          </button>
          {state.kind === 'uncertain' && (
            <button onClick={refresh}>Refresh monitor state</button>
          )}
        </>
      )}
    </section>
  );
}
