import { Component, type ReactNode } from 'react';

export class ErrorBoundary extends Component<
  { children: ReactNode },
  { failed: boolean }
> {
  state = { failed: false };

  static getDerivedStateFromError(): { failed: boolean } {
    return { failed: true };
  }

  render(): ReactNode {
    if (this.state.failed) {
      return (
        <main>
          <section className="panel">
            <h1>Something went wrong</h1>
            <p role="alert">The page could not be displayed.</p>
            <p>
              <a href="/">Return to monitor registration</a>
            </p>
          </section>
        </main>
      );
    }
    return this.props.children;
  }
}
