import type { MonitorClient } from '../entities/monitor';
import { SystemStatusSection } from '../features/system-status';

export function SystemPage({ client }: { client: MonitorClient }) {
  return (
    <div className="detail-layout">
      <section className="panel">
        <p className="eyebrow">Console</p>
        <h1 tabIndex={-1}>System</h1>
        <p className="intro">
          Deployment status for this single-operator uptime-lab instance.
        </p>
      </section>
      <SystemStatusSection client={client} />
    </div>
  );
}
