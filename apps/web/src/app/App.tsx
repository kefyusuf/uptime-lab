import {
  useEffect,
  useMemo,
  useState,
  useSyncExternalStore,
  type MouseEvent as ReactMouseEvent,
} from 'react';
import {
  createMonitorClient,
  type MonitorClient,
  type SessionUser,
} from '../entities/monitor';
import { MonitorsPage } from '../pages/MonitorsPage';
import { GlobalIncidentsPage } from '../pages/GlobalIncidentsPage';
import { SystemPage } from '../pages/SystemPage';
import { MonitorDetailPage } from '../pages/MonitorDetailPage';
import { LoginPage } from '../pages/LoginPage';
import { UsersPage } from '../pages/UsersPage';
import { navigate, parsePage, subscribeNavigation } from './router';

function focusCreateForm(): void {
  window.setTimeout(() => {
    document.getElementById('target-url')?.focus();
  }, 0);
}

type SessionState =
  | { kind: 'loading' }
  | { kind: 'anonymous' }
  | { kind: 'authenticated'; user: SessionUser };

const roleLabels: Record<SessionUser['role'], string> = {
  admin: 'Admin',
  operator: 'Operator',
  viewer: 'Viewer',
};

function plainNavigate(event: ReactMouseEvent): boolean {
  return !event.ctrlKey && !event.metaKey && !event.shiftKey && !event.altKey;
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
          : page.kind === 'users'
            ? 'Users · uptime-lab'
            : page.kind === 'login'
              ? 'Log in · uptime-lab'
              : page.kind === 'detail'
                ? 'Monitor detail · uptime-lab'
                : 'Page not found · uptime-lab';

  const [session, setSession] = useState<SessionState>({ kind: 'loading' });

  // Resolve (and on every navigation revalidate) the browser session. An
  // expired session therefore bounces back to the login page on the next
  // navigation instead of stranding the operator on stale error panels.
  useEffect(() => {
    const controller = new AbortController();
    let cancelled = false;
    void client
      .me(controller.signal)
      .then((result) => {
        if (cancelled) return;
        setSession(
          result.kind === 'success'
            ? { kind: 'authenticated', user: result.data }
            : { kind: 'anonymous' },
        );
      })
      .catch(() => {
        if (!cancelled) setSession({ kind: 'anonymous' });
      });
    return () => {
      cancelled = true;
      controller.abort();
    };
  }, [client, pageKey]);

  useEffect(() => {
    if (session.kind === 'anonymous' && page.kind !== 'login') {
      navigate('/login');
    } else if (session.kind === 'authenticated' && page.kind === 'login') {
      navigate('/monitors');
    }
  }, [page.kind, session.kind]);

  useEffect(() => {
    document.title = title;
    document.querySelector<HTMLElement>('#main h1')?.focus();
  }, [pageKey, title]);

  async function logout() {
    const controller = new AbortController();
    try {
      await client.logout(controller.signal);
    } catch {
      // Local sign-out state wins either way; the server session is
      // best-effort revoked and the cookie cleared when reachable.
    }
    setSession({ kind: 'anonymous' });
    navigate('/login');
  }

  const monitorsCurrent = page.kind === 'list' ? 'page' : undefined;
  const incidentsCurrent = page.kind === 'incidents' ? 'page' : undefined;
  const systemCurrent = page.kind === 'system' ? 'page' : undefined;
  const user = session.kind === 'authenticated' ? session.user : null;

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
            if (plainNavigate(event)) {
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
              'nav-item' +
              (page.kind === 'list' || page.kind === 'detail'
                ? ' nav-item-active'
                : '')
            }
            href="/monitors"
            aria-current={monitorsCurrent}
            onClick={(event) => {
              if (plainNavigate(event)) {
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
              if (plainNavigate(event)) {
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
              if (plainNavigate(event)) {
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
              if (plainNavigate(event)) {
                event.preventDefault();
                navigate('/system');
              }
            }}
          >
            System
          </a>
          {user?.role === 'admin' && (
            <a
              className={
                'nav-item' + (page.kind === 'users' ? ' nav-item-active' : '')
              }
              href="/users"
              aria-current={page.kind === 'users' ? 'page' : undefined}
              onClick={(event) => {
                if (plainNavigate(event)) {
                  event.preventDefault();
                  navigate('/users');
                }
              }}
            >
              Users
            </a>
          )}
        </nav>
        {user && (
          <div className="session-block">
            <span data-testid="session-username">{user.username}</span>
            <span className="session-role">{roleLabels[user.role]}</span>
            <button type="button" onClick={() => void logout()}>
              Log out
            </button>
          </div>
        )}
        <p className="workspace-label">Local workspace</p>
      </aside>
      <div className="console-body">
        <main id="main">
          {session.kind === 'loading' ? (
            <p role="status">Checking session…</p>
          ) : page.kind === 'login' || session.kind === 'anonymous' ? (
            <LoginPage
              client={client}
              onAuthenticated={(nextUser) =>
                setSession({ kind: 'authenticated', user: nextUser })
              }
            />
          ) : page.kind === 'list' ? (
            <MonitorsPage
              client={client}
              onNavigate={navigate}
              role={user?.role}
            />
          ) : page.kind === 'incidents' ? (
            <GlobalIncidentsPage client={client} onNavigate={navigate} />
          ) : page.kind === 'system' ? (
            <SystemPage client={client} />
          ) : page.kind === 'users' ? (
            user?.role === 'admin' ? (
              <UsersPage client={client} />
            ) : (
              <section className="panel">
                <h1 tabIndex={-1}>Users</h1>
                <p role="alert" className="message error">
                  The admin role is required to manage users.
                </p>
              </section>
            )
          ) : page.kind === 'detail' ? (
            <MonitorDetailPage
              key={page.id}
              id={page.id}
              client={client}
              role={user?.role}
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
