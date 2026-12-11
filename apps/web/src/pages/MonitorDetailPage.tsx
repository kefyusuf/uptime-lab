import { Fragment, useEffect, useRef, useState } from 'react';
import {
  AvailabilityCard,
  LatestResultCard,
  UtcTime,
  type MonitorClient,
} from '../entities/monitor';
import { useMonitorReads } from '../features/refresh-monitor';
import { MonitorSchedulingControl } from '../features/set-monitor-scheduling';
import { DeleteMonitorControl } from '../features/delete-monitor';
import { MonitorHistorySection } from '../features/monitor-history';
import { MonitorIncidentsSection } from '../features/monitor-incidents';
import { EditMonitorTargetControl } from '../features/edit-monitor-target';
export function MonitorDetailPage({
  id,
  client,
  onDeleted,
}: {
  id: string;
  client: MonitorClient;
  onDeleted: () => void;
}) {
  const reads = useMonitorReads(id, client),
    heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    heading.current?.focus();
  }, [id]);
  const monitor = reads.monitor.kind === 'success' ? reads.monitor.data : null;
  const [knownTarget, setKnownTarget] = useState<string | null>(null);
  // Retain the last-known target across refreshes so the control subtree
  // stays mounted (and any in-progress edit survives) while reads reload.
  // This conditional render-phase adjustment is React's documented pattern
  // for deriving retained state from a changed value; the effect/ref
  // alternatives trip the react-hooks lint rules (set-state-in-effect /
  // refs) and add a cascading render.
  if (monitor && knownTarget !== monitor.targetUrl) {
    setKnownTarget(monitor.targetUrl);
  }
  const error = reads.monitor.kind === 'error' ? reads.monitor.error : null;
  return (
    <div className="detail-layout">
      <section
        className="panel monitor-summary"
        aria-busy={reads.monitor.kind === 'loading'}
      >
        <div className="detail-heading">
          <div>
            <p className="eyebrow">Monitor workspace</p>
            <h1 ref={heading} tabIndex={-1}>
              Monitor detail
            </h1>
          </div>
          <button onClick={reads.refresh} aria-label="Refresh monitor">
            Refresh
          </button>
        </div>
        {monitor ? (
          <dl>
            <div>
              <dt>Target URL</dt>
              <dd data-testid="monitor-target">{monitor.targetUrl}</dd>
            </div>
            <div>
              <dt>Monitor ID</dt>
              <dd>
                <code data-testid="monitor-id">{monitor.id}</code>
              </dd>
            </div>
            <div>
              <dt>Registered at</dt>
              <dd>
                <UtcTime value={monitor.createdAt} label="Registration time" />
              </dd>
            </div>
          </dl>
        ) : error ? (
          <p role="alert" className="message error">
            {error.status === 400
              ? 'Invalid Monitor ID.'
              : error.status === 404
                ? 'Monitor not found.'
                : 'Monitor could not be read. Refresh to try again.'}
          </p>
        ) : (
          <p role="status">Reading monitor…</p>
        )}
      </section>
      {reads.monitor.kind !== 'error' && knownTarget && (
        <Fragment key={id}>
          <EditMonitorTargetControl
            id={id}
            client={client}
            targetUrl={knownTarget}
            onEdited={reads.refresh}
          />
          <MonitorSchedulingControl id={id} client={client} />
          <MonitorHistorySection id={id} client={client} />
          <MonitorIncidentsSection id={id} client={client} />
          <DeleteMonitorControl id={id} client={client} onDeleted={onDeleted} />
        </Fragment>
      )}
      {monitor && (
        <div className="result-layout">
          <AvailabilityCard state={reads.availability} />
          <LatestResultCard state={reads.latest} />
        </div>
      )}
    </div>
  );
}
