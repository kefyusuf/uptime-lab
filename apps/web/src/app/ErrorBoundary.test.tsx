import { render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { ErrorBoundary } from './ErrorBoundary';

function Exploding(): never {
  throw new Error('render exploded');
}

it('shows a recovery fallback instead of a blank page', () => {
  const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {});
  try {
    render(
      <ErrorBoundary>
        <Exploding />
      </ErrorBoundary>,
    );
    expect(screen.getByRole('alert')).toHaveTextContent(
      'The page could not be displayed.',
    );
    expect(
      screen.getByRole('link', { name: 'Return to monitor registration' }),
    ).toHaveAttribute('href', '/');
  } finally {
    consoleError.mockRestore();
  }
});

it('renders children when nothing throws', () => {
  render(
    <ErrorBoundary>
      <p>All good</p>
    </ErrorBoundary>,
  );
  expect(screen.getByText('All good')).toBeInTheDocument();
});
