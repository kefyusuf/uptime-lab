import type { MonitorClient } from '../entities/monitor';
import { UsersSection } from '../features/user-admin';

export function UsersPage({ client }: { client: MonitorClient }) {
  return (
    <div className="detail-layout">
      <section className="panel">
        <p className="eyebrow">Console</p>
        <h1 tabIndex={-1}>Users</h1>
        <p className="intro">
          Operator accounts, roles, and access for this console.
        </p>
      </section>
      <UsersSection client={client} />
    </div>
  );
}
