import { useEffect, useMemo, useSyncExternalStore } from 'react';
import { createMonitorClient, type MonitorClient } from '../entities/monitor';
import { MonitorsPage } from '../pages/MonitorsPage';
import { GlobalIncidentsPage } from '../pages/GlobalIncidentsPage';
import { SystemPage } from '../pages/SystemPage';
import { MonitorDetailPage } from '../pages/MonitorDetailPage';
import { navigate, parsePage, subscribeNavigation } from './router';

function focusCreateForm(): void {
  window.setTimeout(() => {
    document.getElementById('target-url')?.focus();
  }, 0);
}

export function App({
  client: providedClient,
}: { client?: MonitorClient } = {}) {
  const client = useMemo(
    () =>
      providedClient || createMonitorClient(globalThis.fetch.bind(globalThis)),
    [providedClient],
  );
  const path = useSyncExternalStore(
      subscribeNavigation,
      () => window.location.pathname,
    ),
    page = parsePage(path);
  const pageKey = page.kind === 'detail' ? page.id : page.kind;
  const title =
    page.kind === 'list'
      ? 'Monitors · uptime-lab'
      : page.kind === 'incidents'
        ? 'Incidents · uptime-lab'
        : page.kind === 'system'
          ? 'System · uptime-lab'
          : page.kind === 'detail'
            ? 'Monitor detail · uptime-lab'
            : 'Page not found · uptime-lab';
  useEffect(() => {
    document.title = title;
    document.querySelector<HTMLElement>('#main h1')?.focus();
  }, [pageKey, title]);
  const monitorsCurrent = page.kind === 'list' ? 'page' : undefined;
  const incidentsCurrent = page.kind === 'incidents' ? 'page' : undefined;
  const systemCurrent = page.kind === 'system' ? 'page' : undefined;
  return (
    <div className="shell console-shell">
      <a className="skip-link" href="#main">
        Skip to content
      </a>
      <aside className="console-sidebar">
        <a
          className="brand"
          href="/monitors"
          onClick={(event) => {
            if (
              !event.ctrlKey &&
              !event.metaKey &&
              !event.shiftKey &&
              !event.altKey
            ) {
              event.preventDefault();
              navigate('/monitors');
            }
          }}
        >
          <span className="brand-mark" aria-hidden="true">
            ◉
          </span>
          <span className="brand-name">uptime-lab</span>
        </a>
        <nav className="console-nav" aria-label="Console">
          <a
            className={
              'nav-item' + (page.kind !== 'missing' ? ' nav-item-active' : '')
            }
            href="/monitors"
            aria-current={monitorsCurrent}
            onClick={(event) => {
              if (
                !event.ctrlKey &&
                !event.metaKey &&
                !event.shiftKey &&
                !event.altKey
              ) {
                event.preventDefault();
                navigate('/monitors');
              }
            }}
          >
            Monitors
          </a>
          <a
            className="nav-item"
            href="/monitors#create-monitor"
            onClick={(event) => {
              if (
                !event.ctrlKey &&
                !event.metaKey &&
                !event.shiftKey &&
                !event.altKey
              ) {
                event.preventDefault();
                navigate('/monitors');
                focusCreateForm();
              }
            }}
          >
            New monitor
          </a>
          <a
            className={
              'nav-item' + (page.kind === 'incidents' ? ' nav-item-active' : '')
            }
            href="/incidents"
            aria-current={incidentsCurrent}
            onClick={(event) => {
              if (
                !event.ctrlKey &&
                !event.metaKey &&
                !event.shiftKey &&
                !event.altKey
              ) {
                event.preventDefault();
                navigate('/incidents');
              }
            }}
          >
            Incidents
          </a>
          <a
            className={
              'nav-item' + (page.kind === 'system' ? ' nav-item-active' : '')
            }
            href="/system"
            aria-current={systemCurrent}
            onClick={(event) => {
              if (
                !event.ctrlKey &&
                !event.metaKey &&
                !event.shiftKey &&
                !event.altKey
              ) {
                event.preventDefault();
                navigate('/system');
              }
            }}
          >
            System
          </a>
        </nav>
        <p className="workspace-label">Local workspace</p>
      </aside>
      <div className="console-body">
        <main id="main">
          {page.kind === 'list' ? (
            <MonitorsPage client={client} onNavigate={navigate} />
          ) : page.kind === 'incidents' ? (
            <GlobalIncidentsPage client={client} onNavigate={navigate} />
          ) : page.kind === 'system' ? (
            <SystemPage client={client} />
          ) : page.kind === 'detail' ? (
            <MonitorDetailPage
              key={page.id}
              id={page.id}
              client={client}
              onDeleted={() => navigate('/monitors')}
            />
          ) : (
            <section className="panel">
              <h1 tabIndex={-1}>Page not found</h1>
              <p>Return to the monitors list to open a monitor.</p>
            </section>
          )}
        </main>
        <footer>
          Assessments are snapshots. Refresh a monitor to see a new assessment.
        </footer>
      </div>
    </div>
  );
}
