// Package-owned controlled target for live scheduler characterization.
// Behaviors are switchable at runtime per key via POST /control so one
// long run can measure failure detection and recovery transitions.
// This server only ever runs on the characterization Compose network.
import { createServer } from 'node:http';

const behaviors = new Map();
const valid = new Set(['healthy', 'slow', 'blackhole', 'error']);

const server = createServer((req, res) => {
  const url = new URL(req.url || '/', 'http://target.internal');
  if (req.method === 'GET' && url.pathname === '/healthz') {
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end('{"ok":true}');
    return;
  }
  if (req.method === 'POST' && url.pathname === '/control') {
    let body = '';
    req.on('data', (chunk) => {
      body += chunk;
    });
    req.on('end', () => {
      let parsed;
      try {
        parsed = JSON.parse(body);
      } catch {
        res.writeHead(400).end('{"error":"bad json"}');
        return;
      }
      if (
        typeof parsed.key !== 'string' ||
        !valid.has(parsed.behavior)
      ) {
        res.writeHead(400).end('{"error":"bad control"}');
        return;
      }
      behaviors.set(parsed.key, parsed.behavior);
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ key: parsed.key, behavior: parsed.behavior }));
    });
    return;
  }
  const work = /^\/work\/([A-Za-z0-9_-]+)$/.exec(url.pathname);
  if (req.method === 'GET' && work) {
    const behavior = behaviors.get(work[1]) ?? 'healthy';
    if (behavior === 'healthy') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end('{"ok":true}');
    } else if (behavior === 'slow') {
      setTimeout(() => {
        if (!res.writableEnded) {
          res.writeHead(200, { 'Content-Type': 'application/json' });
          res.end('{"ok":true,"slow":true}');
        }
      }, 6000);
    } else if (behavior === 'error') {
      res.writeHead(500, { 'Content-Type': 'application/json' });
      res.end('{"error":"fixture failure"}');
    } else {
      // blackhole: stall well beyond the 10s probe timeout.
      setTimeout(() => req.socket.destroy(), 60000);
    }
    return;
  }
  res.writeHead(404, { 'Content-Type': 'application/json' });
  res.end('{"error":"not found"}');
});

server.listen(80, '0.0.0.0', () => {
  console.log('characterization target listening on :80');
});
