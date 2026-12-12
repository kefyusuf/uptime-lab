export type Page =
  | { kind: 'list' }
  | { kind: 'incidents' }
  | { kind: 'system' }
  | { kind: 'users' }
  | { kind: 'login' }
  | { kind: 'detail'; id: string }
  | { kind: 'missing' };
export function parsePage(path: string): Page {
  if (path === '/' || path === '/monitors') return { kind: 'list' };
  if (path === '/incidents') return { kind: 'incidents' };
  if (path === '/system') return { kind: 'system' };
  if (path === '/users') return { kind: 'users' };
  if (path === '/login') return { kind: 'login' };
  const match = /^\/monitors\/([A-Za-z0-9-]+)$/.exec(path);
  return match ? { kind: 'detail', id: match[1] } : { kind: 'missing' };
}
export function navigate(path: string): void {
  if (parsePage(path).kind === 'missing')
    throw new Error('Invalid application navigation.');
  window.history.pushState(null, '', path);
  window.dispatchEvent(new PopStateEvent('popstate'));
}
export function subscribeNavigation(callback: () => void): () => void {
  window.addEventListener('popstate', callback);
  return () => window.removeEventListener('popstate', callback);
}
