import { useRef, useState, type FormEvent } from 'react';
import {
  UtcTime,
  type MonitorClient,
  type SessionRole,
} from '../../entities/monitor';
import { useUsers } from './useUsers';

const roleLabels: Record<SessionRole, string> = {
  admin: 'Admin',
  operator: 'Operator',
  viewer: 'Viewer',
};
const roles: SessionRole[] = ['admin', 'operator', 'viewer'];

export function UsersSection({ client }: { client: MonitorClient }) {
  const { state, refresh } = useUsers(client);
  const [username, setUsername] = useState(''),
    [password, setPassword] = useState(''),
    [role, setRole] = useState<SessionRole>('viewer'),
    [creating, setCreating] = useState(false),
    [formError, setFormError] = useState<string | null>(null),
    [actionError, setActionError] = useState<string | null>(null),
    [busyId, setBusyId] = useState<string | null>(null),
    [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null),
    abortRef = useRef<AbortController | null>(null);

  function signal() {
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    return controller.signal;
  }

  async function create(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (creating) return;
    setCreating(true);
    setFormError(null);
    try {
      const result = await client.createUser(
        { username, password, role },
        signal(),
      );
      if (result.kind === 'success') {
        setUsername('');
        setPassword('');
        setRole('viewer');
        refresh();
      } else {
        setFormError(result.error.message);
      }
    } catch {
      setFormError('Unable to create the user.');
    } finally {
      setCreating(false);
    }
  }

  async function changeRole(id: string, next: SessionRole) {
    setBusyId(id);
    setActionError(null);
    try {
      const result = await client.setUserRole(id, next, signal());
      if (result.kind === 'error') setActionError(result.error.message);
    } catch {
      setActionError('Unable to update the user.');
    } finally {
      setBusyId(null);
      refresh();
    }
  }

  async function toggleDisabled(id: string, disabled: boolean) {
    setBusyId(id);
    setActionError(null);
    try {
      const result = await client.setUserDisabled(id, disabled, signal());
      if (result.kind === 'error') setActionError(result.error.message);
    } catch {
      setActionError('Unable to update the user.');
    } finally {
      setBusyId(null);
      refresh();
    }
  }

  async function remove(id: string) {
    setBusyId(id);
    setActionError(null);
    try {
      const result = await client.deleteUser(id, signal());
      if (result.kind === 'error') {
        setActionError(result.error.message);
      } else {
        setConfirmDeleteId(null);
      }
    } catch {
      setActionError('Unable to delete the user.');
    } finally {
      setBusyId(null);
      refresh();
    }
  }

  return (
    <>
      <section
        className="panel"
        aria-label="Operator users"
        aria-busy={state.kind === 'loading'}
      >
        <h2>Operator users</h2>
        <p className="field-help">
          Operator accounts and roles. The last enabled admin cannot be demoted,
          disabled, or deleted.
        </p>
        {state.kind === 'read-error' && (
          <p role="alert">{state.error.message}</p>
        )}
        {actionError && (
          <p role="alert" className="message error">
            {actionError}
          </p>
        )}
        {state.kind === 'loading' && <p role="status">Reading users…</p>}
        {state.kind === 'ready' && state.data.items.length === 0 && (
          <p role="status" data-testid="users-empty">
            No users yet.
          </p>
        )}
        {state.kind === 'ready' && state.data.items.length > 0 && (
          <ul data-testid="users-list">
            {state.data.items.map((user) => (
              <li key={user.id} data-testid="user-entry" data-user-id={user.id}>
                <span data-testid="user-username">{user.username}</span>{' '}
                <span data-testid="user-role-label">
                  {roleLabels[user.role]}
                </span>{' '}
                {user.disabled ? (
                  <span data-testid="user-disabled-badge">Disabled</span>
                ) : (
                  <span data-testid="user-enabled-badge">Enabled</span>
                )}{' '}
                <UtcTime value={user.createdAt} label="Created at" />{' '}
                <label htmlFor={`role-${user.id}`}>Role</label>{' '}
                <select
                  id={`role-${user.id}`}
                  aria-label={`Role for ${user.username}`}
                  value={user.role}
                  disabled={busyId === user.id}
                  onChange={(event) =>
                    void changeRole(user.id, event.target.value as SessionRole)
                  }
                >
                  {roles.map((candidate) => (
                    <option key={candidate} value={candidate}>
                      {roleLabels[candidate]}
                    </option>
                  ))}
                </select>{' '}
                <button
                  type="button"
                  disabled={busyId === user.id}
                  onClick={() => void toggleDisabled(user.id, !user.disabled)}
                >
                  {user.disabled ? 'Enable' : 'Disable'}
                </button>{' '}
                {confirmDeleteId === user.id ? (
                  <>
                    <button
                      type="button"
                      disabled={busyId === user.id}
                      onClick={() => void remove(user.id)}
                    >
                      Delete permanently
                    </button>{' '}
                    <button
                      type="button"
                      onClick={() => setConfirmDeleteId(null)}
                    >
                      Cancel
                    </button>
                  </>
                ) : (
                  <button
                    type="button"
                    disabled={busyId === user.id}
                    onClick={() => setConfirmDeleteId(user.id)}
                  >
                    Delete
                  </button>
                )}
              </li>
            ))}
          </ul>
        )}
        <button
          type="button"
          aria-label="Refresh users"
          disabled={state.kind === 'loading'}
          onClick={refresh}
        >
          Refresh users
        </button>
      </section>
      <section className="panel" aria-label="Create user">
        <h2>Create user</h2>
        <form onSubmit={create} noValidate>
          <label htmlFor="new-username">Username</label>
          <input
            id="new-username"
            name="username"
            autoComplete="off"
            required
            value={username}
            onChange={(event) => {
              setUsername(event.target.value);
              setFormError(null);
            }}
          />
          <label htmlFor="new-password">Password</label>
          <input
            id="new-password"
            name="password"
            type="password"
            autoComplete="new-password"
            required
            value={password}
            onChange={(event) => {
              setPassword(event.target.value);
              setFormError(null);
            }}
            aria-invalid={formError !== null}
            aria-describedby={formError ? 'create-user-error' : undefined}
          />
          <label htmlFor="new-role">New user role</label>
          <select
            id="new-role"
            value={role}
            onChange={(event) => setRole(event.target.value as SessionRole)}
          >
            {roles.map((candidate) => (
              <option key={candidate} value={candidate}>
                {roleLabels[candidate]}
              </option>
            ))}
          </select>
          {formError && (
            <p id="create-user-error" role="alert" className="message error">
              {formError}
            </p>
          )}
          <button type="submit" className="primary" disabled={creating}>
            {creating ? 'Creating…' : 'Create user'}
          </button>
        </form>
      </section>
    </>
  );
}
