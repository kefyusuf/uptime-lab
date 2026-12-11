import { useRef, useState, type FormEvent } from 'react';
import type { MonitorClient, SessionUser } from '../entities/monitor';

export function LoginPage({
  client,
  onAuthenticated,
}: {
  client: MonitorClient;
  onAuthenticated: (user: SessionUser) => void;
}) {
  const [username, setUsername] = useState(''),
    [password, setPassword] = useState(''),
    [error, setError] = useState<string | null>(null),
    [pending, setPending] = useState(false),
    passwordInput = useRef<HTMLInputElement>(null);

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending) return;
    setPending(true);
    setError(null);
    const controller = new AbortController();
    try {
      const result = await client.login(username, password, controller.signal);
      if (result.kind === 'success') {
        onAuthenticated(result.data);
        return;
      }
      setError(result.error.message);
      passwordInput.current?.focus();
    } finally {
      setPending(false);
    }
  }

  return (
    <div className="detail-layout">
      <section className="panel login-panel">
        <p className="eyebrow">Operator sign-in</p>
        <h1 tabIndex={-1}>Log in</h1>
        <p className="intro">
          Sign in with your operator account to open the console.
        </p>
        <form onSubmit={submit} noValidate>
          <label htmlFor="login-username">Username</label>
          <input
            id="login-username"
            name="username"
            autoComplete="username"
            required
            value={username}
            onChange={(event) => {
              setUsername(event.target.value);
              setError(null);
            }}
          />
          <label htmlFor="login-password">Password</label>
          <input
            ref={passwordInput}
            id="login-password"
            name="password"
            type="password"
            autoComplete="current-password"
            required
            value={password}
            onChange={(event) => {
              setPassword(event.target.value);
              setError(null);
            }}
            aria-invalid={error !== null}
            aria-describedby={error ? 'login-error' : undefined}
          />
          {error && (
            <p id="login-error" role="alert" className="message error">
              {error}
            </p>
          )}
          <button type="submit" className="primary" disabled={pending}>
            {pending ? 'Logging in…' : 'Log in'}
          </button>
        </form>
      </section>
    </div>
  );
}
