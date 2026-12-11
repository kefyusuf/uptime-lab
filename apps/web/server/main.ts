import { fileURLToPath } from 'node:url';
import { loadAssets } from './assets.js';
import { loadWebConfig } from './config.js';
import { createWebServer, shutdownWebServer } from './server.js';
// Startup failures are logged with a sanitized cause label only (error code
// or constructor name): raw messages can embed filesystem paths.
function startupErrorLabel(error: unknown): string {
  if (error instanceof Error) {
    const code = (error as NodeJS.ErrnoException).code;
    if (code) return code;
    return error.name || 'Error';
  }
  return 'unknown';
}
try {
  const server = createWebServer(
    loadWebConfig(process.env),
    loadAssets(fileURLToPath(new URL('../dist', import.meta.url))),
  );
  server.listen(8080, '0.0.0.0');
  server.on('error', (error) => {
    console.error(
      JSON.stringify({
        event: 'web_listen_failed',
        error: startupErrorLabel(error),
      }),
    );
    process.exitCode = 1;
  });
  let stopping = false;
  const stop = () => {
    if (stopping) return;
    stopping = true;
    void shutdownWebServer(server).catch(() => {
      process.exitCode = 1;
    });
  };
  process.once('SIGTERM', stop);
  process.once('SIGINT', stop);
} catch (error) {
  console.error(
    JSON.stringify({
      event: 'web_startup_failed',
      error: startupErrorLabel(error),
    }),
  );
  process.exitCode = 1;
}
