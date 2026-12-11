import { useEffect, useRef, useState } from 'react';
import type { MonitorClient } from '../../entities/monitor';
import { useMonitorTargetEdit } from './useMonitorTargetEdit';

export function EditMonitorTargetControl({
  id,
  client,
  targetUrl,
  onEdited,
}: {
  id: string;
  client: MonitorClient;
  targetUrl: string;
  onEdited: () => void;
}) {
  const { state, startEdit, save, cancel, refresh } = useMonitorTargetEdit(
    id,
    client,
  );
  const [draft, setDraft] = useState(targetUrl);
  const editButtonRef = useRef<HTMLButtonElement>(null);
  const previousKind = useRef(state.kind);
  useEffect(() => {
    if (state.kind === 'saved') onEdited();
  }, [state, onEdited]);
  useEffect(() => {
    const previous = previousKind.current;
    previousKind.current = state.kind;
    if (
      (state.kind === 'saved' || state.kind === 'idle') &&
      (previous === 'editing' || previous === 'saving')
    ) {
      editButtonRef.current?.focus();
    }
  }, [state.kind]);
  if (state.kind === 'idle' || state.kind === 'saved') {
    return (
      <section className="panel" aria-label="Monitor target edit">
        <h2>Edit target</h2>
        <p>
          Editing replaces the probe target on the same Monitor identity;
          registration time and recorded evidence stay untouched. Failure and
          success streaks and any open incident carry over, so results recorded
          against the previous target remain part of this Monitor&apos;s
          evidence.
        </p>
        {state.kind === 'saved' && <p role="status">Target updated.</p>}
        <button
          ref={editButtonRef}
          data-testid="edit-target"
          onClick={() => {
            setDraft(targetUrl);
            startEdit();
          }}
        >
          Edit target
        </button>
      </section>
    );
  }
  return (
    <section className="panel" aria-label="Monitor target edit">
      <h2>Edit target</h2>
      {state.kind === 'editing' && (
        <form
          onSubmit={(event) => {
            event.preventDefault();
            save(draft);
          }}
        >
          <label htmlFor="edit-target-url">Target URL</label>
          <input
            id="edit-target-url"
            data-testid="edit-target-input"
            value={draft}
            onChange={(event) => setDraft(event.target.value)}
            autoComplete="off"
            spellCheck={false}
            autoFocus
            aria-invalid={Boolean(state.error)}
            aria-describedby={state.error ? 'edit-target-error' : undefined}
          />
          {state.error && (
            <p id="edit-target-error" role="alert">
              {state.error.message}
            </p>
          )}
          <button data-testid="save-target" type="submit">
            Save target
          </button>
          <button type="button" onClick={cancel}>
            Cancel
          </button>
        </form>
      )}
      {state.kind === 'saving' && <p role="status">Saving target…</p>}
      {state.kind === 'uncertain' && (
        <>
          <p role="alert">{state.error.message}</p>
          <button onClick={refresh}>Refresh monitor state</button>
        </>
      )}
    </section>
  );
}
