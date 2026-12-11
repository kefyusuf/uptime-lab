import {
  Fragment,
  useEffect,
  useRef,
  useState,
  type KeyboardEvent,
} from 'react';
import {
  AvailabilityCard,
  LatestResultCard,
  UtcTime,
  type MonitorClient,
  type SessionRole,
} from '../entities/monitor';
import { useMonitorReads } from '../features/refresh-monitor';
import { MonitorSchedulingControl } from '../features/set-monitor-scheduling';
import { DeleteMonitorControl } from '../features/delete-monitor';
import { MonitorHistorySection } from '../features/monitor-history';
import { MonitorIncidentsSection } from '../features/monitor-incidents';
import { EditMonitorTargetControl } from '../features/edit-monitor-target';

const DETAIL_TABS = [
  { id: 'overview', label: 'Overview' },
  { id: 'history', label: 'History' },
  { id: 'incidents', label: 'Incidents' },
  { id: 'settings', label: 'Settings' },
] as const;
type DetailTab = (typeof DETAIL_TABS)[number]['id'];
export function MonitorDetailPage({
  id,
  client,
  onDeleted,
  role,
}: {
  id: string;
  client: MonitorClient;
  onDeleted: () => void;
  role?: SessionRole;
}) {
  const readOnly = role === 'viewer';
  const reads = useMonitorReads(id, client),
    heading = useRef<HTMLHeadingElement>(null),
    tabRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const [activeTab, setActiveTab] = useState<DetailTab>('overview');

  function onTabKeyDown(
    event: KeyboardEvent<HTMLButtonElement>,
    index: number,
  ): void {
    let nextIndex: number | null = null;
    if (event.key === 'ArrowRight') {
      nextIndex = (index + 1) % DETAIL_TABS.length;
    } else if (event.key === 'ArrowLeft') {
      nextIndex = (index - 1 + DETAIL_TABS.length) % DETAIL_TABS.length;
    } else if (event.key === 'Home') {
      nextIndex = 0;
    } else if (event.key === 'End') {
      nextIndex = DETAIL_TABS.length - 1;
    }
    if (nextIndex === null) return;
    event.preventDefault();
    setActiveTab(DETAIL_TABS[nextIndex].id);
    tabRefs.current[nextIndex]?.focus();
  }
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
          <div
            className="detail-tabs"
            role="tablist"
            aria-label="Monitor sections"
          >
            {DETAIL_TABS.map((tab, index) => (
              <button
                key={tab.id}
                ref={(element) => {
                  tabRefs.current[index] = element;
                }}
                type="button"
                role="tab"
                id={`monitor-tab-${tab.id}`}
                aria-selected={activeTab === tab.id}
                aria-controls={`monitor-panel-${tab.id}`}
                tabIndex={activeTab === tab.id ? 0 : -1}
                className="tab-button"
                onClick={() => setActiveTab(tab.id)}
                onKeyDown={(event) => onTabKeyDown(event, index)}
              >
                {tab.label}
              </button>
            ))}
          </div>
          <div
            role="tabpanel"
            id="monitor-panel-overview"
            aria-labelledby="monitor-tab-overview"
            hidden={activeTab !== 'overview'}
          >
            <div className="detail-layout">
              {monitor && (
                <div className="result-layout">
                  <AvailabilityCard state={reads.availability} />
                  <LatestResultCard state={reads.latest} />
                </div>
              )}
              {readOnly ? (
                <p role="note" className="field-help">
                  Your viewer role is read-only. Target edits and scheduling
                  changes require the operator role.
                </p>
              ) : (
                <>
                  <EditMonitorTargetControl
                    id={id}
                    client={client}
                    targetUrl={knownTarget}
                    onEdited={reads.refresh}
                  />
                  <MonitorSchedulingControl id={id} client={client} />
                </>
              )}
            </div>
          </div>
          <div
            role="tabpanel"
            id="monitor-panel-history"
            aria-labelledby="monitor-tab-history"
            hidden={activeTab !== 'history'}
          >
            {activeTab === 'history' && (
              <MonitorHistorySection id={id} client={client} />
            )}
          </div>
          <div
            role="tabpanel"
            id="monitor-panel-incidents"
            aria-labelledby="monitor-tab-incidents"
            hidden={activeTab !== 'incidents'}
          >
            {activeTab === 'incidents' && (
              <MonitorIncidentsSection id={id} client={client} />
            )}
          </div>
          <div
            role="tabpanel"
            id="monitor-panel-settings"
            aria-labelledby="monitor-tab-settings"
            hidden={activeTab !== 'settings'}
          >
            {activeTab === 'settings' &&
              (readOnly ? (
                <p role="note" className="field-help">
                  Your viewer role is read-only. Deleting monitors requires the
                  operator role.
                </p>
              ) : (
                <DeleteMonitorControl
                  id={id}
                  client={client}
                  onDeleted={onDeleted}
                />
              ))}
          </div>
        </Fragment>
      )}
    </div>
  );
}
