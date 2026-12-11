import type { MonitorClient } from '../entities/monitor';
import { GlobalIncidentsSection } from '../features/global-incidents';

export function GlobalIncidentsPage({
  client,
  onNavigate,
}: {
  client: MonitorClient;
  onNavigate: (path: string) => void;
}) {
  return (
    <div className="detail-layout">
      <section className="panel">
        <p className="eyebrow">Console</p>
        <h1 tabIndex={-1}>Incidents</h1>
        <p className="intro">
          Incidents that are currently open across every registered monitor.
        </p>
      </section>
      <GlobalIncidentsSection client={client} onNavigate={onNavigate} />
    </div>
  );
}
