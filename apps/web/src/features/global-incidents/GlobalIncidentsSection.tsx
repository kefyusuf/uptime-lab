import { UtcTime, type MonitorClient } from '../../entities/monitor';
import { useGlobalIncidents } from './useGlobalIncidents';

const openingReasonLabels: Record<string, string> = {
  unexpected_http_status: 'Unexpected HTTP status',
  probe_failure: 'Probe failure',
};

export function GlobalIncidentsSection({
  client,
  onNavigate,
}: {
  client: MonitorClient;
  onNavigate: (path: string) => void;
}) {
  const { state, refresh, next } = useGlobalIncidents(client);
  const ready = state.kind === 'ready';
  const nextCursor = ready ? state.data.nextCursor : null;
  return (
    <section
      className="panel"
      aria-label="Open incidents"
      aria-busy={state.kind === 'loading'}
    >
      <h2>Open incidents</h2>
      <p className="field-help">
        Currently open durable incidents across all monitors, newest first.
        Resolved incident history stays on each monitor page.
      </p>
      {state.kind === 'read-error' && <p role="alert">{state.error.message}</p>}
      {ready && state.data.items.length === 0 && (
        <p role="status" data-testid="open-incidents-empty">
          No open incidents.
        </p>
      )}
      {ready && state.data.items.length > 0 && (
        <ul data-testid="open-incidents-list">
          {state.data.items.map((entry) => (
            <li
              key={entry.incidentId}
              data-testid="open-incident-entry"
              data-incident-id={entry.incidentId}
            >
              <span data-testid="open-incident-reason">
                {openingReasonLabels[entry.openingReason] ??
                  entry.openingReason}
              </span>{' '}
              <span data-testid="open-incident-badge">Open</span>{' '}
              <UtcTime value={entry.openedAt} label="Opened at" />{' '}
              <a
                href={'/monitors/' + entry.monitorId}
                onClick={(event) => {
                  if (
                    !event.ctrlKey &&
                    !event.metaKey &&
                    !event.shiftKey &&
                    !event.altKey
                  ) {
                    event.preventDefault();
                    onNavigate('/monitors/' + entry.monitorId);
                  }
                }}
              >
                Open monitor
              </a>
            </li>
          ))}
        </ul>
      )}
      <button
        aria-label="Refresh open incidents"
        disabled={state.kind === 'loading'}
        onClick={refresh}
      >
        Refresh incidents
      </button>
      <button
        aria-label="Next open incident page"
        disabled={state.kind === 'loading' || !nextCursor}
        onClick={() => {
          if (nextCursor) next(nextCursor);
        }}
      >
        Next incident page
      </button>
    </section>
  );
}
