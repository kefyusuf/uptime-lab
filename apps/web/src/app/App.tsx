import { useEffect, useMemo, useSyncExternalStore } from 'react';
import { createMonitorClient, type MonitorClient } from '../entities/monitor';
import { CreateMonitorPage } from '../pages/CreateMonitorPage';
import { MonitorDetailPage } from '../pages/MonitorDetailPage';
import { navigate, parsePage, subscribeNavigation } from './router';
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
    page.kind === 'create'
      ? 'Create monitor · uptime-lab'
      : page.kind === 'detail'
        ? 'Monitor detail · uptime-lab'
        : 'Page not found · uptime-lab';
  useEffect(() => {
    document.title = title;
    document.querySelector<HTMLElement>('#main h1')?.focus();
  }, [pageKey, title]);
  return (
    <div className="shell">
      <a className="skip-link" href="#main">
        Skip to content
      </a>
      <header className="site-header">
        <a
          className="brand"
          href="/"
          onClick={(event) => {
            if (
              !event.ctrlKey &&
              !event.metaKey &&
              !event.shiftKey &&
              !event.altKey
            ) {
              event.preventDefault();
              navigate('/');
            }
          }}
        >
          <span className="brand-mark" aria-hidden="true">
            ◉
          </span>
          <span className="brand-name">uptime-lab</span>
        </a>
        <span className="workspace-label">Local workspace</span>
      </header>
      <main id="main">
        {page.kind === 'create' ? (
          <CreateMonitorPage client={client} onNavigate={navigate} />
        ) : page.kind === 'detail' ? (
          <MonitorDetailPage
            key={page.id}
            id={page.id}
            client={client}
            onDeleted={() => navigate('/')}
          />
        ) : (
          <section className="panel">
            <h1 tabIndex={-1}>Page not found</h1>
            <p>Return to the registration screen to open a monitor.</p>
          </section>
        )}
      </main>
      <footer>
        Assessments are snapshots. Refresh a monitor to see a new assessment.
      </footer>
    </div>
  );
}
