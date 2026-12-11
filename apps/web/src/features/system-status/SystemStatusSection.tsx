import type { MonitorClient } from '../../entities/monitor';
import { useSystemStatus } from './useSystemStatus';

const statusLabels: Record<string, string> = {
  ready: 'Ready',
  not_ready: 'Not ready',
};
const schemaLabels: Record<string, string> = {
  compatible: 'Compatible',
  incompatible: 'Incompatible',
};

export function SystemStatusSection({ client }: { client: MonitorClient }) {
  const { state, refresh } = useSystemStatus(client);
  return (
    <section
      className="panel"
      aria-label="System status"
      aria-busy={state.kind === 'loading'}
    >
      <h2>Deployment status</h2>
      <p className="field-help">
        Operator-safe snapshot of this deployment. It is a point-in-time
        reading, not live polling — refresh to re-read it.
      </p>
      {state.kind === 'read-error' && <p role="alert">{state.error.message}</p>}
      {state.kind === 'loading' && <p role="status">Reading system status…</p>}
      {state.kind === 'ready' && (
        <dl>
          <div>
            <dt>Status</dt>
            <dd data-testid="system-status-value">
              {statusLabels[state.data.status] ?? state.data.status}
            </dd>
          </div>
          <div>
            <dt>API version</dt>
            <dd data-testid="system-api-version">{state.data.apiVersion}</dd>
          </div>
          <div>
            <dt>Schema compatibility</dt>
            <dd data-testid="system-schema-compatibility">
              {schemaLabels[state.data.schemaCompatibility] ??
                state.data.schemaCompatibility}
            </dd>
          </div>
        </dl>
      )}
      <button
        aria-label="Refresh system status"
        disabled={state.kind === 'loading'}
        onClick={refresh}
      >
        Refresh status
      </button>
    </section>
  );
}
