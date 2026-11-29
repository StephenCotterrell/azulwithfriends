// Serve only the built client. This process has no database or API upstream.
import { readFile, stat } from 'node:fs/promises';
import { createServer } from 'node:http';
import { extname, resolve, sep } from 'node:path';

const mediaTypes = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.webp': 'image/webp',
  '.ico': 'image/x-icon',
  '.woff': 'font/woff',
  '.woff2': 'font/woff2',
};

export async function serveDist(directory) {
  const root = resolve(directory);
  const index = await readFile(resolve(root, 'index.html'));
  const server = createServer(async (request, response) => {
    function send(status, body, type = 'text/plain; charset=utf-8') {
      response.writeHead(status, {'Content-Type': type, 'Cache-Control': 'no-store', 'X-Content-Type-Options': 'nosniff'});
      response.end(request.method === 'HEAD' ? undefined : body);
    }
    if (request.method !== 'GET' && request.method !== 'HEAD') return send(405, 'Static server');
    try {
      const pathname = decodeURIComponent(new URL(request.url, 'http://localhost').pathname);
      if (pathname === '/api' || pathname.startsWith('/api/')) return send(501, 'Missing synthetic API route');
      const file = resolve(root, '.' + pathname);
      if (file !== root && !file.startsWith(root + sep)) return send(403, 'Forbidden');
      if (file === root || ((request.headers.accept || '').includes('text/html') && !extname(file))) {
        return send(200, index, mediaTypes['.html']);
      }
      if (!(await stat(file)).isFile()) return send(404, 'Missing static file');
      return send(200, await readFile(file), mediaTypes[extname(file)] || 'application/octet-stream');
    } catch (error) {
      return send(error.code === 'ENOENT' ? 404 : 400, 'Invalid or missing static file');
    }
  });
  await new Promise((resolveListening, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', resolveListening);
  });
  return {
    baseURL: 'http://127.0.0.1:' + server.address().port,
    async close() {
      const closed = new Promise((done) => server.close(done));
      server.closeAllConnections();
      await closed;
    },
  };
}
